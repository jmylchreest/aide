//go:build indicis_backend

package store

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/code"
	indicis "github.com/jmylchreest/indicis/go"
	bolt "go.etcd.io/bbolt"
)

const hasIndicis = true

func (s *CodeStore) nativeSearch() *extCodeSearch { return s.ext.(*extCodeSearch) }
func (s *CodeStore) pages() *packedData           { return s.packed.(*packedData) }

// Keep just the last small navigation request on an immutable reader.
// Dropping recent on a reader or primary swap invalidates both hits and
// decoded pages. All access during search is serialized by extCodeSearch.mu.
type recentSearch struct {
	text  string
	opts  code.SearchOptions
	hits  []indicis.Hit
	pages *symbolPageCache
}
type extCodeSearch struct {
	recent  *recentSearch
	packed  bool
	holding bool
	dir     string
	db      *indicis.Database
	reader  *indicis.CollectionReader
	pool    *indicis.MemoryBudget
	gen     uint64
	dirty   bool
	writer  *indicis.BulkWriter
	mu      sync.Mutex
	ingest  time.Duration
	changes int
}

func indicisClient(packed bool) indicis.NativeClient {
	policy := map[string]any{
		"text":       map[string]any{"kind": "text"},
		"definition": map[string]any{"kind": "text"},
		"signature":  map[string]any{"kind": "text"},
		"doc":        map[string]any{"kind": "text"},
		"lang":       map[string]any{"kind": "keyword", "filter": true},
		"kind":       map[string]any{"kind": "keyword", "filter": true},
	}
	if !packed {
		policy["path"] = map[string]any{"kind": "keyword", "filter": true, "project": true}
	}
	return indicis.NativeClient{Weights: map[string]any{
		"fields": map[string]int{"text": 4, "signature": 2, "doc": 1, "definition": 8},
		"policy": policy,
	}}
}

func indicisTrace(format string, args ...any) {
	if os.Getenv("AIDE_INDICIS_TRACE") == "1" {
		log.Printf(format, args...)
	}
}

func indicisBudgetBytes() uint64 {
	if s := os.Getenv("AIDE_INDICIS_BUDGET_MB"); s != "" {
		if mb, err := strconv.ParseUint(s, 10, 64); err == nil && mb <= (^uint64(0)>>20) {
			return mb << 20
		}
	}
	// Active is an opt-in budgeted preset. Keep unattended readers small.
	if strings.EqualFold(os.Getenv("AIDE_INDICIS_RESIDENCY"), "active") {
		return 96 << 20
	}
	if indicisResidency() == indicis.ResidencyFull {
		return 4 << 30
	}
	return 32 << 20
}

func indicisResidency() indicis.Residency {
	switch strings.ToLower(os.Getenv("AIDE_INDICIS_RESIDENCY")) {
	case "lazy":
		return indicis.ResidencyLazy
	case "full":
		return indicis.ResidencyFull
	case "auto", "automatic":
		return indicis.ResidencyAutomatic
	default:
		return indicis.ResidencyBudgeted
	}
}

func openExternal(path string) (externalSearch, error) { return newNativeSearch(path, false) }

func newNativeSearch(path string, packed bool) (*extCodeSearch, error) {
	if err := os.MkdirAll(path, 0700); err != nil {
		return nil, fmt.Errorf("open Indicis search: %w", err)
	}
	return &extCodeSearch{dir: path, packed: packed, pool: indicis.NewMemoryBudget(indicisBudgetBytes())}, nil
}

func (e *extCodeSearch) ensureDB(ctx context.Context) error {
	if e.db != nil {
		return nil
	}
	if e.reader != nil && !e.holding {
		e.reader.Close()
		e.reader = nil
		e.recent = nil
	}
	if entries, err := os.ReadDir(e.dir); err == nil && len(entries) > 0 {
		db, err := indicis.OpenWriter(ctx, e.dir)
		if err != nil {
			return err
		}
		st, err := db.Stats(ctx)
		if err != nil {
			db.Close()
			return err
		}
		e.db = db
		e.gen = st.Generation
		return nil
	}
	// Configure only after the empty-directory check. The option itself
	// creates a file and would otherwise be mistaken for a live store.
	if err := indicis.ConfigureCompactColumns(ctx, e.dir, true); err != nil {
		return fmt.Errorf("enable RC7 compact columns: %w", err)
	}
	db, err := indicisClient(e.packed).CreateWriter(ctx, e.dir)
	if err != nil {
		return err
	}
	st, err := db.PublishDirectory(ctx, 1)
	if err != nil {
		db.Close()
		return err
	}
	e.db = db
	e.gen = st.Generation
	return nil
}

