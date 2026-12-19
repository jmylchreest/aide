package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"

	"github.com/jmylchreest/aide/aide/pkg/code"
	"github.com/jmylchreest/aide/aide/pkg/store"
	"github.com/jmylchreest/aide/aide/pkg/survey"
	"github.com/jmylchreest/aide/aide/pkg/surveyrun"
)

func TestSurveyRefreshIndexedEntrypoints(t *testing.T) {
	root := t.TempDir()
	cs, err := store.NewCodeStore(filepath.Join(root, "code.db"), filepath.Join(root, "code.bleve"))
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	ss, err := store.NewSurveyStore(filepath.Join(root, "survey"))
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	q := surveyRefresh{root: root, code: cs, entries: ss, pending: map[string]bool{}, wake: make(chan struct{}, 1)}
	path := "routes.go"
	index := func(line int) {
		t.Helper()
		refs := []*code.Reference{}
		if line > 0 {
			refs = append(refs, &code.Reference{SymbolName: "http.HandleFunc", Kind: "call", FilePath: path, Line: line})
		}
		if err := cs.IndexFileBatch(path, nil, refs, time.Now(), 55); err != nil {
			t.Fatal(err)
		}
	}
	refresh := func(want int) []*survey.Entry {
		t.Helper()
		q.enqueue(filepath.Join(root, path))
		q.enqueue(path)
		q.enqueue("README.md")
		q.enqueue("routes_test.go")
		paths := q.take()
		if len(paths) != 1 || paths[0] != path {
			t.Fatalf("queued %v", paths)
		}
		if _, err := q.refresh(context.Background(), paths); err != nil {
			t.Fatal(err)
		}
		es, err := ss.ListEntries(survey.SearchOptions{Analyzer: survey.AnalyzerEntrypoints})
		if err != nil || len(es) != want {
			t.Fatalf("got %v, %v; want %d entries", es, err, want)
		}
		return es
	}
	index(3)
	first := refresh(1)[0]
	index(3)
	if next := refresh(1)[0]; next.ID != first.ID {
		t.Fatal("unchanged registration was rewritten")
	}
	index(5)
	if next := refresh(1)[0]; next.Metadata["line"] != "5" || next.ID != first.ID {
		t.Fatal("registration did not retain its ID when it moved")
	}
	if res := surveyrun.Run(root, []string{survey.AnalyzerEntrypoints}, ss, cs); res[0].Err != "" {
		t.Fatal(res[0].Err)
	}
	if next := refresh(1)[0]; next.ID != first.ID || !next.CreatedAt.Equal(first.CreatedAt) {
		t.Fatal("full run assigned a new identity to the existing registration")
	}
	index(0)
	refresh(0)
	index(1)
	refresh(1)
	if err := cs.ClearFile(path); err != nil {
		t.Fatal(err)
	}
	refresh(0)
}

func BenchmarkSurveyEnqueueDuringEditBurst(b *testing.B) {
	q := surveyRefresh{root: b.TempDir(), pending: map[string]bool{}, wake: make(chan struct{}, 1)}
	for b.Loop() {
		q.enqueue("internal/server/routes.go")
	}
}

