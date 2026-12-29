//go:build indicis_backend

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/config"
	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/store"
)

func TestStorageApplyLegacyProject(t *testing.T) {
	_, root := newConfigProject(t)
	db := filepath.Join(root, legacyDBName)
	dir := filepath.Dir(db)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AIDE_PROJECT_ROOT", "")
	t.Setenv("AIDE_STORAGE_AUTO_MIGRATE", "1")
	defer config.Set(config.Get())
	config.Set(&config.Config{})
	open := func() *store.CombinedStore {
		t.Helper()
		s, err := store.NewCombinedStore(db)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	m := &memory.Memory{Category: memory.CategoryLearning, Content: "orchard"}
	s := open()
	if err := s.AddMemory(m); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	a := anchorInfo{Root: root, HasMarker: true}
	for _, step := range []struct{ action, want string }{{"migrate", "search.indicis-v1"}, {"rollback", "search.bleve"}} {
		var out bytes.Buffer
		if err := cmdStorage(a, []string{step.action, "--apply", "--domain=memory", "--json"}, &out); err != nil {
			t.Fatal(err)
		}
		var results []store.StoragePlan
		if err := json.Unmarshal(out.Bytes(), &results); err != nil || len(results) != 1 || results[0].Path != filepath.Join(dir, step.want) || results[0].Action != "ready" {
			t.Fatalf("%s result %s %v", step.action, out.String(), err)
		}
		s = open()
		hits, err := s.SearchMemories(m.Content, 5)
		if err != nil || len(hits) != 1 || hits[0].ID != m.ID {
			t.Fatalf("query on %s %v %v", step.want, hits, err)
		}
		if step.action == "migrate" {
			m.Content = "riverbank"
			if err = s.UpdateMemory(m); err != nil {
				t.Fatal(err)
			}
		} else if old, err := s.SearchMemories("orchard", 5); err != nil || len(old) > 0 {
			t.Fatalf("stale text returned after rollback %v %v", old, err)
		}
		if err = s.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, defaultDBName)); !os.IsNotExist(err) {
		t.Fatal("created an additional project database")
	}
	if _, err := os.Stat(filepath.Join(dir, "checkouts")); !os.IsNotExist(err) {
		t.Fatal("memory migration touched a checkout")
	}
}

func TestStorageStatusDoesNotActivate(t *testing.T) {
	db, root := newConfigProject(t)
	if err := os.MkdirAll(filepath.Dir(db), 0700); err != nil {
		t.Fatal(err)
	}
	defer config.Set(config.Get())
	cfg := &config.Config{}
	cfg.Storage.AutoMigrate = true
	config.Set(cfg)
	t.Setenv("AIDE_CODE_EXPERIMENTAL_BACKEND", "")
	t.Setenv("AIDE_CODE_EXPERIMENTAL_COMPACT_REFS", "")
	dir, err := analysisDir(db, root)
	if err != nil {
		t.Fatal(err)
	}
	var statusErr error
	got := captureStdout(t, func() { statusErr = cmdStatus(db, []string{"--json"}) })
	if statusErr != nil || !json.Valid([]byte(got)) {
		t.Fatalf("status: %v %q", statusErr, got)
	}
	if !config.Get().Storage.AutoMigrate {
		t.Fatal("status changed caller preference")
	}
	for _, p := range []string{"code.storage.json", "survey/survey.storage.json", "findings/findings.storage.json"} {
		if _, err := os.Stat(filepath.Join(dir, p)); !os.IsNotExist(err) {
			t.Fatalf("status triggered migration at %s: %v", p, err)
		}
	}
}