func (e *extCodeSearch) publishLocked(ctx context.Context) error {
	if !e.dirty || e.db == nil {
		return nil
	}
	if err := e.flushGeneration(ctx); err != nil {
		return err
	}
	return e.collectGeneration(ctx)
}

func (e *extCodeSearch) flushGeneration(ctx context.Context) error {
	t := time.Now()
	if err := e.writer.Flush(ctx); err != nil {
		return fmt.Errorf("indicis flush: %w", err)
	}
	e.gen = e.writer.Generation()
	e.ingest += time.Since(t)
	indicisTrace("indicis: changes=%d generation=%d ingestion=%s", e.changes, e.gen, e.ingest)
	if os.Getenv("AIDE_INDICIS_POSTINGS") != "0" {
		t = time.Now()
		st, err := e.db.PublishPostings(ctx, e.gen)
		if err != nil {
			return fmt.Errorf("indicis publish postings: %w", err)
		}
		e.gen = st.Generation
		indicisTrace("indicis: published gen=%d postings=%s", e.gen, time.Since(t))

	}
	return nil
}

func (e *extCodeSearch) collectGeneration(ctx context.Context) error {
	t := time.Now()
	if _, err := e.db.Collect(ctx, e.gen, 1, true); err != nil {
		return fmt.Errorf("indicis collect: %w", err)
	}
	indicisTrace("indicis: collect=%s", time.Since(t))
	e.dirty = false
	e.writer = nil
	return nil
}

func (e *extCodeSearch) indexBatch(deleted []string, symbols []*code.Symbol) error {
	keys := make([]indicis.Key, len(deleted))
	for i, id := range deleted {
		keys[i] = indicis.Key{Namespace: "aide", ID: id}
	}
	records := make([]indicis.Record, len(symbols))
	for i, sym := range symbols {
		record := packedRecord("aide", sym.ID, sym)
		record.Fields["path"] = sym.FilePath
		records[i] = record
	}
	return e.writeRecords(keys, records)
}

func (e *extCodeSearch) writeRecords(deleted []indicis.Key, records []indicis.Record) error {
	if len(deleted)+len(records) == 0 {
		return nil
	}
	ctx := context.Background()
	if err := e.ensureDB(ctx); err != nil {
		return err
	}
	if e.writer == nil {
		var w *indicis.BulkWriter
		var err error
		if os.Getenv("AIDE_INDICIS_PIPELINE") != "0" {
			w, err = e.db.PipelinedBulkWriter(ctx, e.gen, indicis.BulkOptions{})
		} else {
			w, err = e.db.BulkWriter(e.gen, indicis.BulkOptions{})
		}
		if err != nil {
			return err
		}
		e.writer = w
	}
	e.dirty = true
	t := time.Now()
	for _, key := range deleted {
		if err := e.writer.Delete(ctx, key); err != nil {
			return err
		}
	}
	for _, record := range records {
		if err := e.writer.Upsert(ctx, record); err != nil {
			return err
		}
	}
	e.changes += len(deleted) + len(records)
	e.ingest += time.Since(t)
	if e.gen != e.writer.Generation() {
		e.gen = e.writer.Generation()
		indicisTrace("indicis: generation=%d changes=%d ingestion=%s", e.gen, e.changes, e.ingest)
	}
	return nil
}

func (e *extCodeSearch) ensureReader(ctx context.Context) error {
	if e.dirty {
		if err := e.publishLocked(ctx); err != nil {
			return err
		}
	}
	if e.db != nil {
		e.db.Close()
		e.db = nil
	}
	if e.reader != nil {
		return nil
	}
	return e.openReader(ctx)
}

func (e *extCodeSearch) openReader(ctx context.Context) error {
	opts := indicis.OpenOptions{
		Residency: indicisResidency(),
		Budget:    indicisBudgetBytes(),
		Workspace: 16 << 20,
		Shared:    e.pool,
		ReadOnly:  true,
	}
	if opts.Residency == indicis.ResidencyFull {
		// A zero derived budget disables trigram acceleration.
		opts.Shared = nil
		opts.Engines = []indicis.Engine{indicis.Trigram}
	}
	t0 := time.Now()
	r, err := indicis.Open(ctx, e.dir, opts)
	if err != nil {
		return fmt.Errorf("indicis Open(%s): %w", opts.Residency, err)
	}
	indicisTrace("indicis: opened reader mode=%s budget=%d open=%s", r.Residency(), opts.Budget, time.Since(t0))
	e.reader = r
	e.recent = nil
	return nil
}

