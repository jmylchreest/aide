package store

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/mapping"
	"github.com/blevesearch/bleve/v2/search/query"
	"github.com/oklog/ulid/v2"
	bolt "go.etcd.io/bbolt"
)

// searchableStoreConfig configures a new searchableStore.
type searchableStoreConfig[T any] struct {
	// Dir is the directory for the store's database and search index files.
	Dir string
	// DBFilename is the name of the BoltDB file (e.g. "findings.db", "survey.db").
	DBFilename string
	// BucketName is the BoltDB bucket for storing entities.
	BucketName []byte
	// MetaBucketName is the BoltDB bucket for storing metadata (e.g. mapping hashes).
	MetaBucketName []byte
	// StoreName is used in log messages (e.g. "findings", "survey").
	StoreName string

	// BuildIndexMapping returns the Bleve index mapping for this store.
	BuildIndexMapping func() (mapping.IndexMapping, error)

	// ToSearchDoc converts a domain entity to a Bleve search document.
	ToSearchDoc func(*T) map[string]interface{}

	// GetID returns the entity's ID.
	GetID func(*T) string
	// SetID sets the entity's ID.
	SetID func(*T, string)
	// GetCreatedAt returns the entity's created timestamp.
	GetCreatedAt func(*T) time.Time
	// SetCreatedAt sets the entity's created timestamp.
	SetCreatedAt func(*T, time.Time)
	// GetAnalyzer returns the entity's analyzer field (for ClearAnalyzer).
	GetAnalyzer func(*T) string

	// Optional exact-key index, maintained in the same Bolt transaction as each row.
	SecondaryKey func(*T) []byte

	// RecoverSearchReplacements records pending search work in Bolt during replacement.
	RecoverSearchReplacements bool

	// RunMigrations runs domain-specific migrations on the BoltDB.
	RunMigrations func(*bolt.DB) error

	// LegacySearchPaths are alternative search index paths to check before the default.
	// The first path that exists on disk will be used as the search index location.
	LegacySearchPaths []string
}

// searchableStore is a generic BoltDB+Bleve store for domain entities.
// It encapsulates the common CRUD, search, list, replace, clear, and close patterns
// shared by findings and survey stores.
type searchableStore[T any] struct {
	searchDirty bool
	writeMu     sync.RWMutex
	db          *bolt.DB
	idx         bleve.Index
	dbPath      string
	searchPath  string
	cfg         searchableStoreConfig[T]
}

// newSearchableStore opens or creates a searchable store at the given directory.
func newSearchableStore[T any](cfg searchableStoreConfig[T]) (*searchableStore[T], error) {
	if err := os.MkdirAll(cfg.Dir, 0o755); err != nil {
		return nil, fmt.Errorf("failed to create %s directory: %w", cfg.StoreName, err)
	}

	dbPath := filepath.Join(cfg.Dir, cfg.DBFilename)

	// Determine search path: check legacy paths first, fall back to search.bleve.
	searchPath := filepath.Join(cfg.Dir, "search.bleve")
	for _, legacy := range cfg.LegacySearchPaths {
		p := filepath.Join(cfg.Dir, legacy)
		if _, statErr := os.Stat(p); statErr == nil {
			searchPath = p
			break
		}
	}

	db, err := bolt.Open(dbPath, 0o600, indexerBoltOptions(1*time.Second))
	if err != nil {
		return nil, fmt.Errorf("failed to open %s db: %w", cfg.StoreName, err)
	}

	// Initialize buckets.
	err = db.Update(func(tx *bolt.Tx) error {
		buckets := [][]byte{cfg.BucketName, cfg.MetaBucketName}
		for _, bucket := range buckets {
			if _, err := tx.CreateBucketIfNotExists(bucket); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to initialize %s buckets: %w", cfg.StoreName, err)
	}

	if cfg.RunMigrations != nil {
		if err := cfg.RunMigrations(db); err != nil {
			db.Close()
			return nil, fmt.Errorf("%s schema migration failed: %w", cfg.StoreName, err)
		}
	}

	// Open or create Bleve search index.
	index, err := openOrCreateBleveIndex(searchPath, cfg.BuildIndexMapping, cfg.StoreName)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to create/open %s search index: %w", cfg.StoreName, err)
	}

	ss := &searchableStore[T]{
		db:         db,
		idx:        index,
		dbPath:     dbPath,
		searchPath: searchPath,
		cfg:        cfg,
	}

	if err := ss.ensureSearchMapping(searchPath); err != nil {
		ss.Close()
		return nil, fmt.Errorf("%s search mapping check failed: %w", cfg.StoreName, err)
	}

	return ss, nil
}

// openOrCreateBleveIndex opens an existing Bleve index or creates a new one.
func openOrCreateBleveIndex(path string, buildMapping func() (mapping.IndexMapping, error), storeName string) (bleve.Index, error) {
	if _, statErr := os.Stat(path); os.IsNotExist(statErr) {
		return createBleveIndex(path, buildMapping)
	}

	index, err := bleve.Open(path)
	if err == nil {
		return index, nil
	}

	log.Printf("%s search index corrupted at %s (%v), rebuilding", storeName, path, err)
	if removeErr := os.RemoveAll(path); removeErr != nil {
		return nil, fmt.Errorf("failed to remove corrupted %s search index: %w (original error: %v)", storeName, removeErr, err)
	}
	return createBleveIndex(path, buildMapping)
}

// createBleveIndex creates a new Bleve search index.
func createBleveIndex(path string, buildMapping func() (mapping.IndexMapping, error)) (bleve.Index, error) {
	indexMapping, err := buildMapping()
	if err != nil {
		return nil, err
	}
	return bleve.New(path, indexMapping)
}

var searchableIndexDirtyKey = []byte("search_rebuild_pending")

// CheckSearchIndex verifies the derived documents while replacements are excluded.
func (s *searchableStore[T]) CheckSearchIndex() error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.ensureSearchMapping(s.searchPath)
}

