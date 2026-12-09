package main

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/code"
	"github.com/jmylchreest/aide/aide/pkg/store"
	"github.com/jmylchreest/aide/aide/pkg/survey"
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
		if err := q.refresh(context.Background(), paths); err != nil {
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
	if next := refresh(1)[0]; next.Metadata["line"] != "5" {
		t.Fatal("registration did not move")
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