func (e *extCodeSearch) search(cs *CodeStore, query string, opts code.SearchOptions) ([]*CodeSearchResult, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if cs.packed != nil && cs.pages().closed {
		return nil, fmt.Errorf("packed code store closed")
	}
	ctx := context.Background()
	if !e.holding && !e.dirty && e.reader == nil {
		entries, err := os.ReadDir(e.dir)
		if err != nil {
			return nil, err
		}
		if len(entries) == 0 {
			return nil, nil
		}
	}
	if e.holding {
		if e.reader == nil {
			return nil, nil
		}
	} else if err := e.ensureReader(ctx); err != nil {
		return nil, err
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 20
	}
	var predicates []any
	if opts.Kind != "" {
		predicates = append(predicates, map[string]any{"eq": []string{"kind", opts.Kind}})
	}
	if opts.Language != "" {
		predicates = append(predicates, map[string]any{"eq": []string{"lang", opts.Language}})
	}
	if cs.packed == nil && opts.FilePath != "" {
		predicates = append(predicates, map[string]any{"contains": []string{"path", opts.FilePath}})
	}
	var filter any
	if len(predicates) > 0 {
		filter = map[string]any{"all": predicates}
	}
	literal := strings.Trim(query, "*")
	text := strings.ToLower(literal)
	// Joined query words capture the identifier a user spelled as "New Server".
	var joined string
	if words := strings.Fields(literal); len(words) > 1 {
		joined = strings.Join(words, "")
	}
	var hits []indicis.Hit
	if prev := e.recent; prev != nil && prev.text == text && prev.opts == opts {
		hits = prev.hits
	} else {
		// Include the normal navigation window even for limit=1 so that
		// identical scores can be resolved by source location rather than ULID.
		q := indicis.Query{Filter: filter, Text: text, Limit: max(limit, 20)}
		// Common words in signatures can crowd a split identifier out
		// before its complete spelling receives a boost.
		if joined != "" {
			q.Limit = max(q.Limit, 64)
		}
		if cs.packed != nil && opts.FilePath != "" {
			matches := cs.pages().namespaces(opts.FilePath)
			if len(matches) == 0 {
				return nil, nil
			}
			if len(matches) < len(cs.pages().byID) {
				q.Namespaces = matches
			}
		}
		res, _, err := e.reader.Search(ctx, q)
		if err != nil {
			return nil, fmt.Errorf("indicis search failed: %w", err)
		}
		hits = res.Hits
		if limit <= 64 && len(text)+len(opts.Kind)+len(opts.Language)+len(opts.FilePath) <= 1024 {
			if e.recent == nil {
				e.recent = &recentSearch{}
				if e.packed {
					e.recent.pages = newSymbolPageCache()
				}
			}
			e.recent.text, e.recent.opts, e.recent.hits = text, opts, hits
		}
	}
	// Without post-filtering or a score boost, strictly lower scores cannot
	// enter the result set. Retain all ties in the fetched window before
	// resolving packed pages, including the expanded limit=1 candidates.
	if cs.packed != nil && joined == "" && limit < len(hits) && opts.Kind == "" && opts.Language == "" && opts.FilePath == "" {
		n := limit
		for n < len(hits) && hits[n].Score == hits[limit-1].Score {
			n++
		}
		hits = hits[:n]
	}
	var resolved []*code.Symbol
	if cs.packed != nil {
		var err error
		resolved, err = cs.packedHits(hits)
		if err != nil {
			return nil, fmt.Errorf("resolve indicis search hits: %w", err)
		}
	}
	results := make([]*CodeSearchResult, 0, len(hits))
	for i, hit := range hits {
		var sym *code.Symbol
		var err error
		if cs.packed != nil {
			sym = resolved[i]
		} else {
			sym, err = cs.searchSymbol(hit.ID, cs.retainPrevious)
		}
		if err != nil {
			return nil, fmt.Errorf("indicis hit %q cannot be resolved in code store: %w", hit.ID, err)
		}
		if cs.packed == nil && sym.ID != hit.ID {
			return nil, fmt.Errorf("indicis hit %q resolved to mismatched symbol %q", hit.ID, sym.ID)
		}
		if opts.Kind != "" && sym.Kind != opts.Kind {
			continue
		}
		if opts.Language != "" && sym.Language != opts.Language {
			continue
		}
		if opts.FilePath != "" && !strings.Contains(sym.FilePath, opts.FilePath) {
			continue
		}
		// One extra field-weight step for the complete identifier. Keep
		// word-only matches and do not introduce any new candidates.
		score := hit.Score
		if joined != "" && strings.EqualFold(sym.Name, joined) {
			score *= 2
		}
		results = append(results, &CodeSearchResult{Symbol: sym, Score: score})
	}
	// Rerank ties using the current spelling, even on a case-folded cache hit.
	// Prefer exact names, matching case, definitions, then shallower paths.
	spelling := literal
	if joined != "" {
		spelling = joined
	}
	slices.SortStableFunc(results, func(a, b *CodeSearchResult) int {
		if d := cmp.Compare(b.Score, a.Score); d != 0 {
			return d
		}
		x, y := a.Symbol, b.Symbol
		if ax, bx := strings.EqualFold(x.Name, spelling), strings.EqualFold(y.Name, spelling); ax != bx {
			if ax {
				return -1
			}
			return 1
		}
		if ax, bx := x.Name == spelling, y.Name == spelling; ax != bx {
			if ax {
				return -1
			}
			return 1
		}
		if ax, bx := hasDefinitionBody(x), hasDefinitionBody(y); ax != bx {
			if ax {
				return -1
			}
			return 1
		}
		if ax, bx := strings.Contains(x.Name, spelling), strings.Contains(y.Name, spelling); ax != bx {
			if ax {
				return -1
			}
			return 1
		}
		px, py := filepath.ToSlash(x.FilePath), filepath.ToSlash(y.FilePath)
		return cmp.Or(cmp.Compare(strings.Count(px, "/"), strings.Count(py, "/")), strings.Compare(px, py), cmp.Compare(x.StartLine, y.StartLine), strings.Compare(x.Name, y.Name), strings.Compare(x.Signature, y.Signature))
	})
	return results[:min(limit, len(results))], nil
}

