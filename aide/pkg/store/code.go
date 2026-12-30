// Package store provides storage backends for aide.
// This file implements code symbol storage and search.
package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/analysis/analyzer/custom"
	"github.com/blevesearch/bleve/v2/analysis/analyzer/keyword"
	"github.com/blevesearch/bleve/v2/analysis/token/edgengram"
	"github.com/blevesearch/bleve/v2/analysis/token/lowercase"
	"github.com/blevesearch/bleve/v2/analysis/tokenizer/unicode"
	"github.com/blevesearch/bleve/v2/mapping"
	"github.com/jmylchreest/aide/aide/pkg/code"
	"github.com/oklog/ulid/v2"
	bolt "go.etcd.io/bbolt"
)

// Code-specific bucket names.
var (
	BucketSymbols    = []byte("symbols")
	BucketReferences = []byte("references")
	BucketFileIndex  = []byte("fileindex")
	// BucketSymbolsByFile is keyed by composeFileKey(filePath, symbolID) with
	// nil value. Lets ClearFile range-scan the prefix in O(per-file) instead
	// of ForEach-scanning the full BucketSymbols.
	BucketSymbolsByFile = []byte("symbols_by_file")
	// BucketReferencesByFile is keyed by composeFileKey(filePath, refID) with
	// the name and import flag as the value, so ClearFileReferences can find
	// every per-file ref in O(per-file) and resolve its reverse-index entry
	// without re-fetching the reference body.
	BucketReferencesByFile = []byte("references_by_file")
	// BucketRefIndex stores composeNameRefKey(symbolName, refID) keys with nil
	// values — a reverse index keyed by the called symbol's name. Range-scan
	// the symbolName prefix to enumerate every reference to that name.
	// Replaces the previous JSON-slice format from schema v1.
	BucketRefIndex = []byte("refindex")
	BucketCodeMeta = []byte("code_meta")
)

// SetFileChangeHandler subscribes to committed file replacements and removals.
// The callback runs under the writer lock and must only enqueue work. An
// empty path means the entire index was cleared.
func (s *CodeStore) SetFileChangeHandler(fn func(string)) {
	defer s.lockWrite()()
	s.onFileChange = fn
}

// CodeStore provides symbol storage and search.
type CodeStore struct {
	compactRefs      bool
	retainPrevious   bool
	onFileChange     func(string)
	writeMu          sync.Mutex
	viewMu           sync.RWMutex
	indexMu          sync.Mutex
	searchDirty      bool
	db               *bolt.DB
	search           bleve.Index
	ext              externalSearch
	externalModified bool
	packed           packedIndex
	searchPath       string
	releaseProfile   func() error
}

// Writers serialize independently of the search view. A watcher with a pinned reader can
// keep the view readable while it prepares a replacement generation.
func (s *CodeStore) lockWrite() func() {
	s.writeMu.Lock()
	s.viewMu.Lock()
	return func() { s.viewMu.Unlock(); s.writeMu.Unlock() }
}

// CodeSearchResult represents a symbol search match with score.
type CodeSearchResult struct {
	Symbol *code.Symbol
	Score  float64
}

// NewCodeStore creates a new code store.
// dbPath: path to BBolt database (e.g., .aide/code/index.db)
// searchPath: path to Bleve index (e.g., .aide/code/search.bleve)
func NewCodeStore(dbPath, searchPath string) (*CodeStore, error) {
	return CodeLocation{Index: dbPath, Search: searchPath}.Open()
}

// Open uses the record format and both paths selected together for this checkout.
func (loc CodeLocation) Open() (*CodeStore, error) {
	if err := loc.validate(); err != nil {
		return nil, err
	}
	if loc.checkout != "" {
		return loc.openCheckout()
	}
	return loc.openStore()
}

// Migration opens an isolated candidate while already holding the checkout lock.
func (loc CodeLocation) openStore() (*CodeStore, error) {
	dbPath, searchPath := loc.Index, loc.Search
	// Ensure directories exist
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, fmt.Errorf("failed to create db directory: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(searchPath), 0o755); err != nil {
		return nil, fmt.Errorf("failed to create search directory: %w", err)
	}

	if loc.IsPacked() {
		return openPacked(loc)
	}
	db, err := bolt.Open(dbPath, 0o600, indexerBoltOptions(1*time.Second))
	if err != nil {
		return nil, fmt.Errorf("failed to open code db: %w", err)
	}

	// Initialize buckets
	err = db.Update(func(tx *bolt.Tx) error {
		buckets := [][]byte{BucketSymbols, BucketReferences, BucketFileIndex, BucketRefIndex, BucketSymbolsByFile, BucketReferencesByFile, BucketCodeMeta}
		for _, bucket := range buckets {
			if _, err := tx.CreateBucketIfNotExists(bucket); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to initialize buckets: %w", err)
	}

	if err := loc.migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("code schema migration failed: %w", err)
	}

	if loc.backend == boltIndicis {
		ext, err := openExternal(searchPath)
		if err != nil {
			_ = db.Close()
			return nil, err
		}
		cs := &CodeStore{db: db, ext: ext, searchPath: searchPath, compactRefs: loc.compact}
		if err = ext.check(cs); err != nil {
			_ = ext.close()
			_ = db.Close()
			return nil, err
		}
		return cs, nil
	}

	// Open or create Bleve search index (auto-recovers from corruption)
	index, err := openOrCreateBleveIndex(searchPath, buildCodeIndexMapping, "code")
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to create/open code search index: %w", err)
	}

	cs := &CodeStore{
		compactRefs: loc.compact,
		db:          db,
		search:      index,
		searchPath:  searchPath,
	}

	if err := cs.ensureCodeSearchMapping(searchPath, false); err != nil {
		cs.Close()
		return nil, fmt.Errorf("code search mapping check failed: %w", err)
	}

	return cs, nil
}

