package store

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/config"
	"github.com/jmylchreest/aide/aide/pkg/memory"
	bolt "go.etcd.io/bbolt"
)

func TestStorageMissingPrimaryStopsBeforeCreation(t *testing.T) {
	old := config.Get()
	t.Cleanup(func() { config.Set(old) })
	cfg := &config.Config{}
	cfg.Storage.AutoMigrate = true
	config.Set(cfg)
	for _, name := range []string{"memory", "findings", "survey"} {
		for _, fault := range []string{"missing", "empty", "missing bucket"} {
			t.Run(name+"/"+fault, func(t *testing.T) {
				dir := t.TempDir()
				path := filepath.Join(dir, name+".db")
				switch fault {
				case "empty":
					if err := os.WriteFile(path, nil, 0600); err != nil {
						t.Fatal(err)
					}
				case "missing bucket":
					db, err := bolt.Open(path, 0600, nil)
					if err != nil {
						t.Fatal(err)
					}
					if err = db.Close(); err != nil {
						t.Fatal(err)
					}
				}
				index := domainPath(dir, name, "indicis")
				if err := os.Mkdir(index, 0700); err != nil {
					t.Fatal(err)
				}
				file := filepath.Join(index, "block-sample")
				if err := os.WriteFile(file, []byte("protected"), 0600); err != nil {
					t.Fatal(err)
				}
				var e error
				switch name {
				case "memory":
					_, e = NewCombinedStore(path)
				case "findings":
					_, e = NewFindingsStore(dir)
				case "survey":
					_, e = NewSurveyStore(dir)
				}
				if e == nil {
					t.Fatal("opened missing source")
				}
				if got, err := os.ReadFile(file); err != nil || string(got) != "protected" {
					t.Fatalf("index changed: %s %v", got, err)
				}
				info, err := os.Stat(path)
				if fault == "missing" && !os.IsNotExist(err) || fault == "empty" && (err != nil || info.Size() != 0) {
					t.Fatalf("source initialized: %v %v", info, err)
				}
			})
		}
	}
}

func TestSearchAuditSurvivesOlderSameIDWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "memory.db")
	s, err := NewCombinedStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.AddMemory(&memory.Memory{ID: "old", Content: "quartz"}); err != nil {
		t.Fatal(err)
	}
	// Simulate an older writer that knows nothing about source revisions.
	if err = s.bolt.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(BucketMemories).Put([]byte("old"), []byte(`{"id":"old","content":"velvet"}`))
	}); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = NewCombinedStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for word, n := range map[string]int{"quartz": 0, "velvet": 1} {
		if got, err := s.SearchMemoriesUnfiltered(word, 5); err != nil || len(got) != n {
			t.Fatalf("search %q: %v %v", word, got, err)
		}
	}
}