// Exercise the daemon callback and startup backfill with a populated code
// index, then remove the file through the same store used by reconciliation.
func TestSurveyRefreshLifecycle(t *testing.T) {
	root := t.TempDir()
	cs, err := store.NewCodeStore(filepath.Join(root, "index.db"), filepath.Join(root, "search.bleve"))
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	ss, err := store.NewSurveyStore(filepath.Join(root, "survey"))
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	index := func(path string) {
		t.Helper()
		if err := cs.IndexFileBatch(path, []*code.Symbol{{Name: "main", Kind: "function", StartLine: 1}}, nil, time.Now(), 10); err != nil {
			t.Fatal(err)
		}
	}
	index("old.go")
	s := newMCPServer(&mcpBackend{codeStore: cs, surveyStore: ss})
	s.checkoutRoot = root
	s.codeStoreReady.Store(true)
	s.startSurveyRefresh()
	defer s.stopCodeWatcher()
	expect := func(n int) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			es, err := ss.ListEntries(survey.SearchOptions{Analyzer: survey.AnalyzerEntrypoints})
			if err != nil {
				t.Fatal(err)
			}
			if len(es) == n {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("did not converge to %d entries", n)
	}
	expect(1)
	index("new.go")
	expect(2)
	if err := cs.ClearFile("old.go"); err != nil {
		t.Fatal(err)
	}
	expect(1)
	if err := cs.Clear(); err != nil {
		t.Fatal(err)
	}
	expect(0)
}

