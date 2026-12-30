package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/mapping"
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

	// RunMigrations runs domain-specific migrations on the BoltDB.
	RunMigrations func(*bolt.DB) error
}

// The owner serializes source writes with publication of search results.
type searchableStore[T any] struct {
	*domainSearch
	writeMu sync.RWMutex
	release func() error
	dbPath  string
	cfg     searchableStoreConfig[T]
}

// newSearchableStore opens or creates a searchable store at the given directory.
func newSearchableStore[T any](cfg searchableStoreConfig[T]) (*searchableStore[T], error) {
	if err := os.MkdirAll(cfg.Dir, 0o755); err != nil {
		return nil, fmt.Errorf("failed to create %s directory: %w", cfg.StoreName, err)
	}

	dbPath := filepath.Join(cfg.Dir, cfg.DBFilename)

	protect, err := protectSource(dbPath, cfg.StoreName)
	if err != nil {
		return nil, err
	}
	db, err := bolt.Open(dbPath, 0o600, indexerBoltOptions(1*time.Second))
	if err != nil {
		return nil, fmt.Errorf("failed to open %s db: %w", cfg.StoreName, err)
	}

	// Initialize buckets.
	err = db.Update(func(tx *bolt.Tx) error {
		if protect && tx.Bucket(cfg.BucketName) == nil {
			return fmt.Errorf("missing %s source records with existing search data", cfg.StoreName)
		}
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

	search, err := openDomainSearch(db, cfg.StoreName)
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("open %s search: %w", cfg.StoreName, err)
	}
	return &searchableStore[T]{domainSearch: search, dbPath: dbPath, cfg: cfg}, nil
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

func (s *searchableStore[T]) CheckSearchIndex() error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.nativeRows() {
		return visitPrimary(context.Background(), s.domain, s.idx.(primaryIndex), nil)
	}
	return s.check(context.Background())
}

func (s *searchableStore[T]) errSearchIndexClosed() error {
	return fmt.Errorf("%s search index is closed", s.cfg.StoreName)
}

// Close releases the active stores before giving up the checkout lease.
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
	if s.release != nil {
		if err := s.release(); err != nil {
			errs = append(errs, err)
		}
		s.release = nil
	}
	return errors.Join(errs...)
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
	return s.addLocked(item)
}

func (s *searchableStore[T]) addLocked(item *T) error {
	if err := s.repairSearchLocked(); err != nil {
		return err
	}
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

	return s.writeLocked(item, data)
}

func (s *searchableStore[T]) writeLocked(item *T, data []byte) error {
	id := s.cfg.GetID(item)
	if s.nativeRows() {
		doc, err := projectedDocument(s.domain, id, data, true)
		if err != nil {
			return err
		}
		return s.idx.(primaryIndex).CommitRows([]domainDocument{doc}, nil)
	}
	err := s.db.Update(func(tx *bolt.Tx) error {
		if err := markSearchPending(tx, s.meta); err != nil {
			return err
		}
		return s.writeRow(tx, []byte(id), data, item)
	})
	if err != nil {
		return err
	}

	d, err := projectedDocument(s.domain, id, data, false)
	if err != nil {
		s.searchDirty = true
		return err
	}
	return s.apply([]domainDocument{d}, nil)
}

// Get retrieves an entity by ID.
func (s *searchableStore[T]) Get(id string) (*T, error) {
	s.writeMu.RLock()
	defer s.writeMu.RUnlock()
	return s.getLocked(id)
}