// buildCodeIndexMapping creates a mapping for symbol search.
func buildCodeIndexMapping() (mapping.IndexMapping, error) {
	indexMapping := bleve.NewIndexMapping()

	// Standard analyzer with lowercase
	err := indexMapping.AddCustomAnalyzer("standard_lower", map[string]interface{}{
		"type":      custom.Name,
		"tokenizer": unicode.Name,
		"token_filters": []string{
			lowercase.Name,
		},
	})
	if err != nil {
		return nil, err
	}

	// Edge n-gram for prefix matching (get -> getUser)
	err = indexMapping.AddCustomTokenFilter("edge_ngram_filter", map[string]interface{}{
		"type": edgengram.Name,
		"min":  2.0,
		"max":  15.0,
	})
	if err != nil {
		return nil, err
	}

	err = indexMapping.AddCustomAnalyzer("edge_ngram", map[string]interface{}{
		"type":      custom.Name,
		"tokenizer": unicode.Name,
		"token_filters": []string{
			lowercase.Name,
			"edge_ngram_filter",
		},
	})
	if err != nil {
		return nil, err
	}

	// Document mapping for symbols
	symbolMapping := bleve.NewDocumentMapping()

	// Name field (most important - standard + edge ngram)
	nameField := bleve.NewTextFieldMapping()
	nameField.Analyzer = "standard_lower"
	nameField.Store = true
	symbolMapping.AddFieldMappingsAt("name", nameField)

	nameEdgeField := bleve.NewTextFieldMapping()
	nameEdgeField.Analyzer = "edge_ngram"
	nameEdgeField.Store = false
	nameEdgeField.IncludeInAll = false
	symbolMapping.AddFieldMappingsAt("name_edge", nameEdgeField)

	// Signature field (searchable)
	sigField := bleve.NewTextFieldMapping()
	sigField.Analyzer = "standard_lower"
	sigField.Store = true
	symbolMapping.AddFieldMappingsAt("signature", sigField)

	// Doc comment field
	docField := bleve.NewTextFieldMapping()
	docField.Analyzer = "standard_lower"
	docField.Store = false
	symbolMapping.AddFieldMappingsAt("doc", docField)

	// Keyword fields (exact match filtering)
	kindField := bleve.NewTextFieldMapping()
	kindField.Analyzer = keyword.Name
	symbolMapping.AddFieldMappingsAt("kind", kindField)

	langField := bleve.NewTextFieldMapping()
	langField.Analyzer = keyword.Name
	symbolMapping.AddFieldMappingsAt("lang", langField)

	fileField := bleve.NewTextFieldMapping()
	fileField.Analyzer = keyword.Name
	symbolMapping.AddFieldMappingsAt("file", fileField)

	definition := bleve.NewTextFieldMapping()
	definition.Analyzer = keyword.Name
	definition.Store = false
	definition.IncludeInAll = false
	definition.IncludeTermVectors = false
	definition.DocValues = false
	symbolMapping.AddFieldMappingsAt("definition", definition)

	indexMapping.AddDocumentMapping("symbol", symbolMapping)
	indexMapping.DefaultMapping = symbolMapping

	return indexMapping, nil
}

// CheckSearchIndex checks an already-open store without reparsing any source.
// Serialize the audit with writers. Keep healthy Bleve readers available
// while walking the ID set. A repair still requires an exclusive view.
func (s *CodeStore) CheckSearchIndex() error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.ext != nil {
		s.viewMu.Lock()
		defer s.viewMu.Unlock()
		return s.ext.check(s)
	}
	return s.ensureCodeSearchMapping(s.searchPath, true)
}

// A replacement Bleve index can have the right mapping and document count
// but IDs from a different build. Probe both ends of the Bolt keyspace on
// open. During reconciliation, stream all live IDs without reading document
// bodies or keeping a second copy of the ID set in memory.
func (s *CodeStore) codeSearchIDsMatch(full bool, count uint64) (match bool, err error) {
	if count == 0 {
		return true, nil
	}
	idx, err := s.search.Advanced()
	if err != nil {
		return false, err
	}
	reader, err := idx.Reader()
	if err != nil {
		return false, err
	}
	defer func() { err = errors.Join(err, reader.Close()) }()
	err = s.db.View(func(tx *bolt.Tx) (err error) {
		symbols := tx.Bucket(BucketSymbols)
		if !full {
			c := symbols.Cursor()
			first, _ := c.First()
			last, _ := c.Last()
			for _, key := range [][]byte{first, last} {
				id, err := reader.InternalID(string(key))
				if err != nil || id == nil {
					return err
				}
			}
			match = true
			return nil
		}
		ids, err := reader.DocIDReaderAll()
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, ids.Close()) }()
		for seen := uint64(0); ; seen++ {
			id, err := ids.Next()
			if err != nil {
				return err
			}
			if id == nil {
				match = seen == count
				return nil
			}
			key, err := reader.ExternalID(id)
			if err != nil || symbols.Get([]byte(key)) == nil {
				return err
			}
		}
	})
	return match, err
}

func (s *CodeStore) ensureCodeSearchMapping(searchPath string, full bool) error {
	m, err := buildCodeIndexMapping()
	if err != nil {
		return err
	}
	hash := MappingHash(m)

	// Bleve can be recreated after loss or corruption while Bolt still
	// reports a clean commit and a current mapping. Each symbol owns one
	// document, so compare counts before trusting the derived index.
	var stored string
	var dirty bool
	var symbols int
	if err := s.db.View(func(tx *bolt.Tx) error {
		meta := tx.Bucket(BucketCodeMeta)
		dirty = meta.Get([]byte("search_dirty")) != nil
		stored = string(meta.Get([]byte("search_mapping_hash")))
		symbols = int(tx.Bucket(BucketSymbols).Sequence())
		return nil
	}); err != nil {
		return err
	}
	if s.search != nil && hash == stored && !dirty && !s.searchDirty {
		docs, err := s.search.DocCount()
		if err != nil {
			return fmt.Errorf("count code search documents: %w", err)
		}
		if docs == uint64(symbols) {
			match, err := s.codeSearchIDsMatch(full, docs)
			if err != nil {
				return fmt.Errorf("verify code search IDs: %w", err)
			}
			if match {
				return nil
			}
		}
		log.Printf("store: code index drift (%d symbols, %d documents)", symbols, docs)
	}
	if stored != "" {
		log.Printf("store: rebuilding code search from Bolt")
	}
	s.viewMu.Lock()
	defer s.viewMu.Unlock()
	// Do not serve a partial index if a batch fails. A later check can retry.
	s.searchDirty = true
	if s.search != nil {
		if err := s.search.Close(); err != nil {
			return err
		}
		s.search = nil
	}
	if err := os.RemoveAll(searchPath); err != nil {
		return err
	}
	s.search, err = bleve.New(searchPath, m)
	if err != nil {
		return err
	}

	// Bound memory and avoid a disk commit for each individual symbol.
	err = s.db.View(func(tx *bolt.Tx) error {
		batch := s.search.NewBatch()
		if err := tx.Bucket(BucketSymbols).ForEach(func(k, v []byte) error {
			var sym code.Symbol
			if err := json.Unmarshal(v, &sym); err != nil {
				return fmt.Errorf("decode symbol %q: %w", k, err)
			}
			if err := batch.Index(string(k), buildSymbolBleveDoc(&sym)); err != nil {
				return err
			}
			if batch.Size() >= 512 {
				if err := s.search.Batch(batch); err != nil {
					return err
				}
				batch = s.search.NewBatch()
			}
			return nil
		}); err != nil {
			return err
		}
		if batch.Size() > 0 {
			return s.search.Batch(batch)
		}
		return nil
	})
	if err != nil {
		return err
	}

	// Write new hash.
	err = s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketCodeMeta)
		if b == nil {
			return fmt.Errorf("code meta bucket not found")
		}
		if err := b.Delete([]byte("search_dirty")); err != nil {
			return err
		}
		return b.Put([]byte("search_mapping_hash"), []byte(hash))
	})
	if err == nil {
		s.searchDirty = false
	}
	return err
}

