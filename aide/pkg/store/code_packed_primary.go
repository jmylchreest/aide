//go:build indicis_backend

package store

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"time"

	"github.com/gofrs/flock"
	"github.com/golang/snappy"
	"github.com/jmylchreest/aide/aide/pkg/code"
	idx "github.com/jmylchreest/indicis/go"
	"github.com/oklog/ulid/v2"
)

var packedContext = context.Background()

type pageInfo struct {
	Info         code.FileInfo
	S, R, SC, RC int
	FileID       uint64
}

type packedRoot struct {
	Version  int       `json:"version"`
	Catalog  int       `json:"catalog"`
	NextFile uint64    `json:"nextFile"`
	Search   packedPin `json:"search"`
}

type packedData struct {
	owner         *CodeStore
	lock          *flock.Flock
	closed        bool
	clearing      bool
	notifications []string
	dir           string
	gen           uint64
	reader        *idx.CollectionReader
	writer        *idx.GroupWriter
	files         map[string]pageInfo
	byID          map[string]string
	nextFile      uint64
	pin           packedPin
	touched       map[string]bool
	pending       *packedData
	moved         int
	checkpoint    func(string) error
	delta         idx.Changes
	parts         rangeFiles
	buffered      []primaryEdit
	size, cat     int
	failed        bool
}

const span = 24000

// A packed store spans two independently durable directories. Hold the
// checkout lock across recovery, reads and publication, as Bolt does.
func openPacked(loc CodeLocation) (*CodeStore, error) {
	lock := flock.New(loc.Index + ".lock")
	ok, err := lock.TryLock()
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("packed code store already open: %s", loc.Index)
	}
	s, err := openPackedPrimary(loc.Index, loc.Search)
	if err != nil {
		_ = lock.Unlock()
		return nil, err
	}
	s.pages().lock = lock
	if err = s.checkPackedPair(); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

func openPackedPrimary(path, search string) (_ *CodeStore, err error) {
	ext, err := newNativeSearch(search, true)
	if err != nil {
		return nil, err
	}
	d := &packedData{dir: path, files: map[string]pageInfo{}, byID: make(map[string]string), nextFile: 1}
	s := &CodeStore{packed: d, ext: ext, searchPath: search}
	d.owner = s
	if _, e := os.Stat(path + ".incomplete"); !os.IsNotExist(e) {
		return nil, fmt.Errorf("unfinished packed build, rebuild the isolated derived code index")
	}
	if _, e := os.Stat(path); os.IsNotExist(e) {
		return s, nil
	}
	d.gen, err = idx.RecoverRanges(packedContext, path)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil && d.reader != nil {
			d.reader.Close()
		}
	}()
	if err = d.reopen(); err != nil {
		return nil, err
	}
	var root packedRoot
	if err = d.read("root", "root", 1, &root); err != nil {
		return nil, fmt.Errorf("cannot read v2 code catalog, rebuild the derived code index: %w", err)
	}
	if root.Version != 2 || root.Catalog < 1 || root.NextFile == 0 {
		return nil, fmt.Errorf("invalid v2 code catalog, rebuild the derived code index")
	}
	d.cat, d.nextFile, d.pin = root.Catalog, root.NextFile, root.Search
	if err = d.read("cat", "files", d.cat, &d.files); err != nil {
		return nil, err
	}
	if err = d.restorePaths(); err != nil {
		return nil, err
	}
	return s, nil
}

func (d *packedData) reopen() error {
	if d.reader != nil {
		d.reader.Close()
	}
	var e error
	spec := idx.SecondaryFields{}
	file := d.dir + ".keys-" + strconv.FormatUint(d.gen, 10)
	sha, err := os.ReadFile(file + ".sha")
	if os.IsNotExist(err) {
		start := time.Now()
		digest, err := idx.BuildSecondary(packedContext, d.dir, file, d.gen, spec)
		if err != nil {
			return err
		}
		sha = []byte(digest)
		if err = os.WriteFile(file+".sha", sha, 0600); err != nil {
			return err
		}
		indicisTrace("built primary locator %s in %s", file, time.Since(start))
	} else if err != nil {
		return err
	}
	d.reader, e = idx.Open(packedContext, d.dir, idx.OpenOptions{Residency: idx.ResidencyBudgeted, ReadOnly: true, Budget: 32 << 20, Workspace: 32 << 20})
	if e != nil {
		return e
	}
	if err := d.reader.AttachSecondary(packedContext, file, spec, string(sha)); err != nil {
		return err
	}
	g, e := d.reader.Generation(packedContext)
	if e != nil || g != d.gen {
		return fmt.Errorf("generation %d expected %d %v", g, d.gen, e)
	}
	return nil
}