func (s *searchableStore[T]) getLocked(id string) (*T, error) {
	if s.nativeRows() {
		data, err := s.idx.Lookup([]string{id})
		if err != nil {
			return nil, err
		}
		if len(data) != 1 {
			return nil, errProjectionDrift
		}
		if data[0] == nil {
			return nil, ErrNotFound
		}
		var f T
		if err = json.Unmarshal(data[0], &f); err != nil {
			return nil, err
		}
		if s.cfg.GetID(&f) != id {
			return nil, errProjectionDrift
		}
		return &f, nil
	}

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

// Delete removes the entity and its search document.
func (s *searchableStore[T]) Delete(id string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := s.repairSearchLocked(); err != nil {
		return err
	}
	if s.idx == nil {
		return s.errSearchIndexClosed()
	}
	if s.nativeRows() {
		return s.idx.(primaryIndex).CommitRows(nil, []string{id})
	}
	err := s.db.Update(func(tx *bolt.Tx) error {
		if err := markSearchPending(tx, s.meta); err != nil {
			return err
		}
		return s.writeRow(tx, []byte(id), nil, nil)
	})
	if err != nil {
		return err
	}
	return s.apply(nil, []string{id})
}

// ClearAnalyzer removes all entities for a specific analyzer.
func (s *searchableStore[T]) ClearAnalyzer(analyzer string) (int, error) {
	return s.replaceCount(func(item *T) bool { return s.cfg.GetAnalyzer(item) == analyzer }, nil)
}

// SearchOptions.FilePath is a literal substring. Keep "file" exact for
// incremental replacement, lookup and explicit file: queries.
const fileContains = "file:contains"

// Retain the same published view from ranking through payload lookup.
// A concurrent replace or clear must not detach a returned hit.
func (s *searchableStore[T]) search(text string, filters map[string]string, limit, defaultLimit int, emit func(*T, float64) bool) error {
	s.writeMu.RLock()
	if s.searchDirty {
		s.writeMu.RUnlock()
		s.writeMu.Lock()
		defer s.writeMu.Unlock()
		if err := s.repairSearchLocked(); err != nil {
			return err
		}
	} else {
		defer s.writeMu.RUnlock()
	}
	if s.idx == nil {
		return s.errSearchIndexClosed()
	}
	if limit == 0 {
		limit = defaultLimit
	}
	req := domainQuery{Text: text, Filters: filters, Limit: projectionBatch}
	if limit > 0 {
		req.Limit = min(limit, projectionBatch)
	}
	selected := 0
	for {
		hits, err := s.idx.Search(req)
		if err != nil {
			return err
		}
		ids := make([]string, len(hits))
		for i, hit := range hits {
			ids[i] = hit.ID
		}
		page, err := s.readPage(ids)
		if err != nil {
			return err
		}
		for i, item := range page {
			if emit(item, hits[i].Score) {
				selected++
				if limit > 0 && selected >= limit {
					return nil
				}
			}
		}
		if len(hits) < req.Limit {
			return nil
		}
		req.Offset += len(hits)
	}
}

func (s *searchableStore[T]) nativeRows() bool {
	return s.backend == "indicis" && s.db == nil
}

func (s *searchableStore[T]) readPage(ids []string) ([]*T, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if s.nativeRows() {
		return decodeRows(s.idx, ids, s.cfg.GetID)
	}
	out := make([]*T, len(ids))
	err := s.db.View(func(tx *bolt.Tx) error {
		rows := tx.Bucket(s.rows)
		for i, id := range ids {
			raw := rows.Get([]byte(id))
			if raw == nil {
				return errProjectionDrift
			}
			var item T
			if err := json.Unmarshal(raw, &item); err != nil {
				return err
			}
			out[i] = &item
		}
		return nil
	})
	return out, err
}

func decodeRows[T any](idx domainIndex, ids []string, getID func(*T) string) ([]*T, error) {
	out := make([]*T, len(ids))
	values, err := idx.Lookup(ids)
	if err != nil {
		return nil, err
	}
	if len(values) != len(ids) {
		return nil, errProjectionDrift
	}
	for i, raw := range values {
		var item T
		if raw == nil {
			return nil, errProjectionDrift
		}
		if err = json.Unmarshal(raw, &item); err != nil {
			return nil, err
		}
		if getID(&item) != ids[i] {
			return nil, errProjectionDrift
		}
		out[i] = &item
	}
	return out, nil
}

func (s *searchableStore[T]) list(filters map[string]string, matchFn func(*T) bool, limit, defaultLimit int) ([]*T, error) {
	s.writeMu.RLock()
	defer s.writeMu.RUnlock()
	return s.listLocked(filters, matchFn, limit, defaultLimit)
}
func (s *searchableStore[T]) listLocked(filters map[string]string, matchFn func(*T) bool, limit, defaultLimit int) ([]*T, error) {
	if limit == 0 {
		limit = defaultLimit
	}
	var result []*T
	err := s.visitLocked(filters, limit, func(item *T) bool {
		if matchFn == nil || matchFn(item) {
			result = append(result, item)
		}
		return limit <= 0 || len(result) < limit
	})
	return result, err
}

func (s *searchableStore[T]) visitMatching(filters map[string]string, matchFn func(*T) bool, visit func(*T)) error {
	s.writeMu.RLock()
	defer s.writeMu.RUnlock()
	return s.visitLocked(filters, 0, func(item *T) bool {
		if matchFn == nil || matchFn(item) {
			visit(item)
		}
		return true
	})
}

// Filter native IDs before decoding payloads. Keep the row predicate for
// Bolt and residual checks, and apply limits only after those checks pass.
func (s *searchableStore[T]) visitLocked(filters map[string]string, limit int, visit func(*T) bool) error {
	if s.nativeRows() {
		ids, err := s.idx.(primaryIndex).FilteredIDs(context.Background(), filters)
		if err != nil {
			return err
		}
		batchSize := projectionBatch
		if filters != nil && limit > 0 {
			batchSize = min(batchSize, limit)
		}
		for batch := range slices.Chunk(ids, batchSize) {
			items, err := s.readPage(batch)
			if err != nil {
				return err
			}
			for _, item := range items {
				if !visit(item) {
					return nil
				}
			}
		}
		return nil
	}
	return s.db.View(func(tx *bolt.Tx) error {
		c := tx.Bucket(s.rows).Cursor()
		for k, v := c.First(); k != nil; k, v = c.Next() {
			var item T
			if err := json.Unmarshal(v, &item); err != nil {
				continue
			}
			if !visit(&item) {
				break
			}
		}
		return nil
	})
}

// replace atomically replaces entities matching shouldDelete with newItems.
// Each backend commits all rows together. Only a Bolt store needs to
// publish its separate search index after committing the transaction.
func (s *searchableStore[T]) replace(shouldDelete func(*T) bool, newItems []*T) error {
	_, err := s.replaceCount(shouldDelete, newItems)
	return err
}

func (s *searchableStore[T]) replaceCount(shouldDelete func(*T) bool, newItems []*T) (int, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.replaceLocked(shouldDelete, nil, newItems)
}

func (s *searchableStore[T]) prepareRows(newItems []*T) ([]domainDocument, [][]byte, error) {
	var puts []domainDocument
	var encoded [][]byte
	for _, item := range newItems {
		if s.cfg.GetID(item) == "" {
			s.cfg.SetID(item, ulid.Make().String())
		}
		if s.cfg.GetCreatedAt(item).IsZero() {
			s.cfg.SetCreatedAt(item, time.Now())
		}
		data, err := json.Marshal(item)
		if err != nil {
			return nil, nil, fmt.Errorf("marshal %s: %w", s.cfg.StoreName, err)
		}
		doc, err := projectedDocument(s.domain, s.cfg.GetID(item), data, s.nativeRows())
		if err != nil {
			return nil, nil, err
		}
		puts = append(puts, doc)
		if !s.nativeRows() {
			encoded = append(encoded, data)
		}
	}

	return puts, encoded, nil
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
	puts, encoded, err := s.prepareRows(newItems)
	if err != nil {
		return 0, err
	}
	if s.nativeRows() {
		if len(prefixes) != 0 {
			return 0, errors.New("Bolt prefixes require a Bolt owner")
		}
		if shouldDelete != nil {
			if err := s.visitLocked(nil, 0, func(item *T) bool {
				if shouldDelete(item) {
					deleteIDs = append(deleteIDs, s.cfg.GetID(item))
				}
				return true
			}); err != nil {
				return 0, err
			}
		}
		if err := s.idx.(primaryIndex).CommitRows(puts, deleteIDs); err != nil {
			return 0, err
		}
		return len(deleteIDs), nil
	}
	err = s.db.Update(func(tx *bolt.Tx) error {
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

		for i, item := range newItems {
			data := encoded[i]
			if err := s.writeRow(tx, []byte(s.cfg.GetID(item)), data, item); err != nil {
				return err
			}
		}
		if len(deleteIDs)+len(puts) > 0 {
			return markSearchPending(tx, s.meta)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	if len(deleteIDs)+len(puts) == 0 {
		return 0, nil
	}
	if err = s.apply(puts, deleteIDs); err != nil {
		return 0, err
	}
	return len(deleteIDs), nil
}

// Clear uses the same publication and recovery path as analyzer replacements.
func (s *searchableStore[T]) Clear() error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.nativeRows() {
		p := s.idx.(primaryIndex)
		ids, err := p.SortedIDs(context.Background())
		if err != nil {
			return err
		}
		return p.CommitRows(nil, ids)
	}
	err := s.db.Update(func(tx *bolt.Tx) error {
		if err := markSearchPending(tx, s.meta); err != nil {
			return err
		}
		buckets := [][]byte{s.rows}
		if s.cfg.SecondaryKey != nil {
			buckets = append(buckets, secondaryBucket)
		}
		for _, key := range buckets {
			if err := tx.DeleteBucket(key); err != nil {
				return err
			}
			if _, err := tx.CreateBucket(key); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.searchDirty = true
	return s.rebuild(context.Background(), false)
}