// Close closes the code store.
func (s *CodeStore) Close() (err error) {
	s.indexMu.Lock()
	defer s.indexMu.Unlock()
	if s.releaseProfile != nil {
		defer func() {
			err = errors.Join(err, s.releaseProfile())
			s.releaseProfile = nil
		}()
	}
	defer s.lockWrite()()
	if s.packed != nil {
		return s.packed.close()
	}
	var publishErr error
	if s.ext != nil {
		publishErr = s.ext.close()
		if publishErr == nil && !s.searchDirty && s.externalModified {
			publishErr = s.ext.finishPublication(s)
		}
		s.ext = nil
	}
	if s.search != nil {
		s.search.Close()
		s.search = nil
	}
	if s.db != nil {
		return errors.Join(publishErr, s.db.Close())
	}
	return nil
}

// composeFileKey builds a composite bbolt key for the by-file secondary
// indexes — `<filePath>\x00<id>`. The NUL separator gives a fixed-width
// boundary for prefix range scans, and is illegal in both file paths and
// ULIDs so it can never appear inside the components.
func composeFileKey(filePath, id string) []byte {
	key := make([]byte, 0, len(filePath)+1+len(id))
	key = append(key, filePath...)
	key = append(key, 0x00)
	key = append(key, id...)
	return key
}

// composeNameRefKey builds a composite bbolt key for the reference reverse
// index — `<symbolName>\x00<refID>`. Range-scan the symbolName prefix to
// enumerate every reference to that symbol.
func composeNameRefKey(symbolName, refID string) []byte {
	key := make([]byte, 0, len(symbolName)+1+len(refID))
	key = append(key, symbolName...)
	key = append(key, 0x00)
	key = append(key, refID...)
	return key
}

// fileKeyPrefix returns the prefix used to range-scan all entries for
// filePath in a by-file bucket: `<filePath>\x00`.
func fileKeyPrefix(filePath string) []byte {
	prefix := make([]byte, 0, len(filePath)+1)
	prefix = append(prefix, filePath...)
	prefix = append(prefix, 0x00)
	return prefix
}

// nameRefKeyPrefix returns the prefix used to range-scan all references for
// symbolName in BucketRefIndex: `<symbolName>\x00`.
func nameRefKeyPrefix(symbolName string) []byte {
	prefix := make([]byte, 0, len(symbolName)+1)
	prefix = append(prefix, symbolName...)
	prefix = append(prefix, 0x00)
	return prefix
}

// buildSymbolBleveDoc returns the Bleve document for a symbol. Shared between
// per-record AddSymbol and the bulk IndexFileBatch path so search indexing
// stays consistent across both.
func buildSymbolBleveDoc(sym *code.Symbol) map[string]interface{} {
	doc := map[string]interface{}{
		"name":      sym.Name,
		"name_edge": sym.Name,
		"signature": sym.Signature,
		"doc":       sym.DocComment,
		"kind":      sym.Kind,
		"lang":      sym.Language,
		"file":      sym.FilePath,
	}
	if hasDefinitionBody(sym) {
		doc["definition"] = strings.ToLower(sym.Name)
	}
	return doc
}

// A body or a multiline type span distinguishes likely definitions from
// single-line type mentions emitted by some grammars.
func hasDefinitionBody(sym *code.Symbol) bool {
	return sym.BodyStartLine > 0 || (sym.EndLine > sym.StartLine && (sym.Kind == code.KindClass || sym.Kind == code.KindType || sym.Kind == code.KindInterface))
}

// addSymbolTx writes a symbol to BucketSymbols and records its file-keyed
// secondary-index entry inside an existing tx. The caller is responsible for
// indexing the symbol into the Bleve search index (or for accumulating it
// into a Bleve batch); this helper only touches bbolt.
func (s *CodeStore) addSymbolTx(tx *bolt.Tx, sym *code.Symbol) error {
	if sym.ID == "" {
		sym.ID = ulid.Make().String()
	}
	if sym.CreatedAt.IsZero() {
		sym.CreatedAt = time.Now()
	}

	b := tx.Bucket(BucketSymbols)
	data, err := json.Marshal(sym)
	if err != nil {
		return err
	}
	if err := putCounted(b, []byte(sym.ID), data); err != nil {
		return err
	}
	// File-keyed secondary index: empty value, the key carries everything.
	return tx.Bucket(BucketSymbolsByFile).Put(composeFileKey(sym.FilePath, sym.ID), nil)
}

// Keep the Bolt recovery marker until the external writer has flushed on close.
func (s *CodeStore) indexExternal(ids []string, syms []*code.Symbol) error {
	s.externalModified = true
	err := s.ext.indexBatch(ids, syms)
	if err != nil {
		s.searchDirty = true
	}
	return err
}

