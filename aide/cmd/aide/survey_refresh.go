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
	"github.com/jmylchreest/aide/aide/pkg/surveyrun"
)

const (
	surveyBatchSize   = 8
	surveyQuietPeriod = 200 * time.Millisecond
)

type refreshEntryStore interface {
	LockEntrypointRun() func()
	ListEntries(survey.SearchOptions) ([]*survey.Entry, error)
	RepairSearch() error
	EntriesForAnalyzerAndFile(string, string) ([]*survey.Entry, error)
	ReplaceEntriesForFiles(string, map[string]bool, []*survey.Entry) error
}

// One worker per checkout. Indexing only enqueues a path; the worker reads
// the latest committed index rows after yielding to foreground work.
type surveyRefresh struct {
	root          string
	code          store.CodeIndexStore
	entries       refreshEntryStore
	mu            sync.Mutex
	lastEdit      time.Time
	lastStructure time.Time
	pending       map[string]bool
	paths         []string
	wake          chan struct{}
	maintenance   *surveyMaintenance
}

func (s *MCPServer) startSurveyRefresh() {
	cs, ok := s.getCodeStore().(*store.CodeStore)
	entries, hasEntries := s.surveyStore().(*store.SurveyStoreImpl)
	if !ok || !hasEntries {
		return
	}
	q := &surveyRefresh{
		root: s.sourceRoot(), code: cs, entries: entries,
		maintenance: &surveyMaintenance{store: entries, findings: s.findingsStore()},
		pending:     make(map[string]bool), wake: make(chan struct{}, 1),
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.unifiedWatcherMu.Lock()
	if s.backgroundStopped {
		s.unifiedWatcherMu.Unlock()
		cancel()
		return
	}
	s.surveyCancel = cancel
	s.surveyWorker = q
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
	q.mu.Lock()
	q.lastEdit = time.Now()
	q.mu.Unlock()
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

func (q *surveyRefresh) inventory(ctx context.Context) error {
	// Recover missed changes, including deletions while the daemon was down.
	infos, err := q.code.ListAllFileInfo()
	if err != nil {
		return err
	}
	for _, info := range infos {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if survey.EntrypointPack(info.Path) != nil {
			q.add(info.Path, false)
		}
	}
	old, err := q.entries.ListEntries(survey.SearchOptions{Analyzer: survey.AnalyzerEntrypoints, Limit: -1})
	if err != nil {
		return err
	}
	for _, e := range old {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		q.add(e.FilePath, false)
	}
	return nil
}

func (q *surveyRefresh) run(ctx context.Context) {
	q.add("", false)
	tick := time.NewTicker(10 * time.Second)
	defer tick.Stop()
	backoff := surveyQuietPeriod
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			q.maintain(ctx, now)
			continue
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
			if failed, err := q.refresh(ctx, batch); err != nil && ctx.Err() == nil {
				mcpLog.Printf("incremental survey: %v; retrying in %v", err, backoff)
				select {
				case <-ctx.Done():
					return
				case <-time.After(backoff):
				}
				for _, path := range failed {
					q.add(path, false)
				}
				backoff = min(2*backoff, 5*time.Second)
			} else {
				backoff = surveyQuietPeriod
			}
		}
	}
}

func (q *surveyRefresh) refresh(ctx context.Context, paths []string) ([]string, error) {
	unlock := q.entries.LockEntrypointRun()
	defer unlock()
	if err := q.entries.RepairSearch(); err != nil {
		return paths, err
	}
	head := survey.HeadCommit(q.root)
	var failed []string
	var errs []error
	changes := make(map[string]bool)
	var rows []*survey.Entry
	for _, p := range paths {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if p == "" {
			if err := q.inventory(ctx); err != nil {
				failed = append(failed, p)
				errs = append(errs, err)
			}
			continue
		}
		next, err := surveyrun.IndexedFileEntrypoints(q.code, p)
		if err == nil {
			var old []*survey.Entry
			old, err = q.entries.EntriesForAnalyzerAndFile(survey.AnalyzerEntrypoints, p)
			if err == nil && entrypointsChanged(next, old, head) {
				survey.AssignEntrypointIDs(next, old)
				survey.AnnotateEstTokens(q.root, next)
				changes[p] = true
				rows = append(rows, next...)
			}
		}
		if err != nil {
			failed = append(failed, p)
			errs = append(errs, fmt.Errorf("%s: %w", p, err))
		}
	}
	if len(changes) > 0 && ctx.Err() == nil {
		survey.StampRunCommit(rows, head)
		if err := q.entries.ReplaceEntriesForFiles(survey.AnalyzerEntrypoints, changes, rows); err != nil {
			for _, p := range paths {
				if changes[p] {
					failed = append(failed, p)
				}
			}
			errs = append(errs, err)
		}
	}
	return failed, errors.Join(errs...)
}

func entrypointsChanged(next, old []*survey.Entry, head string) bool {
	for _, entry := range old {
		if head != "" && entry.Metadata[survey.MetaRunCommit] == "" {
			return true
		}
	}
	return !sameEntrypoints(next, old)
}

// The detector's output determines whether a file needs replacement.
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