// ensureSearchMapping rebuilds from Bolt if the mapping changed or a replacement
// could not finish updating Bleve. The caller owns the write lock after startup.
func (s *searchableStore[T]) ensureSearchMapping(searchPath string) error {
	m, err := s.cfg.BuildIndexMapping()
	if err != nil {
		return err
	}
	hash := MappingHash(m)

	var stored string
	var records int
	if err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(s.cfg.MetaBucketName)
		if b == nil {
			return nil
		}
		records = tx.Bucket(s.cfg.BucketName).Stats().KeyN
		s.searchDirty = s.searchDirty || b.Get(searchableIndexDirtyKey) != nil
		data := b.Get([]byte("search_mapping_hash"))
		if data != nil {
			stored = string(data)
		}
		return nil
	}); err != nil {
		return err
	}

	if hash == stored && !s.searchDirty && s.idx != nil {
		docs, err := s.idx.DocCount()
		if err != nil {
			return fmt.Errorf("count %s search documents: %w", s.cfg.StoreName, err)
		}
		if docs == uint64(records) {
			return nil
		}
		log.Printf("store: %s index drift (%d records, %d documents)", s.cfg.StoreName, records, docs)
	}
	s.searchDirty = true

	if stored != "" {
		log.Printf("store: rebuilding %s search index from Bolt", s.cfg.StoreName)
	}

	// Close current index, remove, recreate.
	if s.idx != nil {
		if err := s.idx.Close(); err != nil {
			return fmt.Errorf("failed to close %s search for rebuild: %w", s.cfg.StoreName, err)
		}
		s.idx = nil
	}
	if err := os.RemoveAll(searchPath); err != nil {
		return fmt.Errorf("failed to remove %s search for rebuild: %w", s.cfg.StoreName, err)
	}

	indexMapping, err := s.cfg.BuildIndexMapping()
	if err != nil {
		return err
	}
	index, err := bleve.New(searchPath, indexMapping)
	if err != nil {
		return err
	}
	s.idx = index

	// Re-index all items from BBolt.
	err = s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(s.cfg.BucketName)
		c := b.Cursor()
		batch := s.idx.NewBatch()
		for k, v := c.First(); k != nil; k, v = c.Next() {
			var item T
			if err := json.Unmarshal(v, &item); err != nil {
				continue
			}
			doc := s.cfg.ToSearchDoc(&item)
			id := s.cfg.GetID(&item)
			if err := batch.Index(id, doc); err != nil {
				return err
			}
			if batch.Size() >= 128 {
				if err := s.idx.Batch(batch); err != nil {
					return err
				}
				batch = s.idx.NewBatch()
			}
		}
		if batch.Size() > 0 {
			return s.idx.Batch(batch)
		}
		return nil
	})
	if err != nil {
		return err
	}

	if err := s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(s.cfg.MetaBucketName)
		if err := b.Put([]byte("search_mapping_hash"), []byte(hash)); err != nil {
			return err
		}
		return b.Delete(searchableIndexDirtyKey)
	}); err != nil {
		return err
	}
	s.searchDirty = false
	return nil
}