// AddSymbol stores a symbol and indexes it for search. Each call opens its
// own bbolt transaction and a single Bleve Index call — fine for ad-hoc
// callers (CLI helpers, tests) but inefficient for indexer hot paths, which
// should use IndexFileBatch instead.
func (s *CodeStore) AddSymbol(sym *code.Symbol) error {
	if s.packed != nil {
		return s.packed.addSymbol(sym)
	}
	defer s.lockWrite()()
	if s.search == nil && s.ext == nil {
		return fmt.Errorf("code search index unavailable")
	}
	err := s.db.Update(func(tx *bolt.Tx) error {
		if s.ext != nil {
			if err := tx.Bucket(BucketCodeMeta).Put([]byte("search_dirty"), []byte{1}); err != nil {
				return err
			}
		}

		return s.addSymbolTx(tx, sym)
	})
	if err != nil {
		return fmt.Errorf("failed to store symbol: %w", err)
	}
	if s.ext != nil {
		return s.indexExternal(nil, []*code.Symbol{sym})
	}
	if err := s.search.Index(sym.ID, buildSymbolBleveDoc(sym)); err != nil {
		return fmt.Errorf("failed to index symbol: %w", err)
	}
	return nil
}

// GetSymbol retrieves a symbol by ID.
func (s *CodeStore) GetSymbol(id string) (*code.Symbol, error) {
	if s.packed != nil {
		s.viewMu.RLock()
		defer s.viewMu.RUnlock()
		return s.packed.getSymbol(id)
	}
	var sym code.Symbol
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketSymbols)
		data := b.Get([]byte(id))
		if data == nil {
			return ErrNotFound
		}
		return json.Unmarshal(data, &sym)
	})
	if err != nil {
		return nil, err
	}
	return &sym, nil
}

// DeleteSymbol removes a symbol by ID from both the primary bucket and the
// file-keyed secondary index, then drops it from the Bleve search index.
func (s *CodeStore) DeleteSymbol(id string) error {
	if s.packed != nil {
		return s.packed.deleteSymbol(id)
	}
	defer s.lockWrite()()
	if s.search == nil && s.ext == nil {
		return fmt.Errorf("code search index unavailable")
	}
	err := s.db.Update(func(tx *bolt.Tx) error {
		if s.ext != nil {
			if err := tx.Bucket(BucketCodeMeta).Put([]byte("search_dirty"), []byte{1}); err != nil {
				return err
			}
		}

		b := tx.Bucket(BucketSymbols)
		data := b.Get([]byte(id))
		if data == nil {
			return ErrNotFound
		}
		var sym code.Symbol
		if err := json.Unmarshal(data, &sym); err != nil {
			return err
		}
		if err := s.savePrevious(tx, id); err != nil {
			return err
		}
		if err := deleteCounted(b, []byte(id)); err != nil {
			return err
		}
		return tx.Bucket(BucketSymbolsByFile).Delete(composeFileKey(sym.FilePath, id))
	})
	if err != nil {
		return err
	}
	if s.ext != nil {
		return s.indexExternal([]string{id}, nil)
	}
	return s.search.Delete(id)
}

// SearchSymbols performs full-text search on symbols.
func (s *CodeStore) SearchSymbols(query string, opts code.SearchOptions) ([]*CodeSearchResult, error) {
	s.viewMu.RLock()
	defer s.viewMu.RUnlock()
	if s.ext != nil {
		// A pending writer can be dirty without invalidating a pinned reader.
		if !s.retainPrevious && s.searchDirty {
			return nil, fmt.Errorf("code search update failed")
		}
		return s.ext.search(s, query, opts)
	}
	if s.search == nil {
		return nil, fmt.Errorf("code search index unavailable")
	}
	if s.searchDirty {
		return nil, fmt.Errorf("code search update failed; run aide code reconcile to rebuild search")
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 20
	}

	// Build query - try multiple strategies to find matches
	lowerQuery := strings.ToLower(query)

	// 1. Exact prefix match on name (for camelCase like getUser)
	prefixQuery := bleve.NewPrefixQuery(lowerQuery)
	prefixQuery.SetField("name")

	// 2. Wildcard containing match (for partial matches)
	wildcardQuery := bleve.NewWildcardQuery("*" + lowerQuery + "*")
	wildcardQuery.SetField("name")

	// 3. Match in signature
	sigQuery := bleve.NewMatchQuery(query)
	sigQuery.SetField("signature")

	// 4. Match in doc comments
	docQuery := bleve.NewMatchQuery(query)
	docQuery.SetField("doc")

	// Boost exact definitions before selecting candidates. The caller may
	// wrap a literal in stars for substring search.
	names := bleve.NewDisjunctionQuery(prefixQuery, wildcardQuery, sigQuery, docQuery)
	if literal := strings.Trim(lowerQuery, "*"); literal != "" {
		definition := bleve.NewTermQuery(literal)
		definition.SetField("definition")
		definition.SetBoost(8)
		names.AddQuery(definition)
	}
	q := bleve.NewConjunctionQuery(names)
	if opts.Kind != "" {
		kind := bleve.NewTermQuery(opts.Kind)
		kind.SetField("kind")
		q.AddQuery(kind)
	}
	if opts.Language != "" {
		lang := bleve.NewTermQuery(opts.Language)
		lang.SetField("lang")
		q.AddQuery(lang)
	}
	if opts.FilePath != "" {
		file := bleve.NewRegexpQuery(".*" + regexp.QuoteMeta(opts.FilePath) + ".*")
		file.SetField("file")
		q.AddQuery(file)
	}
	searchReq := bleve.NewSearchRequest(q)
	searchReq.Size = limit

	// Execute search
	searchResult, err := s.search.Search(searchReq)
	if err != nil {
		return nil, fmt.Errorf("search failed: %w", err)
	}

	// Fetch symbols and apply filters
	results := make([]*CodeSearchResult, 0, len(searchResult.Hits))
	for _, hit := range searchResult.Hits {
		sym, err := s.GetSymbol(hit.ID)
		if err != nil {
			continue
		}

		// Apply filters
		if opts.Kind != "" && sym.Kind != opts.Kind {
			continue
		}
		if opts.Language != "" && sym.Language != opts.Language {
			continue
		}
		if opts.FilePath != "" && !strings.Contains(sym.FilePath, opts.FilePath) {
			continue
		}

		results = append(results, &CodeSearchResult{
			Symbol: sym,
			Score:  hit.Score,
		})
	}

	return results, nil
}

