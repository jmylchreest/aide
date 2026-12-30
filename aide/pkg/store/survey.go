package store

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	bolt "go.etcd.io/bbolt"

	"github.com/blevesearch/bleve/v2"
	"github.com/blevesearch/bleve/v2/analysis/analyzer/custom"
	"github.com/blevesearch/bleve/v2/analysis/analyzer/keyword"
	"github.com/blevesearch/bleve/v2/analysis/token/lowercase"
	"github.com/blevesearch/bleve/v2/analysis/tokenizer/unicode"
	"github.com/blevesearch/bleve/v2/mapping"
	"github.com/jmylchreest/aide/aide/pkg/survey"
)

var (
	BucketSurvey     = []byte("survey_entries")
	BucketSurveyMeta = []byte("survey_meta")
)

// SurveyStoreImpl owns the entries and search for one checkout.
type SurveyStoreImpl struct {
	*searchableStore[survey.Entry]
	entrypointRun sync.Mutex
}

// LockEntrypointRun serializes collection through publication for this checkout.
// Code-index writers and survey readers use independent locks.
func (s *SurveyStoreImpl) LockEntrypointRun() func() {
	s.entrypointRun.Lock()
	return s.entrypointRun.Unlock
}

// NewSurveyStore opens or creates a survey store at the given directory.
func NewSurveyStore(dir string) (*SurveyStoreImpl, error) {
	ss, err := openRecordStore(surveyRecords, searchableStoreConfig[survey.Entry]{
		Dir:            dir,
		DBFilename:     "survey.db",
		BucketName:     BucketSurvey,
		MetaBucketName: BucketSurveyMeta,
		StoreName:      "survey",

		GetID:        func(e *survey.Entry) string { return e.ID },
		SetID:        func(e *survey.Entry, id string) { e.ID = id },
		GetCreatedAt: func(e *survey.Entry) time.Time { return e.CreatedAt },
		SetCreatedAt: func(e *survey.Entry, t time.Time) { e.CreatedAt = t },
		GetAnalyzer:  func(e *survey.Entry) string { return e.Analyzer },

		RunMigrations: RunSurveyMigrations,
		SecondaryKey:  func(e *survey.Entry) []byte { return surveyFileKey(e.Analyzer, e.FilePath) },
	})
	if err != nil {
		return nil, err
	}
	return &SurveyStoreImpl{searchableStore: ss}, nil
}

func buildSurveyIndexMapping() (mapping.IndexMapping, error) {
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

	// Document mapping for survey entries
	entryMapping := bleve.NewDocumentMapping()

	// Name field (most important for search)
	nameField := bleve.NewTextFieldMapping()
	nameField.Analyzer = "standard_lower"
	nameField.Store = true
	entryMapping.AddFieldMappingsAt("name", nameField)

	// Title field
	titleField := bleve.NewTextFieldMapping()
	titleField.Analyzer = "standard_lower"
	titleField.Store = true
	entryMapping.AddFieldMappingsAt("title", titleField)

	// Detail field
	detailField := bleve.NewTextFieldMapping()
	detailField.Analyzer = "standard_lower"
	detailField.Store = false
	entryMapping.AddFieldMappingsAt("detail", detailField)

	// Keyword fields (exact match filtering)
	analyzerField := bleve.NewTextFieldMapping()
	analyzerField.Analyzer = keyword.Name
	entryMapping.AddFieldMappingsAt("analyzer", analyzerField)

	kindField := bleve.NewTextFieldMapping()
	kindField.Analyzer = keyword.Name
	entryMapping.AddFieldMappingsAt("kind", kindField)

	fileField := bleve.NewTextFieldMapping()
	fileField.Analyzer = keyword.Name
	entryMapping.AddFieldMappingsAt("file", fileField)

	indexMapping.AddDocumentMapping("survey_entry", entryMapping)
	indexMapping.DefaultMapping = entryMapping

	return indexMapping, nil
}

func surveyEntryToSearchDoc(e *survey.Entry) map[string]interface{} {
	return map[string]interface{}{
		"name":     e.Name,
		"title":    e.Title,
		"detail":   e.Detail,
		"analyzer": e.Analyzer,
		"kind":     e.Kind,
		"file":     e.FilePath,
	}
}

// surveyMatchFn returns a predicate that filters survey entries by the given options.
func surveyMatchFn(opts survey.SearchOptions) func(*survey.Entry) bool {
	return func(e *survey.Entry) bool {
		if opts.Analyzer != "" && e.Analyzer != opts.Analyzer {
			return false
		}
		if opts.Kind != "" && e.Kind != opts.Kind {
			return false
		}
		if opts.FilePath != "" && !strings.Contains(e.FilePath, opts.FilePath) {
			return false
		}
		return true
	}
}

// Close closes the survey store.
func (s *SurveyStoreImpl) Close() error {
	return s.searchableStore.Close()
}