func (d *packedData) start() error {
	if d.writer != nil {
		return nil
	}
	if err := os.WriteFile(d.dir+".incomplete", nil, 0600); err != nil {
		return err
	}
	c := idx.NativeClient{Weights: map[string]any{"policy": map[string]any{"text": map[string]any{"kind": "text"}, "data": map[string]any{"kind": "bytes", "project": true}}}}
	if d.gen == 0 {
		if e := os.MkdirAll(d.dir, 0700); e != nil {
			return e
		}
		if e := idx.ConfigureBlockRows(packedContext, d.dir, 8); e != nil {
			return e
		}
		tmp, e := os.MkdirTemp("", "seed")
		if e != nil {
			return e
		}
		defer os.RemoveAll(tmp)
		once := false
		d.gen, e = c.ImportStreamWithLeafRows(packedContext, d.dir, tmp, 128, func() (idx.Record, error) {
			if once {
				return idx.Record{}, io.EOF
			}
			once = true
			return idx.Record{Namespace: "format", ID: "1", Text: "AIDE"}, nil
		})
		if e != nil {
			return fmt.Errorf("init: %w", e)
		}
	}
	var e error
	d.writer, e = c.OpenGroupWriter(packedContext, d.dir, d.gen, idx.GroupOptions{Journalled: true, Pipelined: true, Incremental: true, Requests: 1, Bytes: 8 << 20, Checkpoint: &idx.CheckpointOptions{Packed: true, Batches: 8, Bytes: 48 << 20, Interval: 10 * time.Second}})
	return e
}

func key5(ns, path string, i int) idx.Key {
	return idx.Key{Namespace: ns, ID: path + "#" + strconv.Itoa(i)}
}

func (d *packedData) read(ns, path string, n int, dst any) error {
	if n == 0 {
		return nil
	}
	if d.reader == nil {
		return fmt.Errorf("no published primary reader for %s %q", ns, path)
	}
	var buf []byte
	for first := 0; first < n; first += 64 {
		keys := []idx.Key{}
		for i := first; i < min(n, first+64); i++ {
			keys = append(keys, key5(ns, path, i))
		}
		vals, g, e := d.reader.LookupBytes(packedContext, keys, "data")
		if e != nil {
			return fmt.Errorf("lookup %s %s: %w", ns, path, e)
		}
		if g != d.gen {
			return fmt.Errorf("lookup stale %d %d", g, d.gen)
		}
		if len(vals) != len(keys) {
			return fmt.Errorf("partial lookup for %s %q", ns, path)
		}
		for _, v := range vals {
			if !v.Found || !v.Present || v.Null {
				return fmt.Errorf("missing %s %s", ns, path)
			}
			if n == 1 {
				// LookupBytes returns an owned slice.
				buf = v.Value
			} else {
				buf = append(buf, v.Value...)
			}
		}
	}
	b, e := snappy.Decode(nil, buf)
	if e != nil {
		return e
	}
	return json.Unmarshal(b, dst)
}

func (d *packedData) submit() error {
	if d.size == 0 {
		return nil
	}
	t, e := d.writer.SubmitWait(packedContext, d.delta, time.Minute)
	if e != nil {
		return fmt.Errorf("submit %d: %w", d.size, e)
	}
	if _, e = t.Wait(); e != nil {
		return fmt.Errorf("receipt: %w", e)
	}
	d.delta = idx.Changes{}
	d.size = 0
	return nil
}

func (d *packedData) put(ns, path string, x any, old int) (int, error) {
	var buf []byte
	if x != nil {
		raw, e := json.Marshal(x)
		if e != nil {
			return 0, e
		}
		buf = snappy.Encode(nil, raw)
	}
	n := (len(buf) + span - 1) / span
	for i := 0; i < max(n, old); i++ {
		var v []byte
		if i < n {
			v = buf[i*span : min(len(buf), (i+1)*span)]
		}
		if e := d.queuePage(key5(ns, path, i), v); e != nil {
			return 0, e
		}
	}
	return n, nil
}

