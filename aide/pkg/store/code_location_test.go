package store

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/code"
	"github.com/jmylchreest/aide/aide/pkg/config"
	"github.com/jmylchreest/aide/aide/pkg/doctor"
	bolt "go.etcd.io/bbolt"
)

func TestDoctorIndexUsesResolvedProfile(t *testing.T) {
	root := t.TempDir()
	db := filepath.Join(root, ".aide", "memory", "memory.db")
	c, err := CheckoutInfo(db, root)
	if err != nil {
		t.Fatal(err)
	}
	dir := CheckoutDir(db, c)
	regular := filepath.Join(dir, "code", "index.db")
	if err := os.MkdirAll(filepath.Dir(regular), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(regular, []byte("present"), 0600); err != nil {
		t.Fatal(err)
	}

	// Doctor runs before the project config is installed globally.
	prior := config.Get()
	t.Cleanup(func() { config.Set(prior) })
	config.Set(&config.Config{})
	cfg := &config.Config{}
	cfg.Code.StoreEnabled = true
	in := doctor.Inputs{"config": {Evidence: cfg}}
	for _, check := range DoctorChecks(db, root) {
		if check.ID != "index" {
			continue
		}
		if got := check.Run(t.Context(), in); got.Level != doctor.OK || got.Fields["path"] != regular {
			t.Fatalf("regular index: %+v", got)
		}
		cfg.Code.ExperimentalCompactRefs = true
		compact := filepath.Join(dir, "code-compact-v1", "index.db")
		if got := check.Run(t.Context(), in); got.Level != doctor.Warning || got.Fields["path"] != compact {
			t.Fatalf("missing compact index: %+v", got)
		}
		return
	}
	t.Fatal("missing index check")
}

func TestCodeProfileIsolation(t *testing.T) {
	root := t.TempDir()
	prior := config.Get()
	t.Cleanup(func() { config.Set(prior) })
	choose := func(enabled bool) CodeLocation {
		cfg := &config.Config{}
		cfg.Code.ExperimentalCompactRefs = enabled
		config.Set(cfg)
		return CheckoutCode(root)
	}
	original := choose(false)
	experiment := choose(true)
	if original.Index != filepath.Join(root, "code", "index.db") || original.Search != filepath.Join(root, "code", "search.bleve") || original.Index == experiment.Index || original.Search == experiment.Search {
		t.Fatal("profiles overlap or default paths changed")
	}
	run := func(loc CodeLocation, name string, create bool) {
		t.Helper()
		s, err := loc.Open()
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
		}()
		if create {
			err = s.IndexFiles([]code.FileBatch{{Path: "a.go", Symbols: []*code.Symbol{{Name: name, Kind: "function", Language: "go"}}, References: []*code.Reference{{ID: "same", SymbolName: name, Kind: "call"}}}})
			if err != nil {
				t.Fatal(err)
			}
		}
		version, err := GetCodeSchemaVersion(s.db)
		if err != nil || (!loc.compact && version != CodeSchemaVersion) || (loc.compact && version != compactSchemaBase+CodeSchemaVersion) {
			t.Fatalf("version %d: %v", version, err)
		}
		err = s.db.View(func(tx *bolt.Tx) error {
			data := tx.Bucket(BucketReferences).Get([]byte("same"))
			if len(data) == 0 || json.Valid(data) == loc.compact {
				t.Fatalf("wrong encoding %q", data)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		ref, err := s.GetReference("same")
		if err != nil || ref.SymbolName != name {
			t.Fatalf("wrong reference %v %v", ref, err)
		}
		results, err := s.SearchSymbols(name, code.SearchOptions{})
		if err != nil || len(results) != 1 || results[0].Symbol.Name != name {
			t.Fatalf("wrong search result %v %v", results, err)
		}
	}
	run(original, "alpha", true)
	read := func() []byte {
		data, err := os.ReadFile(original.Index)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	before := read()
	run(experiment, "bravo", true)
	run(experiment, "bravo", false)
	if !bytes.Equal(before, read()) {
		t.Fatal("experimental writes modified original Bolt database")
	}
	run(choose(false), "alpha", false)
	run(choose(true), "bravo", false)
}