// AddEntry stores a survey entry and indexes it for search.
func (s *SurveyStoreImpl) AddEntry(e *survey.Entry) error {
	return s.Add(e)
}

// GetEntry retrieves a survey entry by ID.
func (s *SurveyStoreImpl) GetEntry(id string) (*survey.Entry, error) {
	return s.Get(id)
}

// DeleteEntry removes a survey entry by ID.
func (s *SurveyStoreImpl) DeleteEntry(id string) error {
	return s.Delete(id)
}

func (s *SurveyStoreImpl) filters(opts survey.SearchOptions) map[string]string {
	filters := map[string]string{}
	if opts.Analyzer != "" {
		filters["analyzer"] = opts.Analyzer
	}
	if opts.Kind != "" {
		filters["kind"] = opts.Kind
	}
	if opts.FilePath != "" {
		filters[fileContains] = opts.FilePath
	}
	return filters
}

// SearchEntries performs full-text search on survey entries.
func (s *SurveyStoreImpl) SearchEntries(queryStr string, opts survey.SearchOptions) ([]*survey.SearchResult, error) {
	var results []*survey.SearchResult
	err := s.search(queryStr, s.filters(opts), opts.Limit, survey.DefaultSearchLimit, func(row *survey.Entry, score float64) bool {
		results = append(results, &survey.SearchResult{Entry: row, Score: score})
		return true
	})
	if err != nil {
		return nil, err
	}
	return results, nil
}

// ListEntries returns survey entries filtered by options (no full-text search).
func (s *SurveyStoreImpl) ListEntries(opts survey.SearchOptions) ([]*survey.Entry, error) {
	return s.list(s.filters(opts), surveyMatchFn(opts), opts.Limit, survey.DefaultListLimit)
}

// GetFileEntries returns all survey entries for a specific file.
func (s *SurveyStoreImpl) GetFileEntries(filePath string) ([]*survey.Entry, error) {
	return s.ListEntries(survey.SearchOptions{FilePath: filePath, Limit: -1})
}

// ClearAnalyzer removes all survey entries for a specific analyzer.
func (s *SurveyStoreImpl) ClearAnalyzer(analyzer string) (int, error) {
	if s.nativeRows() {
		return s.replaceAnalyzer(analyzer, nil)
	}
	return s.searchableStore.ClearAnalyzer(analyzer)
}

// Stats returns aggregate survey entry counts, optionally filtering by SearchOptions.
func (s *SurveyStoreImpl) Stats(opts survey.SearchOptions) (*survey.Stats, error) {
	stats := &survey.Stats{
		ByAnalyzer: make(map[string]int),
		ByKind:     make(map[string]int),
	}
	err := s.visitMatching(s.filters(opts), surveyMatchFn(opts), func(e *survey.Entry) {
		stats.Total++
		stats.ByAnalyzer[e.Analyzer]++
		stats.ByKind[e.Kind]++
	})
	if err != nil {
		return nil, err
	}
	return stats, nil
}

// ReplaceEntriesForAnalyzer atomically replaces all entries for an analyzer.
// On success, old entries are gone and new ones are stored.
func (s *SurveyStoreImpl) ReplaceEntriesForAnalyzer(analyzer string, newEntries []*survey.Entry) error {
	if s.nativeRows() {
		_, err := s.replaceAnalyzer(analyzer, newEntries)
		return err
	}
	return s.replace(func(e *survey.Entry) bool {
		return e.Analyzer == analyzer
	}, newEntries)
}

// ReplaceEntriesForAnalyzerAndFile atomically replaces entries for an analyzer within a specific file.
func (s *SurveyStoreImpl) ReplaceEntriesForAnalyzerAndFile(analyzer, filePath string, newEntries []*survey.Entry) error {
	return s.ReplaceEntriesForFiles(analyzer, map[string]bool{filePath: true}, newEntries)
}

func (s *SurveyStoreImpl) replaceAnalyzer(analyzer string, entries []*survey.Entry) (int, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	idx := s.idx.(primaryIndex)
	ids, err := idx.FilteredIDs(context.Background(), map[string]string{"analyzer": analyzer})
	if err != nil {
		return 0, err
	}
	if err = s.commitEntries(ids, entries); err != nil {
		return 0, err
	}
	return len(ids), nil
}

// The caller holds writeMu from ID selection through the single data commit.
// A failed encoding or filter cannot leave an analyzer partially replaced.
func (s *SurveyStoreImpl) commitEntries(ids []string, entries []*survey.Entry) error {
	puts, _, err := s.prepareRows(entries)
	if err != nil {
		return err
	}
	return s.idx.(primaryIndex).CommitRows(puts, ids)
}

// RepairSearch completes a deferred index rebuild, including when a refresh
// retry has no more rows to change in Bolt.
func (s *SurveyStoreImpl) RepairSearch() error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.repairSearchLocked()
}