func (d *packedData) flushPrimary() error {
	if d.writer == nil {
		return nil
	}
	if d.failed {
		return fmt.Errorf("storage failed")
	}
	n, e := d.put("cat", "files", d.files, d.cat)
	if e != nil {
		return e
	}
	d.cat = n
	root := packedRoot{Version: 2, Catalog: n, NextFile: d.nextFile, Search: d.pin}
	if _, e = d.put("root", "root", root, 1); e != nil {
		return e
	}
	if e = d.writePages(); e != nil {
		return e
	}
	head, e := d.writer.Flush()
	if e != nil {
		return e
	}
	if e = d.writer.Close(); e != nil {
		return e
	}
	d.writer = nil
	d.gen = head
	return nil
}

func (d *packedData) syms(path string, info pageInfo) ([]*code.Symbol, error) {
	rows, err := d.storedSyms(path, info)
	if err != nil {
		return nil, err
	}
	return symbolsOf(rows), nil
}

func (d *packedData) refs(path string) ([]*code.Reference, error) {
	info := d.files[path]
	var rows []*code.Reference
	e := d.read("references", path, info.RC, &rows)
	if e != nil {
		return nil, e
	}
	if len(rows) != info.R {
		return nil, fmt.Errorf("wrong refs %s", path)
	}
	for _, r := range rows {
		if r == nil || r.FilePath != "" {
			return nil, fmt.Errorf("invalid reference row for %q", path)
		}
		r.FilePath = path
	}
	return rows, nil
}

func (d *packedData) paths() []string {
	a := make([]string, 0, len(d.files))
	for k := range d.files {
		a = append(a, k)
	}
	slices.Sort(a)
	return a
}

// A delta reads the immutable pages of the last published pair.
func (s *CodeStore) stagePacked(d *packedData, batch []code.FileBatch) (err error) {
	if d.failed {
		return fmt.Errorf("previous packed update failed")
	}
	defer func() {
		if err != nil {
			d.failed = true
		}
	}()
	if err = d.start(); err != nil {
		return
	}
	var del []idx.Key
	var add []idx.Record
	if d.touched == nil {
		d.touched = make(map[string]bool)
	}
	for _, f := range batch {
		p := f.Path
		// A delta always reads the last published pages. A second delta
		// for this path would compare against the wrong generation.
		if d.touched[p] {
			return fmt.Errorf("duplicate file %q in one packed update", p)
		}
		d.touched[p] = true
		d.notifications = append(d.notifications, p)
		if p == "" {
			return fmt.Errorf("empty file path")
		}
		for _, sym := range f.Symbols {
			if sym == nil {
				return fmt.Errorf("nil symbol for %q", p)
			}
		}
		for _, ref := range f.References {
			if ref == nil {
				return fmt.Errorf("nil reference for %q", p)
			}
		}
		old := d.files[p]
		if f.Removed && (len(f.Symbols) != 0 || len(f.References) != 0) {
			return fmt.Errorf("deleted file %q contains rows", p)
		}
		if old.FileID == 0 && f.Removed {
			continue
		}
		if old.FileID == 0 {
			if p == "" || d.nextFile == ^uint64(0) {
				return fmt.Errorf("cannot allocate file key for %q", p)
			}
			old.FileID = d.nextFile
			d.nextFile++
			d.byID[packedToken(old.FileID)] = p
		}
		rows, e := d.stageSymbols(p, old, f.Symbols, &del, &add)
		if e != nil {
			return e
		}
		refs := make([]code.Reference, len(f.References))
		for i, r := range f.References {
			r.FilePath = p
			if r.ID == "" {
				r.ID = ulid.Make().String()
			}
			if r.CreatedAt.IsZero() {
				r.CreatedAt = time.Now()
			}
			refs[i] = *r
			refs[i].FilePath = ""
		}
		var sy, rf any
		if len(rows) > 0 {
			sy = rows
		}
		if len(refs) > 0 {
			rf = refs
		}
		sc, e := d.put("symbols", p, sy, old.SC)
		if e != nil {
			return e
		}
		rc, e := d.put("references", p, rf, old.RC)
		if e != nil {
			return e
		}
		if f.Removed {
			delete(d.files, p)
			delete(d.byID, packedToken(old.FileID))
		} else {
			d.files[p] = pageInfo{
				Info: code.FileInfo{Path: p, ContentHash: f.ContentHash, ParserFingerprint: f.ParserFingerprint, ModTime: f.ModTime, SizeBytes: f.SizeBytes, Tokens: code.EstimateTokensFromSize(p, f.SizeBytes)},
				S:    len(rows), R: len(refs), SC: sc, RC: rc, FileID: old.FileID,
			}
		}
	}
	if len(del)+len(add) > 0 {
		if err = s.nativeSearch().writeRecords(del, add); err != nil {
			return err
		}
	}
	return nil
}

