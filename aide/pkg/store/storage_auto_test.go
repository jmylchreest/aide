//go:build indicis_backend

package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/config"
	"github.com/jmylchreest/aide/aide/pkg/findings"
	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/survey"
	bolt "go.etcd.io/bbolt"
)

func migrationProject(t *testing.T) (string, string, string) {
	t.Helper()
	old := config.Get()
	t.Cleanup(func() { config.Set(old) })
	config.Set(&config.Config{})
	root := t.TempDir()
	db := filepath.Join(root, ".aide", "memory", "memory.db")
	if err := os.MkdirAll(filepath.Dir(db), 0700); err != nil {
		t.Fatal(err)
	}
	c, err := CheckoutInfo(db, root)
	if err != nil {
		t.Fatal(err)
	}
	return root, db, CheckoutDir(db, c)
}

func autoMigrateForTest(enabled bool) {
	cfg := *config.Get()
	cfg.Storage.AutoMigrate = enabled
	config.Set(&cfg)
}

func TestStorageAutoMigrationOnOpen(t *testing.T) {
	root, db, dir := migrationProject(t)
	for _, step := range []string{"legacy", "automatic", "persisted", "rollback"} {
		t.Run(step, func(t *testing.T) {
			want := "bleve"
			switch step {
			case "automatic":
				autoMigrateForTest(true)
				want = "indicis"
			case "persisted":
				autoMigrateForTest(false)
				want = "indicis"
			case "rollback":
				if _, e := MigrateStorage(t.Context(), db, root, []string{"memory", "survey", "findings"}, true); e != nil {
					t.Fatal(e)
				}
				autoMigrateForTest(true)
			}
			m, err := NewCombinedStore(db)
			if err != nil {
				t.Fatal(err)
			}
			defer m.Close()
			s, err := NewSurveyStore(filepath.Join(dir, "survey"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			f, err := NewFindingsStore(filepath.Join(dir, "findings"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			for _, idx := range []*domainSearch{m.search, s.domainSearch, f.domainSearch} {
				if idx.backend != want {
					t.Fatalf("%s uses %s, expected %s", idx.domain, idx.backend, want)
				}
				_, e := os.Stat(domainPath(filepath.Dir(idx.searchPath), idx.domain, "bleve"))
				if want == "indicis" && !os.IsNotExist(e) {
					t.Fatalf("%s retained old Bleve search after %s: %v", idx.domain, step, e)
				}
				if want == "bleve" && e != nil {
					t.Fatal(e)
				}
			}
			if step == "legacy" {
				if e := m.AddMemory(&memory.Memory{Content: "orchard", Category: memory.CategoryLearning}); e != nil {
					t.Fatal(e)
				}
				if e := m.AddMemory(&memory.Memory{Content: "orchard confidential", Category: memory.CategoryLearning, Tags: []string{"forget"}}); e != nil {
					t.Fatal(e)
				}
				if e := s.AddEntry(&survey.Entry{ID: "survey", Title: "orchard", Analyzer: "modules", Kind: "test", FilePath: "demo.go"}); e != nil {
					t.Fatal(e)
				}
				if e := f.AddFinding(&findings.Finding{Title: "orchard", ID: "manual", Severity: "high", FilePath: "demo.go"}); e != nil {
					t.Fatal(e)
				}
			}
			if hits, e := m.SearchMemoriesInCategory("orchard", 10, nil, "learning"); e != nil || len(hits) != 1 || hits[0].Memory.Content != "orchard" {
				t.Fatalf("memory %v %v", hits, e)
			}
			if hits, e := s.SearchEntries("orchard", survey.SearchOptions{FilePath: "demo.go", Analyzer: "modules"}); e != nil || len(hits) != 1 || hits[0].Entry.ID != "survey" {
				t.Fatalf("survey %v %v", hits, e)
			}
			if hits, e := f.SearchFindings("orchard", findings.SearchOptions{Severity: "high", FilePath: "demo.go"}); e != nil || len(hits) != 1 || hits[0].Finding.ID != "manual" {
				t.Fatalf("findings %v %v", hits, e)
			}
		})
	}
}

func TestStorageRejectsIncompleteSource(t *testing.T) {
	root, db, dir := migrationProject(t)
	fdir := filepath.Join(dir, "findings")
	f, err := NewFindingsStore(fdir)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.AddFinding(&findings.Finding{Title: "retained", ID: "manual"}); err != nil {
		t.Fatal(err)
	}
	if err = f.db.Update(func(tx *bolt.Tx) error { return tx.Bucket(BucketFindings).Put([]byte("damaged"), []byte("{")) }); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = MigrateStorage(t.Context(), db, root, []string{"findings"}, false); err == nil {
		t.Fatal("activated an incomplete source")
	}
	if _, e := os.Stat(profileFile(fdir, "findings")); !os.IsNotExist(e) {
		t.Fatalf("unexpected profile: %v", e)
	}
	if _, e := os.Stat(domainPath(fdir, "findings", "indicis")); !os.IsNotExist(e) {
		t.Fatalf("leaked partial search: %v", e)
	}
	autoMigrateForTest(true)
	f, err = NewFindingsStore(fdir)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if f.backend != "bleve" {
		t.Fatal("automatic migration activated incomplete search")
	}
	if got, e := f.GetFinding("manual"); e != nil || got.Title != "retained" {
		t.Fatalf("%v %v", got, e)
	}
	if e := f.db.View(func(tx *bolt.Tx) error {
		if string(tx.Bucket(BucketFindings).Get([]byte("damaged"))) != "{" {
			t.Fatal("damaged original lost")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}

func TestStorageMigrationRequiresOwnerAndRebuildsSearch(t *testing.T) {
	root, db, _ := migrationProject(t)
	m, err := NewCombinedStore(db)
	if err != nil {
		t.Fatal(err)
	}
	domains := []string{"memory"}
	if e := m.AddMemory(&memory.Memory{ID: "id", Content: "quartz"}); e != nil {
		t.Fatal(e)
	}
	if _, e := PlanStorage(db, root, domains, false); e != nil {
		t.Fatal(e)
	}
	if _, e := MigrateStorage(t.Context(), db, root, domains, false); !errors.Is(e, bolt.ErrTimeout) {
		t.Fatalf("expected active writer, got %v", e)
	}
	if e := m.Close(); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, e := MigrateStorage(ctx, db, root, domains, false); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if _, e := MigrateStorage(t.Context(), db, root, domains, false); e != nil {
		t.Fatal(e)
	}
	if _, e := MigrateStorage(t.Context(), db, root, domains, false); e != nil {
		t.Fatal(e)
	}
	m, err = NewCombinedStore(db)
	if err != nil {
		t.Fatal(err)
	}
	if e := m.UpdateMemory(&memory.Memory{ID: "id", Content: "velvet"}); e != nil {
		t.Fatal(e)
	}
	if e := m.Close(); e != nil {
		t.Fatal(e)
	}
	if _, e := MigrateStorage(t.Context(), db, root, domains, true); e != nil {
		t.Fatal(e)
	}
	m, err = NewCombinedStore(db)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if m.search.backend != "bleve" {
		t.Fatal("expected Bleve")
	}
	for text, n := range map[string]int{"quartz": 0, "velvet": 1} {
		if hits, e := m.SearchMemoriesUnfiltered(text, 10); e != nil || len(hits) != n {
			t.Fatalf("%s stale hits %v %v", text, hits, e)
		}
	}
}

func TestStorageUnsupportedSchemaIsNotMigrated(t *testing.T) {
	root, db, _ := migrationProject(t)
	m, e := NewCombinedStore(db)
	if e != nil {
		t.Fatal(e)
	}
	if e = m.Close(); e != nil {
		t.Fatal(e)
	}
	file := profileFile(filepath.Dir(db), "memory")
	raw := []byte(`{"version":1,"schema":100,"backend":"indicis","domain":"memory"}`)
	if e = os.WriteFile(file, raw, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = MigrateStorage(t.Context(), db, root, []string{"memory"}, false); e == nil {
		t.Fatal("downgraded future profile")
	}
	if got, e := os.ReadFile(file); e != nil || string(got) != string(raw) {
		t.Fatalf("changed future profile %s %v", got, e)
	}
}
