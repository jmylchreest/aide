//go:build indicis_backend

package surveyrun

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	git "github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/jmylchreest/aide/aide/pkg/code"
	"github.com/jmylchreest/aide/aide/pkg/config"
	"github.com/jmylchreest/aide/aide/pkg/store"
	"github.com/jmylchreest/aide/aide/pkg/survey"
)

func TestSurveyPrimaryAnalyzerRerun(t *testing.T) {
	previous := config.Get()
	t.Cleanup(func() { config.Set(previous) })
	config.Set(&config.Config{})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	root := t.TempDir()
	repo, err := git.PlainInit(root, false)
	must(err)
	worktree, err := repo.Worktree()
	must(err)
	db := filepath.Join(root, ".aide", "memory", "memory.db")
	checkout, err := store.CheckoutInfo(db, root)
	must(err)
	must(store.RegisterCheckout(db, checkout))
	dir := filepath.Join(store.CheckoutDir(db, checkout), "survey")
	cs, err := store.NewCodeStore(filepath.Join(t.TempDir(), "index.db"), filepath.Join(t.TempDir(), "search"))
	must(err)
	defer cs.Close()
	helper := "package main\nfunc help() {}\n"
	must(os.WriteFile(filepath.Join(root, "help.go"), []byte(helper), 0600))
	_, err = worktree.Add("help.go")
	must(err)
	must(cs.IndexFileBatch("help.go", []*code.Symbol{{Name: "help", Kind: "function", FilePath: "help.go", StartLine: 2}}, nil, time.Unix(1700000000, 0), int64(len(helper))))
	commit := func(content string, line int) string {
		t.Helper()
		when := time.Unix(1700000000+int64(line), 0).UTC()
		must(os.WriteFile(filepath.Join(root, "main.go"), []byte(content), 0600))
		_, err := worktree.Add("main.go")
		must(err)
		hash, err := worktree.Commit("update entrypoint", &git.CommitOptions{
			Author: &object.Signature{Name: "Test", Email: "test@example.org", When: when},
		})
		must(err)
		must(cs.IndexFileBatch("main.go", []*code.Symbol{{Name: "main", Kind: "function", FilePath: "main.go", StartLine: line}}, []*code.Reference{{SymbolName: "help", Kind: "call", Line: line}}, when, int64(len(content))))
		return hash.String()
	}
	open := func() *store.SurveyStoreImpl {
		t.Helper()
		s, err := store.NewSurveyStore(dir)
		must(err)
		return s
	}
	const analyzer = survey.AnalyzerEntrypoints
	run := func(s *store.SurveyStoreImpl) {
		t.Helper()
		results := Run(root, []string{analyzer, survey.AnalyzerModules}, s, cs)
		if len(results) != 2 {
			t.Fatalf("incomplete run: %+v", results)
		}
		for _, r := range results {
			if r.Err != "" || r.Entries != 1 {
				t.Fatalf("analyzer result: %+v", r)
			}
		}
	}
	read := func(s *store.SurveyStoreImpl, stamp, line string, behind int) *survey.Entry {
		t.Helper()
		rows, err := s.EntriesForAnalyzerAndFile(analyzer, "main.go")
		must(err)
		if len(rows) != 1 || rows[0].Metadata["line"] != line || survey.RunCommitForEntries(rows) != stamp {
			t.Fatalf("expected one entry at %s line %s, got %+v", stamp, line, rows)
		}
		fresh, err := survey.ComputeFreshness(root, survey.RunCommitForEntries(rows))
		must(err)
		if fresh == nil || !fresh.Found || fresh.Behind != behind {
			t.Fatalf("expected %d commits behind, got %+v", behind, fresh)
		}
		return rows[0]
	}

	first := commit("package main\nfunc main() { help() }\n", 2)
	before := open()
	run(before)
	original := read(before, first, "2", 0)
	// An older installation can have an ID that the current detector would
	// not generate. A rerun must read and reuse this persisted assignment.
	original.ID = "legacy-main"
	original.CreatedAt = time.Unix(1600000000, 0).UTC()
	must(before.ReplaceEntriesForAnalyzer(analyzer, []*survey.Entry{original}))
	module, err := before.ListEntries(survey.SearchOptions{Analyzer: survey.AnalyzerModules, Limit: -1})
	must(err)
	if len(module) != 1 {
		t.Fatalf("unexpected modules: %+v", module)
	}
	module[0].Metadata["community_id"] = "42"
	must(before.ReplaceEntriesForAnalyzer(survey.AnalyzerModules, module))
	must(before.Close())
	_, err = store.MigrateStorage(t.Context(), db, root, []string{"survey"}, false)
	must(err)
	if path := store.SurveyDataPath(dir); filepath.Base(path) != "search.indicis-v2" {
		t.Fatalf("unexpected survey primary %s", path)
	}
	next := commit("package main\n\nfunc main() { help() }\n", 3)
	native := open()
	read(native, first, "2", 1)
	run(native)
	check := func(s *store.SurveyStoreImpl) {
		t.Helper()
		members, err := s.ListEntries(survey.SearchOptions{Analyzer: survey.AnalyzerModules, Limit: -1})
		must(err)
		assignments := survey.PreviousAssignmentFromEntries(members)
		if len(assignments) != 2 || assignments["main.go"] != 42 || assignments["help.go"] != 42 || survey.RunCommitForEntries(members) != next {
			t.Fatalf("module lineage after rerun: %v at %q", assignments, survey.RunCommitForEntries(members))
		}
		row := read(s, next, "3", 0)
		if row.ID != original.ID || !row.CreatedAt.Equal(original.CreatedAt) {
			t.Fatalf("entrypoint identity replaced: %+v", row)
		}
	}
	check(native)
	must(native.Close())
	_, err = store.MigrateStorage(t.Context(), db, root, []string{"survey"}, true)
	must(err)
	after := open()
	defer after.Close()
	check(after)
}