// errSearchIndexClosed returns a formatted error for when the search index is closed.
func (s *searchableStore[T]) errSearchIndexClosed() error {
	return fmt.Errorf("%s search index is closed", s.cfg.StoreName)
}

// Close closes both the Bleve search index and the BoltDB database.
func (s *searchableStore[T]) Close() error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	var errs []error
	if s.idx != nil {
		if err := s.idx.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close %s search: %w", s.cfg.StoreName, err))
		}
	}
	if s.db != nil {
		if err := s.db.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close %s db: %w", s.cfg.StoreName, err))
		}
	}
	if len(errs) == 1 {
		return errs[0]
	}
	if len(errs) > 1 {
		return fmt.Errorf("%v; %v", errs[0], errs[1])
	}
	return nil
}

var secondaryBucket = []byte("entries_by_key")

func (s *searchableStore[T]) writeRow(tx *bolt.Tx, id, data []byte, item *T) error {
	rows := tx.Bucket(s.cfg.BucketName)
	if key := s.cfg.SecondaryKey; key != nil {
		idx := tx.Bucket(secondaryBucket)
		if prior := rows.Get(id); prior != nil {
			var old T
			if err := json.Unmarshal(prior, &old); err != nil {
				return err
			}
			if err := idx.Delete(append(key(&old), id...)); err != nil {
				return err
			}
		}
		if item != nil {
			if err := idx.Put(append(key(item), id...), nil); err != nil {
				return err
			}
		}
	}
	if item == nil {
		return rows.Delete(id)
	}
	return rows.Put(id, data)
}

// Add stores an entity and indexes it for search.
func (s *searchableStore[T]) Add(item *T) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.idx == nil {
		return s.errSearchIndexClosed()
	}
	if s.cfg.GetID(item) == "" {
		s.cfg.SetID(item, ulid.Make().String())
	}
	if s.cfg.GetCreatedAt(item).IsZero() {
		s.cfg.SetCreatedAt(item, time.Now())
	}

	data, err := json.Marshal(item)
	if err != nil {
		return fmt.Errorf("failed to marshal %s: %w", s.cfg.StoreName, err)
	}

	id := s.cfg.GetID(item)
	err = s.db.Update(func(tx *bolt.Tx) error {
		return s.writeRow(tx, []byte(id), data, item)
	})
	if err != nil {
		return err
	}

	return s.idx.Index(id, s.cfg.ToSearchDoc(item))
}

// Get retrieves an entity by ID.
func (s *searchableStore[T]) Get(id string) (*T, error) {
	var item T
	err := s.db.View(func(tx *bolt.Tx) error {
		data := tx.Bucket(s.cfg.BucketName).Get([]byte(id))
		if data == nil {
			return ErrNotFound
		}
		return json.Unmarshal(data, &item)
	})
	if err != nil {
		return nil, err
	}
	return &item, nil
}

// updateItem re-stores an entity and re-indexes it. Used for in-place mutations
// (e.g. marking a finding as accepted) where the caller already has the modified entity.
func (s *searchableStore[T]) updateItem(item *T) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.idx == nil {
		return s.errSearchIndexClosed()
	}
	id := s.cfg.GetID(item)
	data, err := json.Marshal(item)
	if err != nil {
		return fmt.Errorf("marshal %s: %w", s.cfg.StoreName, err)
	}
	if err := s.db.Update(func(tx *bolt.Tx) error {
		return s.writeRow(tx, []byte(id), data, item)
	}); err != nil {
		return err
	}
	return s.idx.Index(id, s.cfg.ToSearchDoc(item))
}

// Delete removes an entity by ID from both BoltDB and the search index.
func (s *searchableStore[T]) Delete(id string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.idx == nil {
		return s.errSearchIndexClosed()
	}
	err := s.db.Update(func(tx *bolt.Tx) error {
		return s.writeRow(tx, []byte(id), nil, nil)
	})
	if err != nil {
		return err
	}
	return s.idx.Delete(id)
}

// ClearAnalyzer removes all entities for a specific analyzer.
func (s *searchableStore[T]) ClearAnalyzer(analyzer string) (int, error) {
	return s.replaceCount(func(item *T) bool { return s.cfg.GetAnalyzer(item) == analyzer }, nil)
}

// bleveSearchHit holds the ID and score from a Bleve search hit.
type bleveSearchHit struct {
	ID    string
	Score float64
}

