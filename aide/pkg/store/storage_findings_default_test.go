//go:build !indicis_backend

package store

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/findings"
)

func TestUntaggedBuildRefusesIndicisFindingsPrimary(t *testing.T) {
	for _, state := range []string{"absent", "stale Bolt"} {
		t.Run(state, func(t *testing.T) {
			root := t.TempDir()
			db := filepath.Join(root, ".aide", "memory", "memory.db")
			c, err := CheckoutInfo(db, root)
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(CheckoutDir(db, c), "findings")
			if state == "stale Bolt" {
				old, err := NewFindingsStore(dir)
				if err != nil {
					t.Fatal(err)
				}
				if err = old.AddFinding(&findings.Finding{ID: "obsolete", Title: "snapshot"}); err != nil {
					t.Error(err)
				}
				if err = old.Close(); err != nil {
					t.Fatal(err)
				}
			}
			primary := domainPath(dir, "findings", "indicis")
			if err := os.MkdirAll(primary, 0700); err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(primary, "block-sample")
			if err := os.WriteFile(marker, []byte("protected"), 0600); err != nil {
				t.Fatal(err)
			}
			p := storageProfile{Version: 1, Schema: 1, Domain: "findings", Backend: "indicis"}
			if err := writeProfile(dir, p); err != nil {
				t.Fatal(err)
			}
			if fs, err := NewFindingsStore(dir); err == nil {
				fs.Close()
				t.Fatal("opened a Bolt fallback under an Indicis primary profile")
			}
			if _, err := MigrateStorage(t.Context(), db, root, []string{"findings"}, true); err == nil {
				t.Fatal("allowed rollback without a reader for the active primary")
			}
			if got, err := readProfile(dir, "findings"); err != nil || got != p {
				t.Fatalf("profile changed: %+v %v", got, err)
			}
			if data, err := os.ReadFile(marker); err != nil || string(data) != "protected" {
				t.Fatalf("native primary changed: %q %v", data, err)
			}
			if state == "absent" {
				if _, err := os.Lstat(filepath.Join(dir, "findings.db")); !os.IsNotExist(err) {
					t.Fatalf("created a Bolt database: %v", err)
				}
			}
		})
	}
}