// Compare the foreground write and lookup while the worker drains an
// existing checkout backlog. Use a fixed iteration count for paired runs.
func BenchmarkSurveyForeground(b *testing.B) {
	for _, enabled := range []bool{false, true} {
		b.Run(fmt.Sprintf("worker=%t", enabled), func(b *testing.B) {
			root := b.TempDir()
			cs, err := store.NewCodeStore(filepath.Join(root, "index.db"), filepath.Join(root, "search.bleve"))
			if err != nil {
				b.Fatal(err)
			}
			defer cs.Close()
			ss, err := store.NewSurveyStore(filepath.Join(root, "survey"))
			if err != nil {
				b.Fatal(err)
			}
			defer ss.Close()
			files := make([]code.FileBatch, 256)
			for i := range files {
				files[i] = code.FileBatch{Path: fmt.Sprintf("cmd/%d.go", i), Symbols: []*code.Symbol{{Name: "main", Kind: "function", StartLine: 1}}}
			}
			if err := cs.IndexFiles(files); err != nil {
				b.Fatal(err)
			}
			if enabled {
				s := newMCPServer(&mcpBackend{codeStore: cs, surveyStore: ss})
				s.checkoutRoot = root
				s.codeStoreReady.Store(true)
				s.startSurveyRefresh()
				defer s.stopCodeWatcher()
			}
			for b.Loop() {
				if err := cs.IndexFileBatch("edit.go", []*code.Symbol{{Name: "helper", Kind: "function"}}, nil, time.Now(), 32); err != nil {
					b.Fatal(err)
				}
				if _, err := cs.GetFileSymbols("edit.go"); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func TestIndexedSurveyAgreesWithRefresh(t *testing.T) {
	root := t.TempDir()
	cs, err := store.NewCodeStore(filepath.Join(root, "index.db"), filepath.Join(root, "search.bleve"))
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	ss, err := store.NewSurveyStore(filepath.Join(root, "survey"))
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	paths := []string{"server.go", "another.go"}
	for _, p := range paths {
		refs := make([]*code.Reference, 1, 131)
		refs[0] = &code.Reference{SymbolName: "RegisterUserServer", Kind: "call", Line: 1}
		for i := range 130 {
			refs = append(refs, &code.Reference{SymbolName: "http.HandleFunc", Kind: "call", Line: i + 2})
		}
		if err := cs.IndexFileBatch(p, nil, refs, time.Now(), 128); err != nil {
			t.Fatal(err)
		}
	}
	q := surveyRefresh{root: root, code: cs, entries: ss}
	if _, err := q.refresh(context.Background(), paths); err != nil {
		t.Fatal(err)
	}
	opts := survey.SearchOptions{Analyzer: survey.AnalyzerEntrypoints, Limit: -1}
	before, err := ss.ListEntries(opts)
	if err != nil || len(before) != 262 {
		t.Fatalf("incremental entries %d, err %v", len(before), err)
	}
	result := surveyrun.Run(root, []string{opts.Analyzer}, ss, cs)
	if result[0].Err != "" {
		t.Fatal(result[0].Err)
	}
	after, err := ss.ListEntries(opts)
	if err != nil || !sameEntrypoints(before, after) {
		t.Fatalf("full entries %d, err %v", len(after), err)
	}
	if err := cs.ClearFile(paths[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := q.refresh(context.Background(), paths[:1]); err != nil {
		t.Fatal(err)
	}
	remaining, err := ss.ListEntries(opts)
	if err != nil || len(remaining) != 131 {
		t.Fatalf("remaining %d, err %v", len(remaining), err)
	}
	for _, e := range remaining {
		if e.FilePath != paths[1] {
			t.Fatalf("unexpected surviving path %s", e.FilePath)
		}
	}
}

type failFirstReplacement struct {
	*store.SurveyStoreImpl
	failed bool
}

func (f *failFirstReplacement) ReplaceEntriesForFiles(a string, paths map[string]bool, rows []*survey.Entry) error {
	if !f.failed {
		f.failed = true
		return errors.New("transient write failure")
	}
	return f.SurveyStoreImpl.ReplaceEntriesForFiles(a, paths, rows)
}
func TestSurveyRetriesRemovalWithoutNewEdit(t *testing.T) {
	root := t.TempDir()
	cs, err := store.NewCodeStore(filepath.Join(root, "index.db"), filepath.Join(root, "search.bleve"))
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	ss, err := store.NewSurveyStore(filepath.Join(root, "survey"))
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	e := &survey.Entry{Analyzer: survey.AnalyzerEntrypoints, FilePath: "gone.go", Name: "main"}
	if err := ss.AddEntry(e); err != nil {
		t.Fatal(err)
	}
	flaky := &failFirstReplacement{SurveyStoreImpl: ss}
	q := surveyRefresh{root: root, code: cs, entries: flaky, pending: map[string]bool{}, wake: make(chan struct{}, 1)}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	done := make(chan struct{})
	go func() { defer close(done); q.run(ctx) }()
	defer func() { cancel(); <-done }()
	for ctx.Err() == nil {
		_, err := ss.GetEntry(e.ID)
		if errors.Is(err, store.ErrNotFound) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("stale row survived the transient error")
}

// A full run has finished reading the index when it starts diffing the old
// rows. Hold it there while the file changes and the worker requests its turn.
type pausedSurveyDiff struct {
	*store.SurveyStoreImpl
	collected chan struct{}
	resume    chan struct{}
}

func (s *pausedSurveyDiff) ListEntries(opts survey.SearchOptions) ([]*survey.Entry, error) {
	close(s.collected)
	<-s.resume
	return s.SurveyStoreImpl.ListEntries(opts)
}

type waitingSurveyWorker struct {
	*store.SurveyStoreImpl
	waiting chan struct{}
}

func (s *waitingSurveyWorker) LockEntrypointRun() func() {
	close(s.waiting)
	return s.SurveyStoreImpl.LockEntrypointRun()
}

func TestSurveyFullRunOverlapsFileRefresh(t *testing.T) {
	root := t.TempDir()
	cs, err := store.NewCodeStore(filepath.Join(root, "index.db"), filepath.Join(root, "search.bleve"))
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	ss, err := store.NewSurveyStore(filepath.Join(root, "survey"))
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	repo, err := git.PlainInit(root, false)
	if err != nil {
		t.Fatal(err)
	}
	tree, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	commit := func(msg string) string {
		t.Helper()
		hash, err := tree.Commit(msg, &git.CommitOptions{AllowEmptyCommits: true, Author: &object.Signature{Name: "Survey Test", Email: "test@example.com", When: time.Now()}})
		if err != nil {
			t.Fatal(err)
		}
		return hash.String()
	}
	index := func(path string, line int) {
		t.Helper()
		if err := cs.IndexFileBatch(path, []*code.Symbol{{Name: "main", Kind: "function", StartLine: line}}, nil, time.Now(), 80); err != nil {
			t.Fatal(err)
		}
	}
	first := commit("initial")
	index("a.go", 1)
	index("b.go", 1)
	q := surveyRefresh{root: root, code: cs, entries: ss}
	if _, err := q.refresh(context.Background(), []string{"a.go", "b.go"}); err != nil {
		t.Fatal(err)
	}
	assertFile := func(path, hash, line string) {
		t.Helper()
		entries, err := ss.GetFileEntries(path)
		if err != nil || len(entries) != 1 {
			t.Fatalf("%s entries %v err %v", path, entries, err)
		}
		meta := entries[0].Metadata
		if meta[survey.MetaRunCommit] != hash || meta["line"] != line {
			t.Fatalf("%s metadata %v", path, meta)
		}
	}
	assertFile("a.go", first, "1")
	assertFile("b.go", first, "1")
	full := &pausedSurveyDiff{ss, make(chan struct{}), make(chan struct{})}
	completed := make(chan []surveyrun.Result, 1)
	go func() { completed <- surveyrun.Run(root, []string{survey.AnalyzerEntrypoints}, full, cs) }()
	select {
	case <-full.collected:
	case <-time.After(5 * time.Second):
		t.Fatal("full run did not collect")
	}
	var release sync.Once
	resume := func() { release.Do(func() { close(full.resume) }) }
	defer resume()
	second := commit("edit")
	index("a.go", 7)
	worker := &waitingSurveyWorker{ss, make(chan struct{})}
	q.entries = worker
	refreshed := make(chan error, 1)
	go func() { _, err := q.refresh(context.Background(), []string{"a.go"}); refreshed <- err }()
	select {
	case <-worker.waiting:
	case <-time.After(5 * time.Second):
		t.Fatal("worker skipped publication lock")
	}
	select {
	case err := <-refreshed:
		t.Fatalf("worker finished before the full run published: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	resume()
	if res := <-completed; res[0].Err != "" {
		t.Fatal(res[0].Err)
	}
	if err := <-refreshed; err != nil {
		t.Fatal(err)
	}
	assertFile("a.go", second, "7")
	assertFile("b.go", first, "1")
	lines := surveyFreshnessLines(root, map[string]int{survey.AnalyzerEntrypoints: 2}, func(string) []*survey.Entry { t.Fatal("sampled a single file for analyzer freshness"); return nil })
	if len(lines) != 1 || !strings.Contains(lines[0], "per file") {
		t.Fatalf("freshness: %v", lines)
	}
}

func TestSurveyMaintenanceYieldsAndCoalesces(t *testing.T) {
	root := t.TempDir()
	ss, err := store.NewSurveyStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := store.NewCodeStore(filepath.Join(root, "code.db"), filepath.Join(root, "code.bleve"))
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	now := time.Now()
	m := &surveyMaintenance{store: ss}
	q := surveyRefresh{root: root, code: cs, entries: ss, maintenance: m, lastEdit: now}
	ctx := context.Background()
	q.maintain(ctx, now)
	if len(m.completed) != 0 {
		t.Fatal("ran during edit")
	}
	q.maintain(ctx, now.Add(10*time.Second))
	if len(m.completed) != 1 || m.completed[survey.AnalyzerTopology].IsZero() {
		t.Fatal(m.completed)
	}
	q.maintain(ctx, now.Add(20*time.Second))
	if len(m.completed) != 2 {
		t.Fatal(m.completed)
	}
	q.lastEdit = now.Add(23 * time.Second)
	q.lastStructure = q.lastEdit
	q.maintain(ctx, now.Add(30*time.Second))
	if m.completed[survey.AnalyzerModules] != now.Add(20*time.Second) {
		t.Fatal("ignored cooldown")
	}
	q.maintain(ctx, now.Add(2*time.Minute))
	if m.completed[survey.AnalyzerTopology] != now.Add(2*time.Minute) {
		t.Fatal("missed changes")
	}
}
