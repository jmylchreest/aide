//go:build indicis_backend

package store

import (
	"errors"
	"os"
	"testing"

	bolt "go.etcd.io/bbolt"

	"github.com/jmylchreest/aide/aide/pkg/code"
	indicis "github.com/jmylchreest/indicis/go"
)

func TestIndicisReindexAndReopen(t *testing.T) {
	dir := t.TempDir()
	open := func() *CodeStore {
		t.Helper()
		s, err := codeLocation(dir, false, boltIndicis).Open()
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	for _, name := range []string{"before", "after"} {
		if err := s.IndexFiles([]code.FileBatch{{Path: "a.c", Symbols: []*code.Symbol{{ID: "stable", Name: name, Kind: "function"}}}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open()
	defer s.Close()
	for _, q := range []string{"*after*", "*before*"} {
		hits, err := s.SearchSymbols(q, code.SearchOptions{})
		if err != nil || (q == "*after*" && len(hits) != 1) || (q == "*before*" && len(hits) != 0) {
			t.Fatalf("%s: %v, %v", q, hits, err)
		}
	}
}

func TestIndicisReaderBudgets(t *testing.T) {
	for _, tc := range []struct {
		mode, mb string
		want     uint64
	}{
		{"full", "", 4 << 30}, {"full", "0", 0}, {"full", "2048", 2 << 30}, {"budgeted", "", 32 << 20},
		{"", "", 32 << 20}, {"active", "", 96 << 20}, {"ACTIVE", "", 96 << 20},
		{"active", "0", 0}, {"active", "48", 48 << 20}, {"active", "bad", 96 << 20},
	} {
		t.Setenv("AIDE_INDICIS_RESIDENCY", tc.mode)
		t.Setenv("AIDE_INDICIS_BUDGET_MB", tc.mb)
		if tc.mode == "active" && indicisResidency() != indicis.ResidencyBudgeted {
			t.Fatal("active preset requires a budgeted reader")
		}
		if got := indicisBudgetBytes(); got != tc.want {
			t.Errorf("%s budget %q: got %d, want %d", tc.mode, tc.mb, got, tc.want)
		}
	}
}

func TestIndicisPipelineFlushBeforeReadAndClear(t *testing.T) {
	t.Setenv("AIDE_INDICIS_PIPELINE", "1")
	t.Setenv("AIDE_INDICIS_POSTINGS", "1")
	s, err := codeLocation(t.TempDir(), false, boltIndicis).Open()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.AddSymbol(&code.Symbol{Name: "Before", FilePath: "a.c", Kind: code.KindFunction}); err != nil {
		t.Fatal(err)
	}
	hits, err := s.SearchSymbols("Before", code.SearchOptions{})
	if err != nil || len(hits) != 1 {
		t.Fatalf("unflushed read: %v %v", hits, err)
	}
	if err := s.AddSymbol(&code.Symbol{Name: "Pending", FilePath: "b.c", Kind: code.KindFunction}); err != nil {
		t.Fatal(err)
	}
	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}
	hits, err = s.SearchSymbols("Pending", code.SearchOptions{})
	if err != nil || len(hits) != 0 {
		t.Fatalf("after clear: %v %v", hits, err)
	}
}

func TestIndicisMissingPayloadFailsQuery(t *testing.T) {
	s, err := codeLocation(t.TempDir(), false, boltIndicis).Open()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	sym := &code.Symbol{Name: "needle", Kind: "function", FilePath: "a.go"}
	if err := s.AddSymbol(sym); err != nil {
		t.Fatal(err)
	}
	if hits, err := s.SearchSymbols("needle", code.SearchOptions{}); err != nil || len(hits) != 1 {
		t.Fatalf("before damage: %v %v", hits, err)
	}
	if err := s.db.Update(func(tx *bolt.Tx) error { return tx.Bucket(BucketSymbols).Delete([]byte(sym.ID)) }); err != nil {
		t.Fatal(err)
	}
	if hits, err := s.SearchSymbols("needle", code.SearchOptions{}); !errors.Is(err, ErrNotFound) || hits != nil {
		t.Fatalf("partial result: %v %v", hits, err)
	}
}

func TestIndicisNavigationTiesAndRefresh(t *testing.T) {
	dir := t.TempDir()
	s, err := codeLocation(dir, false, boltIndicis).Open()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	makeFile := func(path, id string) code.FileBatch {
		return code.FileBatch{Path: path, Symbols: []*code.Symbol{{ID: id, Name: "processEvent", Kind: "function"}}}
	}
	if err := s.IndexFiles([]code.FileBatch{makeFile("tools/example/demo.go", "a"), makeFile("core.go", "z")}); err != nil {
		t.Fatal(err)
	}
	check := func(opts code.SearchOptions, want string) {
		t.Helper()
		hits, e := s.SearchSymbols("processEvent", opts)
		if e != nil || len(hits) != 1 || hits[0].Symbol.FilePath != want {
			t.Fatalf("expected %s, got %v, %v", want, hits, e)
		}
		hits[0].Symbol.FilePath = "caller mutation"
	}
	opts := code.SearchOptions{Limit: 1}
	check(opts, "core.go")
	check(opts, "core.go")
	check(code.SearchOptions{Limit: 1, FilePath: "tools"}, "tools/example/demo.go")
	check(opts, "core.go")
	if err := s.IndexFiles([]code.FileBatch{{Path: "core.go", Removed: true}}); err != nil {
		t.Fatal(err)
	}
	check(opts, "tools/example/demo.go")
}

func TestIndicisBoltPairRecovery(t *testing.T) {
	for _, damage := range []string{"missing search", "wrong search", "missing primary"} {
		t.Run(damage, func(t *testing.T) {
			build := func(name string) CodeLocation {
				t.Helper()
				loc := codeLocation(t.TempDir(), false, boltIndicis)
				cs, err := loc.Open()
				if err != nil {
					t.Fatal(err)
				}
				// A count check and a lookup by ID would both accept the other store.
				if err = cs.AddSymbol(&code.Symbol{ID: "same", Name: name, FilePath: "main.go", Kind: "function"}); err != nil {
					t.Fatal(err)
				}
				if err = cs.Close(); err != nil {
					t.Fatal(err)
				}
				return loc
			}
			loc := build("original")
			want := 1
			if damage == "missing primary" {
				if err := os.Remove(loc.Index); err != nil {
					t.Fatal(err)
				}
				want = 0
			} else {
				if err := os.RemoveAll(loc.Search); err != nil {
					t.Fatal(err)
				}
				if damage == "wrong search" {
					if err := os.Rename(build("foreign").Search, loc.Search); err != nil {
						t.Fatal(err)
					}
				}
			}
			for i := 0; i < 2; i++ {
				cs, err := loc.Open()
				if err != nil {
					t.Fatal(err)
				}
				for query, count := range map[string]int{"original": want, "foreign": 0} {
					hits, err := cs.SearchSymbols(query, code.SearchOptions{})
					if err != nil || len(hits) != count {
						t.Fatalf("open %d query %q: %v, %v", i, query, hits, err)
					}
				}
				if err = cs.Close(); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