// Retain small decoded symbol pages only on the current published reader.
type symbolPageCache struct {
	budget, used int
	pages        map[string][]storedSymbol
}

func newSymbolPageCache() *symbolPageCache {
	// An on-demand Go cache, in addition to the native reader budget.
	// Keep its estimate below 1 MiB even in fully resident mode.
	budget := min(1<<20, indicisBudgetBytes()/32)
	if budget == 0 || indicisResidency() == idx.ResidencyLazy {
		return nil
	}
	return &symbolPageCache{budget: int(budget)}
}

func (c *symbolPageCache) get(d *packedData, path string) ([]storedSymbol, error) {
	if c != nil {
		if rows, ok := c.pages[path]; ok {
			return rows, nil
		}
	}
	rows, err := d.storedSyms(path, d.files[path])
	if err != nil || c == nil {
		return rows, err
	}
	// Estimate map overhead, backing capacity (rounded up per row), and
	// decoded strings. The path is shared.
	size := 128 + cap(rows)*256 + len(path)
	for i := range rows {
		sym := &rows[i].Symbol
		size += len(sym.ID) + len(sym.Name) + len(sym.Kind) + len(sym.Language) + len(sym.Signature) + len(sym.DocComment)
	}
	if size <= c.budget {
		// Evict in bulk to keep lookups allocation-free on a hit.
		if c.pages == nil || size+c.used > c.budget {
			c.pages = make(map[string][]storedSymbol)
			c.used = 0
		}
		c.pages[path] = rows
		c.used += size
	}
	return rows, nil
}

// Resolve each file once per query. Copy only the chosen symbols out of
// its decoded page so results never pin a large file or an older view.
func (s *CodeStore) packedHits(hits []idx.Hit) ([]*code.Symbol, error) {
	var pages *symbolPageCache
	if recent := s.nativeSearch().recent; recent != nil && len(hits) <= 64 {
		pages = recent.pages
	}
	groups := make(map[string]map[uint64]int)
	for i, hit := range hits {
		if len(hit.ID) < 2 {
			return nil, fmt.Errorf("invalid search slot %q", hit.ID)
		}
		slot, err := strconv.ParseUint(hit.ID[1:], 36, 64)
		if err != nil || slot == 0 || packedToken(slot) != hit.ID {
			return nil, fmt.Errorf("invalid search slot %q", hit.ID)
		}
		if groups[hit.Namespace] == nil {
			groups[hit.Namespace] = make(map[uint64]int)
		}
		if _, ok := groups[hit.Namespace][slot]; ok {
			return nil, fmt.Errorf("duplicate search key %q/%q", hit.Namespace, hit.ID)
		}
		groups[hit.Namespace][slot] = i
	}
	out := make([]*code.Symbol, len(hits))
	for _, hit := range hits {
		wanted := groups[hit.Namespace]
		if len(wanted) == 0 {
			continue
		}
		path, ok := s.pages().byID[hit.Namespace]
		if !ok {
			return nil, fmt.Errorf("unknown file key %q", hit.Namespace)
		}
		rows, err := pages.get(s.pages(), path)
		if err != nil {
			return nil, err
		}
		for i := range rows {
			if j, ok := wanted[rows[i].Slot]; ok {
				sym := rows[i].Symbol
				out[j] = &sym
				delete(wanted, rows[i].Slot)
			}
		}
		if len(wanted) != 0 {
			return nil, fmt.Errorf("missing %d search slots for %q: %w", len(wanted), path, ErrNotFound)
		}
	}
	return out, nil
}

// HasIndexedSymbols avoids reading every page during survey enumeration.
func (s *CodeStore) HasIndexedSymbols(p string) bool {
	if s.packed == nil {
		return false
	}
	s.viewMu.RLock()
	defer s.viewMu.RUnlock()
	return s.pages().files[p].S > 0
}

// MatchesSource avoids loading all symbol pages for every unchanged file.
func (s *CodeStore) MatchesSource(path, hash, parser string) bool {
	if hash == "" || parser == "" {
		return false
	}
	if s.packed == nil {
		old, err := s.GetFileInfo(path)
		return err == nil && old.ContentHash == hash && old.ParserFingerprint == parser
	}
	s.viewMu.RLock()
	defer s.viewMu.RUnlock()
	info, ok := s.pages().files[path]
	return ok && info.Info.ContentHash == hash && info.Info.ParserFingerprint == parser
}