// addReferenceTx writes a reference and updates two secondary indexes inside
// an existing tx:
//
//   - BucketReferencesByFile (keyed by `<filePath>\x00<refID>`, value =
//     tagged symbol name) lets ClearFileReferences enumerate per-file refs and
//     resolve their reverse-index entries in O(per-file) without touching
//     the main reference bucket.
//   - BucketRefIndex (keyed by `<symbolName>\x00<refID>`) is the reverse
//     index used by SearchReferences; one row per (name, ref) pair, range-
//     scanned by the symbolName prefix. The previous JSON-slice format was
//     O(n) per add and read.
func (s *CodeStore) addReferenceTx(tx *bolt.Tx, ref *code.Reference) error {
	if ref.ID == "" {
		ref.ID = ulid.Make().String()
	}
	if ref.CreatedAt.IsZero() {
		ref.CreatedAt = time.Now()
	}

	b := tx.Bucket(BucketReferences)
	var data []byte
	var err error
	if s.compactRefs {
		data, err = encodeReference(ref)
	} else {
		data, err = json.Marshal(ref)
	}
	if err != nil {
		return err
	}
	if err := putCounted(b, []byte(ref.ID), data); err != nil {
		return err
	}
	if err := tx.Bucket(BucketReferencesByFile).Put(composeFileKey(ref.FilePath, ref.ID), encodeFileReference(ref)); err != nil {
		return err
	}
	return tx.Bucket(BucketRefIndex).Put(composeNameRefKey(ref.SymbolName, ref.ID), nil)
}

// AddReference stores a reference. Indexer hot paths should use
// IndexFileBatch instead so all of a file's references commit in one tx.
func (s *CodeStore) AddReference(ref *code.Reference) error {
	if s.packed != nil {
		return s.packed.addReference(ref)
	}
	err := s.db.Update(func(tx *bolt.Tx) error {
		return s.addReferenceTx(tx, ref)
	})
	if err != nil {
		return fmt.Errorf("failed to store reference: %w", err)
	}
	return nil
}

// GetReference retrieves a reference by ID.
func (s *CodeStore) GetReference(id string) (*code.Reference, error) {
	if s.packed != nil {
		s.viewMu.RLock()
		defer s.viewMu.RUnlock()
		return s.packed.getReference(id)
	}
	var ref code.Reference
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketReferences)
		data := b.Get([]byte(id))
		if data == nil {
			return ErrNotFound
		}
		return decodeReference(id, data, &ref)
	})
	if err != nil {
		return nil, err
	}
	return &ref, nil
}

// SearchReferences finds all references to a symbol by name. Range-scans
// BucketRefIndex by the symbolName prefix; each composite key carries the
// reference ID directly so we never reload a slice or count entries upfront.
func (s *CodeStore) SearchReferences(opts code.ReferenceSearchOptions) ([]*code.Reference, error) {
	if s.packed != nil {
		s.viewMu.RLock()
		defer s.viewMu.RUnlock()
		return s.packed.searchReferences(opts)
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 100
	}

	var refs []*code.Reference

	err := s.db.View(func(tx *bolt.Tx) error {
		refIdx := tx.Bucket(BucketRefIndex)
		refBucket := tx.Bucket(BucketReferences)

		prefix := nameRefKeyPrefix(opts.SymbolName)
		c := refIdx.Cursor()
		for k, _ := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, _ = c.Next() {
			if len(refs) >= limit {
				break
			}
			refID := k[len(prefix):]
			var ref code.Reference
			if err := decodeReference(string(refID), refBucket.Get(refID), &ref); err != nil {
				if s.compactRefs {
					return fmt.Errorf("read compact store reference %q: %w", refID, err)
				}
				continue
			}
			if opts.Kind != "" && ref.Kind != opts.Kind {
				continue
			}
			if opts.FilePath != "" && !strings.Contains(ref.FilePath, opts.FilePath) {
				continue
			}
			refs = append(refs, &ref)
		}

		return nil
	})

	if err != nil {
		return nil, fmt.Errorf("failed to search references: %w", err)
	}

	return refs, nil
}

// GetFileReferences returns all references in a given file. Range-scans
// BucketReferencesByFile by the filePath prefix in O(per-file).
func (s *CodeStore) GetFileReferences(filePath string) ([]*code.Reference, error) {
	return s.FileReferenceCandidates(filePath, nil)
}

// FileReferenceCandidates filters by literal substrings before loading reference
// bodies. Nil requests all rows. An empty non-nil list requests none. The caller
// still applies its full rules, including reference kind and file exclusions.
func (s *CodeStore) FileReferenceCandidates(filePath string, names []string) ([]*code.Reference, error) {
	return s.fileReferenceCandidates(filePath, names, false)
}

