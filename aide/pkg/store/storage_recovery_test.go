package store

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/config"
	"github.com/jmylchreest/aide/aide/pkg/findings"
)

func TestRecoverInterruptedFindingsSwitch(t *testing.T) {
	for _, tc := range []struct {
		name, profile                string
		rollback, swapped, committed bool
	}{
		{"during migration", "", false, false, false},
		{"before migration publication", "", false, true, false},
		{"after migration publication", "indicis", false, true, true},
		{"during rollback", "indicis", true, false, false},
		{"before rollback publication", "indicis", true, true, false},
		{"after rollback publication", "bleve", true, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			put := func(path string, native bool, payload string) {
				if native {
					must(os.Mkdir(path, 0700))
					path = filepath.Join(path, recordGuard)
				}
				must(os.WriteFile(path, []byte(payload), 0600))
			}
			prior := filepath.Join(dir, findingRecords.transferDir(), "findings.db")
			must(os.Mkdir(filepath.Dir(prior), 0700))
			put(prior, tc.rollback, "source")
			path := filepath.Join(dir, "findings.db")
			if tc.swapped {
				put(path, !tc.rollback, "target")
			}
			if tc.profile != "" {
				must(writeProfile(dir, storageProfile{Version: 1, Domain: "findings", Schema: 1, Backend: tc.profile}))
			}
			for range 2 {
				release, err := findingRecords.lock(dir)
				must(err)
				must(release())
			}
			want := "source"
			if tc.committed {
				want = "target"
			}
			if tc.profile == "indicis" {
				path = filepath.Join(path, recordGuard)
			}
			b, err := os.ReadFile(path)
			must(err)
			if string(b) != want {
				t.Fatalf("wrong owner %q, expected %q", b, want)
			}
			if _, err := os.Stat(filepath.Dir(prior)); !os.IsNotExist(err) {
				t.Fatalf("transfer not finalized: %v", err)
			}
		})
	}
}

func TestRetireDerivedOnlyAfterPublication(t *testing.T) {
	prev := config.Get()
	t.Cleanup(func() { config.Set(prev) })
	config.Set(&config.Config{})
	dir := t.TempDir()
	s, err := NewFindingsStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.AddFinding(&findings.Finding{ID: "review", Title: "retire sensitive text"}); err != nil {
		t.Fatal(err)
	}
	if err = s.Clear(); err != nil {
		t.Fatal(err)
	}
	backups := func() []string {
		entries, e := filepath.Glob(filepath.Join(dir, ".aide-retired-*"))
		if e != nil {
			t.Fatal(e)
		}
		return entries
	}
	if copies := backups(); len(copies) != 0 {
		t.Fatalf("cleared search retained: %v", copies)
	}
	// An unexpected file disables deletion, even on a managed index.
	if err = os.WriteFile(filepath.Join(s.searchPath, "notes"), []byte("user file"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = s.rebuild(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	copies := backups()
	if len(copies) != 1 {
		t.Fatalf("unrecognized files not protected: %v", copies)
	}
	raw, err := os.ReadFile(filepath.Join(copies[0], filepath.Base(s.searchPath), "notes"))
	if err != nil || string(raw) != "user file" {
		t.Fatalf("unexpected file lost: %q, %v", raw, err)
	}
}

func TestFailedFindingsSwitchRestoresOriginal(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "findings.db")
	if err := os.WriteFile(path, []byte("source"), 0600); err != nil {
		t.Fatal(err)
	}
	candidate := filepath.Join(dir, "candidate")
	if err := os.Mkdir(candidate, 0700); err != nil {
		t.Fatal(err)
	}
	// Block the last rename after both record paths have been switched.
	if err := os.Mkdir(profileFile(dir, "findings"), 0700); err != nil {
		t.Fatal(err)
	}
	source, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := findingRecords.switchRecords(t.Context(), dir, candidate, "indicis", source); err == nil {
		t.Fatal("published over a directory")
	}
	raw, err := os.ReadFile(path)
	if err != nil || string(raw) != "source" {
		t.Fatalf("lost original after failed switch: %v %q", err, raw)
	}
}