func (e *extCodeSearch) clear() error {
	// Do not close or replace the directory under an active commit.
	if e.writer != nil {
		if err := e.writer.Discard(); err != nil {
			return fmt.Errorf("indicis drain: %w", err)
		}
	}
	if e.reader != nil {
		e.reader.Close()
		e.reader = nil
		e.recent = nil
	}
	if e.db != nil {
		e.db.Close()
		e.db = nil
	}
	e.dirty = false
	e.writer = nil
	e.gen = 0
	if err := os.RemoveAll(e.dir); err != nil {
		return err
	}
	return os.MkdirAll(e.dir, 0o700)
}

func (e *extCodeSearch) close() error {
	ctx := context.Background()
	var pubErr error
	if e.dirty {
		pubErr = e.publishLocked(ctx)
	}
	if e.reader != nil {
		e.reader.Close()
		e.reader = nil
		e.recent = nil
	}
	if e.db != nil {
		e.db.Close()
		e.db = nil
	}
	return pubErr
}

// Validate the packed generation pair, or recover the derived search index from Bolt.
func (e *extCodeSearch) check(cs *CodeStore) error {
	if cs.packed != nil {
		return cs.checkPackedPair()
	}
	if e.holding {
		return nil
	}
	if e.dirty && !cs.searchDirty {
		if err := e.publishLocked(context.Background()); err != nil {
			return err
		}
	}
	if cs.externalModified && !cs.searchDirty {
		if err := e.finishPublication(cs); err != nil {
			return err
		}
		cs.externalModified = false
		return nil
	}
	entries, err := os.ReadDir(e.dir)
	if err != nil {
		return err
	}
	var pin packedPin
	var rebuild bool
	if err = cs.db.View(func(tx *bolt.Tx) error {
		first, _ := tx.Bucket(BucketSymbols).Cursor().First()
		meta := tx.Bucket(BucketCodeMeta)
		rebuild = cs.searchDirty || meta.Get([]byte("search_dirty")) != nil
		if saved := meta.Get([]byte("indicis_pin")); saved != nil {
			rebuild = rebuild || json.Unmarshal(saved, &pin) != nil || pin.Generation == 0
		}
		if pin.Generation == 0 {
			rebuild = rebuild || first != nil || len(entries) != 0
		} else if len(entries) == 0 {
			rebuild = true
		}
		return nil
	}); err != nil {
		return err
	}
	if !rebuild {
		if pin.Generation == 0 {
			return nil
		}
		ctx := context.Background()
		if err = e.ensureReader(ctx); err == nil {
			if gen, err := e.reader.Generation(ctx); err == nil {
				if actual, err := searchPin(e.dir, gen); err == nil && actual == pin {
					e.gen = gen
					return nil
				}
			}
		}
	}
	cs.searchDirty = true
	if err = cs.db.Update(func(tx *bolt.Tx) error { return tx.Bucket(BucketCodeMeta).Put([]byte("search_dirty"), []byte{1}) }); err != nil {
		return err
	}
	if err = e.clear(); err != nil {
		return err
	}
	err = cs.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(BucketSymbols).ForEach(func(_, v []byte) error {
			var sym code.Symbol
			if err := json.Unmarshal(v, &sym); err != nil {
				return err
			}
			return e.indexBatch(nil, []*code.Symbol{&sym})
		})
	})
	if err != nil {
		e.clear()
		return err
	}
	if err = e.publishLocked(context.Background()); err != nil {
		e.clear()
		return err
	}
	if err = e.finishPublication(cs); err != nil {
		return err
	}
	cs.searchDirty = false
	cs.externalModified = false
	return nil
}