func (s *CodeStore) fileReferenceCandidates(filePath string, names []string, strict bool) ([]*code.Reference, error) {
	if s.packed != nil {
		s.viewMu.RLock()
		defer s.viewMu.RUnlock()
		return s.packed.fileReferenceCandidates(filePath, names)
	}
	if names != nil && len(names) == 0 {
		return nil, nil
	}
	matches := func(value []byte) bool {
		if names == nil {
			return true
		}
		name, _, _ := fileReferenceName(value)
		for _, fragment := range names {
			if strings.Contains(name, fragment) {
				return true
			}
		}
		return false
	}
	var refs []*code.Reference

	err := s.db.View(func(tx *bolt.Tx) error {
		byFile := tx.Bucket(BucketReferencesByFile)
		refBucket := tx.Bucket(BucketReferences)
		prefix := fileKeyPrefix(filePath)
		c := byFile.Cursor()
		for k, v := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, v = c.Next() {
			if !matches(v) {
				continue
			}
			refID := k[len(prefix):]
			var ref code.Reference
			if err := decodeReference(string(refID), refBucket.Get(refID), &ref); err != nil {
				if s.compactRefs {
					return fmt.Errorf("read compact store reference %q: %w", refID, err)
				}
				if strict {
					return fmt.Errorf("read store reference %q: %w", refID, err)
				}
				continue
			}
			if strict {
				// During migration a stale covering index must not silently
				// change a reference's ID, lookup path or survey import flag.
				name, imp, tagged := fileReferenceName(v)
				if string(refID) != ref.ID || ref.FilePath != filePath || name != ref.SymbolName || tagged && imp != (ref.Kind == code.RefKindImport) {
					return fmt.Errorf("mismatched reference %q in %q", refID, filePath)
				}
			}
			refs = append(refs, &ref)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("failed to get file references: %w", err)
	}

	return refs, nil
}

// clearFileReferencesTx removes every reference whose FilePath equals
// filePath plus its corresponding reverse-index entry, inside an existing tx.
//
// Range-scans BucketReferencesByFile by the filePath prefix to enumerate
// per-file refs in O(per-file). Each by-file row carries the reference's
// SymbolName as its value, which lets us compute the BucketRefIndex
// composite key directly without re-fetching the reference from
// BucketReferences.
func (s *CodeStore) clearFileReferencesTx(tx *bolt.Tx, filePath string) error {
	prefix := fileKeyPrefix(filePath)
	byFile := tx.Bucket(BucketReferencesByFile)
	refBucket := tx.Bucket(BucketReferences)
	refIdx := tx.Bucket(BucketRefIndex)
	c := byFile.Cursor()

	var refIDs []string
	var byFileKeys [][]byte
	var refIdxKeys [][]byte
	for k, v := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, v = c.Next() {
		refID := string(k[len(prefix):])
		refIDs = append(refIDs, refID)
		byFileKeys = append(byFileKeys, append([]byte(nil), k...))
		name, _, _ := fileReferenceName(v)
		refIdxKeys = append(refIdxKeys, composeNameRefKey(name, refID))
	}

	for i, refID := range refIDs {
		if err := deleteCounted(refBucket, []byte(refID)); err != nil {
			return err
		}
		if err := byFile.Delete(byFileKeys[i]); err != nil {
			return err
		}
		if err := refIdx.Delete(refIdxKeys[i]); err != nil {
			return err
		}
	}
	return nil
}

// ClearFileReferences removes all references from a file.
func (s *CodeStore) ClearFileReferences(filePath string) error {
	if s.packed != nil {
		return s.packed.clearFileReferences(filePath)
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		return s.clearFileReferencesTx(tx, filePath)
	})
}

// GetFileInfo retrieves file tracking info.
func (s *CodeStore) GetFileInfo(path string) (*code.FileInfo, error) {
	if s.packed != nil {
		s.viewMu.RLock()
		defer s.viewMu.RUnlock()
		return s.packed.getFileInfo(path)
	}
	var info code.FileInfo
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketFileIndex)
		data := b.Get([]byte(path))
		if data == nil {
			return ErrNotFound
		}
		return json.Unmarshal(data, &info)
	})
	if err != nil {
		return nil, err
	}
	return &info, nil
}

// ListAllFileInfo returns the FileInfo entries for every file currently
// tracked in the index. Used by reconcile passes that need to compare on-disk
// state to the index (missing files, stale mtimes).
func (s *CodeStore) ListAllFileInfo() ([]*code.FileInfo, error) {
	if s.packed != nil {
		s.viewMu.RLock()
		defer s.viewMu.RUnlock()
		return s.packed.listAllFileInfo()
	}
	var infos []*code.FileInfo
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketFileIndex)
		return b.ForEach(func(_, v []byte) error {
			var info code.FileInfo
			if err := json.Unmarshal(v, &info); err != nil {
				return nil
			}
			infos = append(infos, &info)
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	return infos, nil
}

// setFileInfoTx writes FileInfo for a path inside an existing tx.
func (s *CodeStore) setFileInfoTx(tx *bolt.Tx, info *code.FileInfo) error {
	b := tx.Bucket(BucketFileIndex)
	data, err := json.Marshal(info)
	if err != nil {
		return err
	}
	return putCounted(b, []byte(info.Path), data)
}

// SetFileInfo stores file tracking info.
func (s *CodeStore) SetFileInfo(info *code.FileInfo) error {
	if s.packed != nil {
		return s.packed.setFileInfo(info)
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		return s.setFileInfoTx(tx, info)
	})
}

// clearFileTx removes all symbols owned by filePath plus the FileInfo entry
// for that path, and returns the symbol IDs removed so the caller can drop
// them from the Bleve search index.
//
// Uses the file-keyed secondary index BucketSymbolsByFile to enumerate
// per-file symbols in O(per-file). Without this index the previous
// implementation had to ForEach the entire BucketSymbols and JSON-decode
// every row, which was O(total_symbols) per call and dominated wall-clock
// on large repositories.
//
// In-file orphan rows from a crashed prior write that exist in BucketSymbols
// but not in BucketSymbolsByFile are caught by the daemon's startup
// reconcile pass — the existing safety net for that class of failure.
func (s *CodeStore) clearFileTx(tx *bolt.Tx, filePath string) ([]string, error) {
	prefix := fileKeyPrefix(filePath)
	byFile := tx.Bucket(BucketSymbolsByFile)
	c := byFile.Cursor()

	var matchingIDs []string
	var byFileKeys [][]byte
	for k, _ := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, _ = c.Next() {
		matchingIDs = append(matchingIDs, string(k[len(prefix):]))
		byFileKeys = append(byFileKeys, append([]byte(nil), k...))
	}

	symBucket := tx.Bucket(BucketSymbols)
	for i, id := range matchingIDs {
		if err := s.savePrevious(tx, id); err != nil {
			return nil, err
		}
		if err := deleteCounted(symBucket, []byte(id)); err != nil {
			return nil, err
		}
		if err := byFile.Delete(byFileKeys[i]); err != nil {
			return nil, err
		}
	}
	if err := deleteCounted(tx.Bucket(BucketFileIndex), []byte(filePath)); err != nil {
		return nil, err
	}
	return matchingIDs, nil
}