// search executes a Bleve search query and returns raw hits.
// The caller builds domain-specific filter queries; this method handles
// the common query construction and execution.
func (s *searchableStore[T]) searchBleve(queryStr string, filters []query.Query, limit, defaultLimit int) ([]bleveSearchHit, error) {
	s.writeMu.RLock()
	if s.searchDirty {
		s.writeMu.RUnlock()
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
		if err := s.repairSearchLocked(); err != nil {
			return nil, err
		}
	} else {
		defer s.writeMu.RUnlock()
	}
	if s.idx == nil {
		return nil, s.errSearchIndexClosed()
	}
	if limit == 0 {
		limit = defaultLimit
	} else if limit < 0 {
		limit = 100_000 // Effectively unlimited for bleve.
	}

	// Build compound query.
	var queries []query.Query
	if queryStr != "" {
		queries = append(queries, bleve.NewQueryStringQuery(queryStr))
	}
	queries = append(queries, filters...)

	var searchQuery query.Query
	switch len(queries) {
	case 0:
		searchQuery = bleve.NewMatchAllQuery()
	case 1:
		searchQuery = queries[0]
	default:
		searchQuery = bleve.NewConjunctionQuery(queries...)
	}

	req := bleve.NewSearchRequestOptions(searchQuery, limit, 0, false)
	result, err := s.idx.Search(req)
	if err != nil {
		return nil, fmt.Errorf("%s search failed: %w", s.cfg.StoreName, err)
	}

	hits := make([]bleveSearchHit, 0, len(result.Hits))
	for _, hit := range result.Hits {
		hits = append(hits, bleveSearchHit{ID: hit.ID, Score: hit.Score})
	}
	return hits, nil
}

// list iterates over all entities in BoltDB and returns those matching the predicate.
func (s *searchableStore[T]) list(matchFn func(*T) bool, limit, defaultLimit int) ([]*T, error) {
	if limit == 0 {
		limit = defaultLimit
	} else if limit < 0 {
		limit = 0 // Negative means no limit; the >0 check below will never break.
	}

	var result []*T
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(s.cfg.BucketName)
		c := b.Cursor()
		for k, v := c.First(); k != nil; k, v = c.Next() {
			var item T
			if err := json.Unmarshal(v, &item); err != nil {
				continue
			}
			if matchFn != nil && !matchFn(&item) {
				continue
			}
			result = append(result, &item)
			if limit > 0 && len(result) >= limit {
				break
			}
		}
		return nil
	})
	return result, err
}

// visitMatching streams matching records to a callback. The callback must not
// retain the record; aggregate queries need not keep every decoded row alive.
func (s *searchableStore[T]) visitMatching(matchFn func(*T) bool, visit func(*T)) error {
	return s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(s.cfg.BucketName)
		c := b.Cursor()
		var item, zero T
		for k, v := c.First(); k != nil; k, v = c.Next() {
			// Reset omitted JSON fields as well as reusing the record allocation.
			item = zero
			if err := json.Unmarshal(v, &item); err != nil {
				continue
			}
			if matchFn == nil || matchFn(&item) {
				visit(&item)
			}
		}
		return nil
	})
}

// replace atomically replaces entities matching shouldDelete with newItems.
// It collects keys to delete and new data inside the BBolt tx, then applies
// Bleve mutations outside so a tx rollback doesn't leave Bleve inconsistent.
func (s *searchableStore[T]) replace(shouldDelete func(*T) bool, newItems []*T) error {
	_, err := s.replaceCount(shouldDelete, newItems)
	return err
}

func (s *searchableStore[T]) replaceCount(shouldDelete func(*T) bool, newItems []*T) (int, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.replaceLocked(shouldDelete, nil, newItems)
}

func (s *searchableStore[T]) repairSearchLocked() error {
	if s.searchDirty {
		return s.ensureSearchMapping(s.searchPath)
	}
	return nil
}

type pendingSearchPut struct {
	id  string
	doc map[string]interface{}
}

