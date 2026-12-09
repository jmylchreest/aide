package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/store"
	"github.com/jmylchreest/aide/aide/pkg/survey"
)

const (
	surveyBatchSize   = 8
	surveyQuietPeriod = 200 * time.Millisecond
)

// One worker per checkout. Indexing only enqueues a path; the worker reads
// the latest committed index rows after yielding to foreground work.
type surveyRefresh struct {
	root     string
	code     store.CodeIndexStore
	entries  *store.SurveyStoreImpl
	mu       sync.Mutex
	lastEdit time.Time
	pending  map[string]bool
	paths    []string
	wake     chan struct{}
}

func (s *MCPServer) startSurveyRefresh() {
	cs, ok := s.getCodeStore().(*store.CodeStore)
	entries, hasEntries := s.surveyStore().(*store.SurveyStoreImpl)
	if !ok || !hasEntries {
		return
	}
	q := &surveyRefresh{
		root: s.sourceRoot(), code: cs, entries: entries,
		pending: make(map[string]bool), wake: make(chan struct{}, 1),
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.unifiedWatcherMu.Lock()
	if s.backgroundStopped {
		s.unifiedWatcherMu.Unlock()
		cancel()
		return
	}
	s.surveyCancel = cancel
	s.background.Add(1)
	s.unifiedWatcherMu.Unlock()
	go func() {
		defer s.background.Done()
		cs.SetFileChangeHandler(q.enqueue)
		defer cs.SetFileChangeHandler(nil)
		q.run(ctx)
	}()
}

func (q *surveyRefresh) enqueue(path string) {
	if path == "" {
		q.add("", true)
		return
	}
	if filepath.IsAbs(path) {
		rel, err := filepath.Rel(q.root, path)
		if err != nil {
			return
		}
		path = rel
	}
	if survey.EntrypointPack(path) == nil {
		return
	}
	q.add(path, true)
}

func (q *surveyRefresh) add(path string, edited bool) {
	q.mu.Lock()
	if edited {
		q.lastEdit = time.Now()
	}
	if !q.pending[path] {
		q.pending[path] = true
		q.paths = append(q.paths, path)
	}
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *surveyRefresh) take() []string {
	q.mu.Lock()
	defer q.mu.Unlock()
	n := min(surveyBatchSize, len(q.paths))
	batch := slices.Clone(q.paths[:n])
	for _, p := range batch {
		delete(q.pending, p)
	}
	q.paths = q.paths[n:]
	return batch
}

func (q *surveyRefresh) inventory(ctx context.Context) {
	// Recover missed changes, including deletions while the daemon was down.
	infos, err := q.code.ListAllFileInfo()
	if err != nil {
		mcpLog.Printf("survey file inventory: %v", err)
	}
	for _, info := range infos {
		if ctx.Err() != nil {
			return
		}
		if survey.EntrypointPack(info.Path) != nil {
			q.add(info.Path, false)
		}
	}
	old, err := q.entries.ListEntries(survey.SearchOptions{Analyzer: survey.AnalyzerEntrypoints, Limit: -1})
	if err != nil {
		mcpLog.Printf("survey entry inventory: %v", err)
	}
	for _, e := range old {
		if ctx.Err() != nil {
			return
		}
		q.add(e.FilePath, false)
	}
}

func (q *surveyRefresh) run(ctx context.Context) {
	q.inventory(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-q.wake:
		}
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(surveyQuietPeriod):
			}
			q.mu.Lock()
			busy := time.Since(q.lastEdit) < surveyQuietPeriod
			q.mu.Unlock()
			if busy {
				continue
			}
			batch := q.take()
			if len(batch) == 0 {
				break
			}
			if err := q.refresh(ctx, batch); err != nil && ctx.Err() == nil {
				mcpLog.Printf("incremental survey: %v", err)
			}
		}
	}
}

func (q *surveyRefresh) refresh(ctx context.Context, paths []string) error {
	var errs []error
	changes := make(map[string]bool)
	var rows []*survey.Entry
	for _, p := range paths {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if p == "" {
			q.inventory(ctx)
			continue
		}
		next, err := q.detect(p)
		if err == nil {
			var changed bool
			changed, err = q.changed(p, next)
			if err == nil && changed {
				survey.AnnotateEstTokens(q.root, next)
				changes[p] = true
				rows = append(rows, next...)
			}
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", p, err))
		}
	}
	if len(changes) > 0 && ctx.Err() == nil {
		if err := q.entries.ReplaceEntriesForFiles(survey.AnalyzerEntrypoints, changes, rows); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (q *surveyRefresh) changed(p string, next []*survey.Entry) (bool, error) {
	// SearchEntries uses the exact file and analyzer keyword indexes. One
	// extra hit is sufficient to detect a removal without loading every row.
	hits, err := q.entries.SearchEntries("", survey.SearchOptions{Analyzer: survey.AnalyzerEntrypoints, FilePath: p, Limit: len(next) + 1})
	if err != nil {
		return false, err
	}
	old := make([]*survey.Entry, 0, len(hits))
	for _, hit := range hits {
		old = append(old, hit.Entry)
	}
	return !sameEntrypoints(next, old), nil
}

func (q *surveyRefresh) detect(path string) ([]*survey.Entry, error) {
	pack := survey.EntrypointPack(path)
	if pack == nil {
		return nil, nil
	}
	syms, err := q.code.GetFileSymbols(path)
	if errors.Is(err, store.ErrNotFound) {
		// Missing symbol data on a tracked file is a read failure. Retire
		// previous entries only after confirming the file itself is absent.
		if _, infoErr := q.code.GetFileInfo(path); errors.Is(infoErr, store.ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	if err != nil {
		return nil, err
	}
	refs, err := q.code.GetFileReferences(path)
	if err != nil {
		return nil, err
	}
	symbols := make([]survey.SymbolHit, 0, len(syms))
	for _, s := range syms {
		symbols = append(symbols, survey.SymbolHit{Name: s.Name, Kind: s.Kind, FilePath: path, Line: s.StartLine})
	}
	hits := make([]survey.ReferenceHit, 0, len(refs))
	for _, r := range refs {
		hits = append(hits, survey.ReferenceHit{Symbol: r.SymbolName, Kind: r.Kind, FilePath: path, Line: r.Line})
	}
	return survey.FileEntrypoints(pack, symbols, hits), nil
}

// Generated IDs, timestamps and token estimates can change on a body-only
// edit. Only the detector's output determines whether to replace rows.
func sameEntrypoints(a, b []*survey.Entry) bool {
	if len(a) != len(b) {
		return false
	}
	type key struct{ name, title, detail, lang, kind, line string }
	counts := make(map[key]int, len(a))
	entryKey := func(e *survey.Entry) key {
		return key{e.Name, e.Title, e.Detail, e.Metadata["language"], e.Metadata["type"], e.Metadata["line"]}
	}
	for _, e := range a {
		counts[entryKey(e)]++
	}
	for _, e := range b {
		k := entryKey(e)
		if counts[k] == 0 {
			return false
		}
		counts[k]--
	}
	return true
}