// ClearFile removes all symbols for a file (in bbolt and Bleve) and its
// FileInfo entry.
func (s *CodeStore) ClearFile(filePath string) error {
	if s.packed != nil {
		return s.packed.clearFile(filePath)
	}
	defer s.lockWrite()()
	if s.search == nil && s.ext == nil {
		return fmt.Errorf("code search index unavailable")
	}
	var clearedIDs []string
	err := s.db.Update(func(tx *bolt.Tx) error {
		if s.ext != nil {
			if err := tx.Bucket(BucketCodeMeta).Put([]byte("search_dirty"), []byte{1}); err != nil {
				return err
			}
		}

		ids, err := s.clearFileTx(tx, filePath)
		clearedIDs = ids
		return err
	})
	if err != nil {
		return err
	}
	if s.ext != nil {
		if err := s.indexExternal(clearedIDs, nil); err != nil {
			return err
		}
	}
	if s.search != nil && len(clearedIDs) > 0 {
		batch := s.search.NewBatch()
		for _, id := range clearedIDs {
			batch.Delete(id)
		}
		if err := s.search.Batch(batch); err != nil {
			return fmt.Errorf("failed to delete cleared symbols from search: %w", err)
		}
	}
	if s.onFileChange != nil {
		s.onFileChange(filePath)
	}
	return nil
}

// IndexFileBatch performs all the per-file write work — optional clear,
// symbol writes, reference writes, FileInfo update — inside a single bbolt
// transaction, and applies the corresponding Bleve search updates as a
// single batch after the bbolt commit.
//
// Why this exists: the per-record AddSymbol/AddReference/SetFileInfo path
// opens its own transaction (and pays bbolt's two fdatasyncs per commit) for
// every record. On the indexer hot path with hundreds of symbols and
// thousands of references per file, that fsync amplification dominated
// wall-clock time. IndexFileBatch collapses everything into one commit per
// file regardless of record count, and lets Bleve apply many doc updates
// in one batch (which Bleve documents as the bulk-load fast path).
//
// bbolt and Bleve are independent stores; the bbolt commit happens first,
// the Bleve batch second. If the Bleve apply fails after the bbolt commit
// a durable dirty marker forces search reconstruction from Bolt on reopen.
// Searches report an error after a failed update until the store is reopened.
func (s *CodeStore) IndexFileBatch(
	filePath string,
	symbols []*code.Symbol,
	refs []*code.Reference,
	mtime time.Time,
	sizeBytes int64,
) error {
	return s.IndexFiles([]code.FileBatch{{Path: filePath, Symbols: symbols, References: refs, ModTime: mtime, SizeBytes: sizeBytes}})
}

// Clear removes all symbols, references, and file tracking data.
func (s *CodeStore) Clear() error {
	s.indexMu.Lock()
	defer s.indexMu.Unlock()
	if s.packed != nil {
		return s.packed.clear()
	}
	defer s.lockWrite()()
	// Clear BBolt buckets
	err := s.db.Update(func(tx *bolt.Tx) error {
		for _, bucket := range [][]byte{BucketSymbols, BucketReferences, BucketFileIndex, BucketRefIndex, BucketSymbolsByFile, BucketReferencesByFile} {
			// Recreate each bucket atomically, resetting its sequence too.
			if err := tx.DeleteBucket(bucket); err != nil {
				return err
			}
			if _, err := tx.CreateBucket(bucket); err != nil {
				return err
			}
		}
		if s.ext != nil {
			return tx.Bucket(BucketCodeMeta).Put([]byte("search_dirty"), []byte{1})
		}
		return nil
	})
	if err != nil {
		return err
	}

	if s.ext != nil {
		s.searchDirty = true
		if err := s.ext.clear(); err != nil {
			return err
		}
		if err := s.ext.finishPublication(s); err != nil {
			return err
		}
		s.searchDirty = false
		s.externalModified = false
		if s.onFileChange != nil {
			s.onFileChange("")
		}
		return nil
	}

	// Recreate search index.
	// If recreation fails, attempt to reopen the existing index to avoid
	// leaving s.search in a closed/nil state that would panic on next use.
	searchPath := s.searchPath
	if s.search != nil {
		if err := s.search.Close(); err != nil {
			return fmt.Errorf("failed to close search index: %w", err)
		}
	}
	if err := os.RemoveAll(searchPath); err != nil {
		// Try to reopen old index before returning error.
		// If reopen also fails, set nil to avoid operating on a closed index.
		if idx, reopenErr := bleve.Open(searchPath); reopenErr == nil {
			s.search = idx
		} else {
			s.search = nil
		}
		return fmt.Errorf("failed to remove search index: %w", err)
	}

	indexMapping, err := buildCodeIndexMapping()
	if err != nil {
		s.search = nil
		return fmt.Errorf("failed to build code index mapping after clear: %w", err)
	}
	index, err := bleve.New(searchPath, indexMapping)
	if err != nil {
		s.search = nil
		return fmt.Errorf("failed to recreate code search index after clear: %w", err)
	}
	s.search = index
	if err := s.db.Update(func(tx *bolt.Tx) error { return tx.Bucket(BucketCodeMeta).Delete([]byte("search_dirty")) }); err != nil {
		return err
	}
	s.searchDirty = false
	if s.onFileChange != nil {
		s.onFileChange("")
	}
	return nil
}

// Stats returns indexing statistics.
func (s *CodeStore) Stats() (*code.IndexStats, error) {
	if s.packed != nil {
		s.viewMu.RLock()
		defer s.viewMu.RUnlock()
		return s.packed.stats()
	}
	stats := &code.IndexStats{}

	err := s.db.View(func(tx *bolt.Tx) error {
		// Count symbols
		b := tx.Bucket(BucketSymbols)
		stats.Symbols = int(b.Sequence())

		// Count references
		b = tx.Bucket(BucketReferences)
		stats.References = int(b.Sequence())

		// Count files
		b = tx.Bucket(BucketFileIndex)
		stats.Files = int(b.Sequence())

		return nil
	})
	if err != nil {
		return nil, err
	}

	return stats, nil
}

// GetFileSymbols returns all symbols for a given file.
func (s *CodeStore) GetFileSymbols(filePath string) ([]*code.Symbol, error) {
	if s.packed != nil {
		s.viewMu.RLock()
		defer s.viewMu.RUnlock()
		return s.packed.getFileSymbols(filePath)
	}
	var symbols []*code.Symbol
	err := s.db.View(func(tx *bolt.Tx) error {
		data := tx.Bucket(BucketFileIndex).Get([]byte(filePath))
		if data == nil {
			return ErrNotFound
		}
		var info code.FileInfo
		if err := json.Unmarshal(data, &info); err != nil {
			return err
		}
		for _, id := range info.SymbolIDs {
			data := tx.Bucket(BucketSymbols).Get([]byte(id))
			if data == nil {
				return ErrNotFound
			}
			var sym code.Symbol
			if err := json.Unmarshal(data, &sym); err != nil {
				return err
			}
			symbols = append(symbols, &sym)
		}
		return nil
	})
	return symbols, err
}