// EntriesForAnalyzerAndFile reads the authoritative rows for one exact group.
func (s *SurveyStoreImpl) EntriesForAnalyzerAndFile(analyzer, path string) ([]*survey.Entry, error) {
	s.writeMu.RLock()
	defer s.writeMu.RUnlock()
	if s.nativeRows() {
		return nativeSurveyEntries(s.idx.(primaryIndex), map[string]string{"analyzer": analyzer, "file": path}, 0)
	}
	prefix := surveyFileKey(analyzer, path)
	var entries []*survey.Entry
	err := s.db.View(func(tx *bolt.Tx) error {
		rows := tx.Bucket(BucketSurvey)
		cursor := tx.Bucket(secondaryBucket).Cursor()
		for key, _ := cursor.Seek(prefix); bytes.HasPrefix(key, prefix); key, _ = cursor.Next() {
			var entry survey.Entry
			if err := json.Unmarshal(rows.Get(key[len(prefix):]), &entry); err != nil {
				return err
			}
			entries = append(entries, &entry)
		}
		return nil
	})
	return entries, err
}

// ReplaceEntriesForFiles publishes one incremental analyzer batch.
// A selected path with no new rows removes its previous entries.
func (s *SurveyStoreImpl) ReplaceEntriesForFiles(analyzer string, paths map[string]bool, entries []*survey.Entry) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.nativeRows() {
		idx := s.idx.(primaryIndex)
		ids, err := idx.FileIDs(context.Background(), analyzer, slices.Collect(maps.Keys(paths)))
		if err != nil {
			return err
		}
		return s.commitEntries(ids, entries)
	}
	prefixes := make([][]byte, 0, len(paths))
	for path := range paths {
		prefixes = append(prefixes, surveyFileKey(analyzer, path))
	}
	_, err := s.replaceLocked(nil, prefixes, entries)
	return err
}

func backfillSurveyFileIndex(tx *bolt.Tx) error {
	idx, err := tx.CreateBucket(secondaryBucket)
	if err != nil {
		return err
	}
	return tx.Bucket(BucketSurvey).ForEach(func(id, data []byte) error {
		var entry survey.Entry
		if err := json.Unmarshal(data, &entry); err != nil {
			return err
		}
		return idx.Put(append(surveyFileKey(entry.Analyzer, entry.FilePath), id...), nil)
	})
}

func surveyFileKey(analyzer, path string) []byte {
	key := binary.AppendUvarint(nil, uint64(len(analyzer)))
	key = append(key, analyzer...)
	key = binary.AppendUvarint(key, uint64(len(path)))
	return append(key, path...)
}

// Clear removes all survey entries.
func (s *SurveyStoreImpl) Clear() error {
	return s.searchableStore.Clear()
}

func nativeSurveyEntries(idx primaryIndex, filters map[string]string, limit int) ([]*survey.Entry, error) {
	ids, err := idx.FilteredIDs(context.Background(), filters)
	if err != nil {
		return nil, err
	}
	if limit > 0 && len(ids) > limit {
		ids = ids[:limit]
	}
	var entries []*survey.Entry
	for batch := range slices.Chunk(ids, projectionBatch) {
		rows, err := decodeRows(idx, batch, func(e *survey.Entry) string { return e.ID })
		if err != nil {
			return nil, err
		}
		entries = append(entries, rows...)
	}
	return entries, nil
}

// ReadSurveyEntriesRO reads one consistent generation without creating a
// store or triggering migration. An empty kind or zero limit selects all.
func ReadSurveyEntriesRO(dir, kind string, limit int) ([]*survey.Entry, error) {
	p, err := readProfile(dir, "survey")
	if err != nil {
		return nil, err
	}
	if surveyRecords.native(p) {
		path, err := surveyRecords.checkPrimary(dir)
		if err != nil {
			return nil, err
		}
		reader, err := openSurveyReader(path)
		if err != nil {
			return nil, err
		}
		filters := map[string]string{}
		if kind != "" {
			filters["kind"] = kind
		}
		rows, err := nativeSurveyEntries(reader, filters, limit)
		if err = errors.Join(err, reader.Close()); err != nil {
			return nil, err
		}
		return rows, nil
	}
	path := filepath.Join(dir, "survey.db")
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	db, err := bolt.Open(path, 0o600, &bolt.Options{
		ReadOnly: true,
		Timeout:  500 * time.Millisecond,
	})
	if err != nil {
		return nil, err
	}
	defer db.Close()

	errLimit := errors.New("limit reached")
	var entries []*survey.Entry
	err = db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketSurvey)
		if b == nil {
			return nil
		}
		return b.ForEach(func(_, v []byte) error {
			var e survey.Entry
			if err := json.Unmarshal(v, &e); err != nil {
				return nil
			}
			if kind != "" && e.Kind != kind {
				return nil
			}
			entries = append(entries, &e)
			if limit > 0 && len(entries) >= limit {
				return errLimit
			}
			return nil
		})
	})
	if errors.Is(err, errLimit) {
		err = nil
	}
	return entries, err
}