// BeginChanges is called under LockIndex. Keep the last published reader
// available across bounded Bolt writes and publish once at the watcher barrier.
func (e *extCodeSearch) beginChanges(s *CodeStore) (func() error, error) {
	if s.packed != nil {
		return s.packedChanges()
	}
	defer s.lockWrite()()
	if e.holding || s.searchDirty {
		return nil, fmt.Errorf("code search not ready for changes")
	}
	if e.reader == nil {
		entries, err := os.ReadDir(e.dir)
		if err != nil {
			return nil, err
		}
		if e.dirty || len(entries) > 0 {
			if err = e.ensureReader(context.Background()); err != nil {
				return nil, err
			}
		}
	}
	e.holding = true
	s.retainPrevious = e.reader != nil
	return func() error {
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
		ctx := context.Background()
		// Only the writer touches dirty, db and writer while holding is true.
		// Readers use the previous generation and its retained Bolt bodies.
		var err error
		if s.searchDirty {
			err = fmt.Errorf("code search update failed")
		} else if e.dirty {
			err = e.flushGeneration(ctx)
			if err == nil {
				next := extCodeSearch{dir: e.dir, pool: e.pool}
				err = next.openReader(ctx)
				if err == nil {
					s.swapSearchReader(next.reader)
					err = e.collectGeneration(ctx)
				}
			}
		}
		// Old readers drained at swap. Retiring the Bolt bucket may
		// take time, so keep the new search generation available.
		if err == nil && s.externalModified {
			err = e.finishPublication(s)
			if err == nil {
				s.externalModified = false
			}
		}
		s.viewMu.Lock()
		e.holding = false
		s.retainPrevious = false
		if err != nil {
			s.searchDirty = true
		}
		s.viewMu.Unlock()
		return err
	}, nil
}

// Drain old searches before collection can reclaim their blocks. The new
// reader resolves even reused IDs against the current Bolt generation.
func (s *CodeStore) swapSearchReader(next *indicis.CollectionReader) {
	s.viewMu.Lock()
	old := s.nativeSearch().reader
	s.nativeSearch().reader = next
	s.nativeSearch().recent = nil
	s.retainPrevious = false
	s.viewMu.Unlock()
	if old != nil {
		old.Close()
	}
}

// Record the search manifest and retire previous bodies together. A crash
// before this transaction leaves the dirty marker for reconstruction.
func (e *extCodeSearch) finishPublication(cs *CodeStore) error {
	pin, err := searchPin(e.dir, e.gen)
	if err != nil {
		return err
	}
	data, err := json.Marshal(pin)
	if err != nil {
		return err
	}
	return cs.db.Update(func(tx *bolt.Tx) error {
		meta := tx.Bucket(BucketCodeMeta)
		if err := meta.Delete([]byte("search_dirty")); err != nil {
			return err
		}

		if tx.Bucket(previousSymbols) != nil {
			if err := tx.DeleteBucket(previousSymbols); err != nil {
				return err
			}
		}
		if pin.Generation == 0 {
			return meta.Delete([]byte("indicis_pin"))
		}
		return meta.Put([]byte("indicis_pin"), data)
	})
}

// The lookup and the reader are protected by the same CodeStore view lock.
// Prefer the retained value even when a caller explicitly reused an ID.
func (cs *CodeStore) searchSymbol(id string, holding bool) (*code.Symbol, error) {
	if !holding {
		return cs.GetSymbol(id)
	}
	var sym code.Symbol
	err := cs.db.View(func(tx *bolt.Tx) error {
		key := []byte(id)
		if b := tx.Bucket(previousSymbols); b != nil {
			if v := b.Get(key); v != nil {
				return json.Unmarshal(v, &sym)
			}
		}
		data := tx.Bucket(BucketSymbols).Get(key)
		if data == nil {
			return ErrNotFound
		}
		return json.Unmarshal(data, &sym)
	})
	return &sym, err
}