// GetContainingSymbol returns the narrowest symbol whose line range contains the given line.
// Returns ErrNotFound if no symbol spans the given line.
func (s *CodeStore) GetContainingSymbol(filePath string, line int) (*code.Symbol, error) {
	symbols, err := s.GetFileSymbols(filePath)
	if err != nil {
		return nil, err
	}

	var best *code.Symbol
	bestSpan := int(^uint(0) >> 1) // max int

	for _, sym := range symbols {
		if sym.StartLine <= line && line <= sym.EndLine {
			span := sym.EndLine - sym.StartLine
			if span < bestSpan {
				best = sym
				bestSpan = span
			}
		}
	}

	if best == nil {
		return nil, ErrNotFound
	}
	return best, nil
}

// TopReferencedSymbols returns symbols ranked by reference count (descending).
func (s *CodeStore) TopReferencedSymbols(limit int, kind string) ([]*code.SymbolRefCount, error) {
	if s.packed != nil {
		s.viewMu.RLock()
		defer s.viewMu.RUnlock()
		return s.packed.topReferencedSymbols(limit, kind)
	}
	if limit <= 0 {
		limit = 25
	}

	type entry struct {
		name  string
		count int
	}

	var entries []entry

	err := s.db.View(func(tx *bolt.Tx) error {
		// Composite keys are `<name>\x00<refID>`; bbolt iterates in key order
		// so all entries for a given name appear consecutively. Count by
		// walking the cursor and emitting an entry on each name boundary.
		refIdx := tx.Bucket(BucketRefIndex)
		c := refIdx.Cursor()
		var currentName string
		var currentCount int
		for k, _ := c.First(); k != nil; k, _ = c.Next() {
			sep := bytes.IndexByte(k, 0x00)
			if sep < 0 {
				continue
			}
			name := string(k[:sep])
			if name != currentName {
				if currentName != "" && currentCount > 0 {
					entries = append(entries, entry{name: currentName, count: currentCount})
				}
				currentName = name
				currentCount = 1
			} else {
				currentCount++
			}
		}
		if currentName != "" && currentCount > 0 {
			entries = append(entries, entry{name: currentName, count: currentCount})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	// Sort descending by count
	sort.Slice(entries, func(i, j int) bool {
		return entries[i].count > entries[j].count
	})

	// Build results, resolving symbol metadata where possible
	var results []*code.SymbolRefCount
	for _, e := range entries {
		// Try to resolve symbol metadata via Bleve search
		rc := &code.SymbolRefCount{
			Symbol: e.name,
			Count:  e.count,
		}

		hits, err := s.SearchSymbols(e.name, code.SearchOptions{Kind: kind, Limit: 1})
		if err == nil && len(hits) > 0 && hits[0].Symbol.Name == e.name {
			rc.Kind = hits[0].Symbol.Kind
			rc.File = hits[0].Symbol.FilePath
		}

		// Apply kind filter: skip if kind requested but not matched
		if kind != "" && rc.Kind != kind {
			continue
		}

		results = append(results, rc)
		if len(results) >= limit {
			break
		}
	}

	return results, nil
}

// ListAllSymbols returns all symbols. limit semantics follow the project
// max-depth convention: 0 → default (1000), positive → cap, negative → unlimited.
func (s *CodeStore) ListAllSymbols(limit int) ([]*code.Symbol, error) {
	if s.packed != nil {
		s.viewMu.RLock()
		defer s.viewMu.RUnlock()
		return s.packed.listAllSymbols(limit)
	}
	if limit == 0 {
		limit = 1000
	}
	unlimited := limit < 0

	var symbols []*code.Symbol
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketSymbols)
		c := b.Cursor()
		count := 0
		for k, v := c.First(); k != nil && (unlimited || count < limit); k, v = c.Next() {
			var sym code.Symbol
			if err := json.Unmarshal(v, &sym); err != nil {
				continue
			}
			symbols = append(symbols, &sym)
			count++
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	return symbols, nil
}

// ListAllReferences returns every reference in the index. Used by Reconcile
// to find orphan references whose file has been ignored or deleted but whose
// fileinfo entry was already cleared (so the fileinfo-driven pass misses
// them). Pass limit < 0 for unbounded iteration.
func (s *CodeStore) ListAllReferences(limit int) ([]*code.Reference, error) {
	if s.packed != nil {
		s.viewMu.RLock()
		defer s.viewMu.RUnlock()
		return s.packed.listAllReferences(limit)
	}
	if limit == 0 {
		limit = 1000
	}
	unlimited := limit < 0

	var refs []*code.Reference
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketReferences)
		if b == nil {
			return nil
		}
		c := b.Cursor()
		count := 0
		for k, v := c.First(); k != nil && (unlimited || count < limit); k, v = c.Next() {
			var ref code.Reference
			if err := decodeReference(string(k), v, &ref); err != nil {
				if s.compactRefs {
					return fmt.Errorf("read compact store reference %q: %w", k, err)
				}
				continue
			}
			refs = append(refs, &ref)
			count++
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	return refs, nil
}

// The three primary code buckets reserve their Bolt sequence for cardinality.
// Updates share the record transaction, including rollbacks and replacements.
func putCounted(b *bolt.Bucket, key, value []byte) error {
	fresh := b.Get(key) == nil
	if err := b.Put(key, value); err != nil {
		return err
	}
	if fresh {
		_, err := b.NextSequence()
		return err
	}
	return nil
}

func deleteCounted(b *bolt.Bucket, key []byte) error {
	if b.Get(key) == nil {
		return nil
	}
	if b.Sequence() == 0 {
		return fmt.Errorf("code bucket count underflow")
	}
	if err := b.Delete(key); err != nil {
		return err
	}
	return b.SetSequence(b.Sequence() - 1)
}
