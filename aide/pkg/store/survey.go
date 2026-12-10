package store

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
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
	"github.com/blevesearch/bleve/v2/search/query"
	"github.com/jmylchreest/aide/aide/pkg/survey"
)

var (
	BucketSurvey     = []byte("survey_entries")
	BucketSurveyMeta = []byte("survey_meta")
)

// SurveyStoreImpl implements SurveyStore using BoltDB + Bleve,
// backed by the generic searchableStore.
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
	ss, err := newSearchableStore(searchableStoreConfig[survey.Entry]{
		Dir:            dir,
		DBFilename:     "survey.db",
		BucketName:     BucketSurvey,
		MetaBucketName: BucketSurveyMeta,
		StoreName:      "survey",

		BuildIndexMapping: buildSurveyIndexMapping,
		ToSearchDoc:       surveyEntryToSearchDoc,

		GetID:        func(e *survey.Entry) string { return e.ID },
		SetID:        func(e *survey.Entry, id string) { e.ID = id },
		GetCreatedAt: func(e *survey.Entry) time.Time { return e.CreatedAt },
		SetCreatedAt: func(e *survey.Entry, t time.Time) { e.CreatedAt = t },
		GetAnalyzer:  func(e *survey.Entry) string { return e.Analyzer },

		RunMigrations:             RunSurveyMigrations,
		SecondaryKey:              func(e *survey.Entry) []byte { return surveyFileKey(e.Analyzer, e.FilePath) },
		RecoverSearchReplacements: true,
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

// SearchEntries performs full-text search on survey entries.
func (s *SurveyStoreImpl) SearchEntries(queryStr string, opts survey.SearchOptions) ([]*survey.SearchResult, error) {
	// Build bleve filter queries for the search-level filters.
	var filters []query.Query
	if opts.Analyzer != "" {
		q := bleve.NewTermQuery(opts.Analyzer)
		q.SetField("analyzer")
		filters = append(filters, q)
	}
	if opts.Kind != "" {
		q := bleve.NewTermQuery(opts.Kind)
		q.SetField("kind")
		filters = append(filters, q)
	}
	if opts.FilePath != "" {
		q := bleve.NewTermQuery(opts.FilePath)
		q.SetField("file")
		filters = append(filters, q)
	}

	hits, err := s.searchBleve(queryStr, filters, opts.Limit, survey.DefaultSearchLimit)
	if err != nil {
		return nil, err
	}

	var results []*survey.SearchResult
	for _, hit := range hits {
		e, err := s.Get(hit.ID)
		if err != nil {
			continue
		}
		results = append(results, &survey.SearchResult{
			Entry: e,
			Score: hit.Score,
		})
	}
	return results, nil
}

// ListEntries returns survey entries filtered by options (no full-text search).
func (s *SurveyStoreImpl) ListEntries(opts survey.SearchOptions) ([]*survey.Entry, error) {
	return s.list(surveyMatchFn(opts), opts.Limit, survey.DefaultListLimit)
}

// GetFileEntries returns all survey entries for a specific file.
func (s *SurveyStoreImpl) GetFileEntries(filePath string) ([]*survey.Entry, error) {
	return s.ListEntries(survey.SearchOptions{FilePath: filePath, Limit: 1000})
}

// ClearAnalyzer removes all survey entries for a specific analyzer.
func (s *SurveyStoreImpl) ClearAnalyzer(analyzer string) (int, error) {
	return s.searchableStore.ClearAnalyzer(analyzer)
}

// Stats returns aggregate survey entry counts, optionally filtering by SearchOptions.
func (s *SurveyStoreImpl) Stats(opts survey.SearchOptions) (*survey.Stats, error) {
	stats := &survey.Stats{
		ByAnalyzer: make(map[string]int),
		ByKind:     make(map[string]int),
	}
	err := s.visitMatching(surveyMatchFn(opts), func(e *survey.Entry) {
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
// On error, old entries remain untouched.
func (s *SurveyStoreImpl) ReplaceEntriesForAnalyzer(analyzer string, newEntries []*survey.Entry) error {
	return s.replace(func(e *survey.Entry) bool {
		return e.Analyzer == analyzer
	}, newEntries)
}

// ReplaceEntriesForAnalyzerAndFile atomically replaces entries for an analyzer within a specific file.
func (s *SurveyStoreImpl) ReplaceEntriesForAnalyzerAndFile(analyzer, filePath string, newEntries []*survey.Entry) error {
	return s.replace(func(e *survey.Entry) bool {
		return e.Analyzer == analyzer && e.FilePath == filePath
	}, newEntries)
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

// ReplaceEntriesForFiles commits one incremental analyzer batch in a single
// Bolt transaction and search-index update. A selected path with no rows
// removes its previous entries.
func (s *SurveyStoreImpl) ReplaceEntriesForFiles(analyzer string, paths map[string]bool, entries []*survey.Entry) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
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

// ReadSurveyEntriesRO reads survey entries of one kind straight from the
// bolt file in a survey store directory, without opening the bleve index
// (which holds a process lock) or taking a writable bolt lock. For
// observers like aide-web inspecting a project whose daemon is not
// running. kind "" matches all; limit 0 means no cap.
func ReadSurveyEntriesRO(dir, kind string, limit int) ([]*survey.Entry, error) {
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