// replaceLocked runs under writeMu. Prefixes select exact groups from the
// secondary index, while predicate replacements visit the primary bucket.
func (s *searchableStore[T]) replaceLocked(shouldDelete func(*T) bool, prefixes [][]byte, newItems []*T) (int, error) {
	if err := s.repairSearchLocked(); err != nil {
		return 0, err
	}
	if s.idx == nil {
		return 0, s.errSearchIndexClosed()
	}
	var deleteIDs []string
	var puts []pendingSearchPut
	var searchPending bool

	err := s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(s.cfg.BucketName)
		for _, prefix := range prefixes {
			c := tx.Bucket(secondaryBucket).Cursor()
			for k, _ := c.Seek(prefix); bytes.HasPrefix(k, prefix); k, _ = c.Next() {
				deleteIDs = append(deleteIDs, string(k[len(prefix):]))
			}
		}
		if shouldDelete != nil {
			c := b.Cursor()

			for k, v := c.First(); k != nil; k, v = c.Next() {
				var item T
				if err := json.Unmarshal(v, &item); err != nil {
					continue
				}
				if shouldDelete(&item) {
					// Copy key — cursor keys are only valid for the current position.
					deleteIDs = append(deleteIDs, string(append([]byte(nil), k...)))
				}
			}
		}
		for _, id := range deleteIDs {
			if err := s.writeRow(tx, []byte(id), nil, nil); err != nil {
				return err
			}
		}

		for _, item := range newItems {
			if s.cfg.GetID(item) == "" {
				s.cfg.SetID(item, ulid.Make().String())
			}
			if s.cfg.GetCreatedAt(item).IsZero() {
				s.cfg.SetCreatedAt(item, time.Now())
			}

			data, err := json.Marshal(item)
			if err != nil {
				return fmt.Errorf("marshal %s: %w", s.cfg.StoreName, err)
			}
			id := s.cfg.GetID(item)
			if err := s.writeRow(tx, []byte(id), data, item); err != nil {
				return err
			}
			puts = append(puts, pendingSearchPut{id: id, doc: s.cfg.ToSearchDoc(item)})
		}

		// Bolt is authoritative. Record the need for a rebuild in the same
		// transaction, before the old IDs needed by Bleve are lost.
		searchPending = s.cfg.RecoverSearchReplacements && (len(deleteIDs) > 0 || len(puts) > 0)
		if searchPending {
			return tx.Bucket(s.cfg.MetaBucketName).Put(searchableIndexDirtyKey, []byte{1})
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	s.searchDirty = searchPending

	if err := s.applySearchReplacement(deleteIDs, puts); err != nil {
		return 0, err
	}

	if s.searchDirty {
		if err := s.db.Update(func(tx *bolt.Tx) error {
			return tx.Bucket(s.cfg.MetaBucketName).Delete(searchableIndexDirtyKey)
		}); err != nil {
			return 0, err
		}
		s.searchDirty = false
	}
	return len(deleteIDs), nil
}

func (s *searchableStore[T]) applySearchReplacement(deleteIDs []string, puts []pendingSearchPut) error {
	// Commit search mutations in bounded batches. Indexing every record alone
	// repeatedly builds FST segments and merge buffers for a single replacement.
	const batchSize = 128
	batch := s.idx.NewBatch()
	flush := func() error {
		if batch.Size() == 0 {
			return nil
		}
		if err := s.idx.Batch(batch); err != nil {
			return err
		}
		batch = s.idx.NewBatch()
		return nil
	}
	for _, id := range deleteIDs {
		batch.Delete(id)
		if batch.Size() >= batchSize {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	for _, p := range puts {
		if err := batch.Index(p.id, p.doc); err != nil {
			return err
		}
		if batch.Size() >= batchSize {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	return flush()
}

// Clear removes all entities by deleting and recreating the BoltDB bucket
// and the Bleve search index.
func (s *searchableStore[T]) Clear() error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	err := s.db.Update(func(tx *bolt.Tx) error {
		if s.cfg.SecondaryKey != nil {
			if err := tx.DeleteBucket(secondaryBucket); err != nil {
				return err
			}
			if _, err := tx.CreateBucket(secondaryBucket); err != nil {
				return err
			}
		}
		if err := tx.DeleteBucket(s.cfg.BucketName); err != nil {
			return err
		}
		_, err := tx.CreateBucket(s.cfg.BucketName)
		return err
	})
	if err != nil {
		return err
	}

	searchPath := s.searchPath
	if s.idx != nil {
		if err := s.idx.Close(); err != nil {
			return fmt.Errorf("failed to close %s search index: %w", s.cfg.StoreName, err)
		}
	}
	if err := os.RemoveAll(searchPath); err != nil {
		// Reopen the old index so the store remains usable.
		if idx, reopenErr := bleve.Open(searchPath); reopenErr == nil {
			s.idx = idx
		} else {
			s.idx = nil
		}
		return fmt.Errorf("failed to remove %s search index: %w", s.cfg.StoreName, err)
	}

	indexMapping, err := s.cfg.BuildIndexMapping()
	if err != nil {
		s.idx = nil
		return fmt.Errorf("failed to build %s index mapping after clear: %w", s.cfg.StoreName, err)
	}
	index, err := bleve.New(searchPath, indexMapping)
	if err != nil {
		s.idx = nil
		return fmt.Errorf("failed to recreate %s search index after clear: %w", s.cfg.StoreName, err)
	}
	s.idx = index

	return nil
}
