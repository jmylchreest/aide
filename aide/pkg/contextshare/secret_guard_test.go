package contextshare

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/secrets"
)

type unsafeSource struct {
	Source
	record *memory.Memory
}

func (s unsafeSource) ListMemories(memory.SearchOptions) ([]*memory.Memory, error) {
	return []*memory.Memory{s.record}, nil
}

func TestShareSecretGuard(t *testing.T) {
	db := newTestStore(t)
	m := &memory.Memory{ID: "01ARZ3NDEKTSV4RRFFQ69G5FAV", Category: memory.CategoryLearning, Content: "password=" + "blue-otter-42", CreatedAt: time.Now()}
	root := t.TempDir()
	var rejection *secrets.RejectionError
	_, err := Export(unsafeSource{db, m}, db, root, ExportOptions{Memories: true, MemoryFilter: matchAll})
	if !errors.As(err, &rejection) {
		t.Fatalf("expected export rejection: %v", err)
	}
	path := MemoryPath(root, m.ID)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("unexpected unsafe file")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, MarshalMemory(m), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = Import(db, db, root, ImportOptions{Force: true, Memories: true, MemoryFilter: matchAll})
	if !errors.As(err, &rejection) {
		t.Fatalf("expected import rejection: %v", err)
	}
}

type legacyTombstones struct {
	TombstoneAccess
	marker *memory.Tombstone
}

func (l legacyTombstones) ListTombstones() ([]*memory.Tombstone, error) {
	return []*memory.Tombstone{l.marker}, nil
}

func TestTombstoneSecretGuard(t *testing.T) {
	db := newTestStore(t)
	root := t.TempDir()
	marker := &memory.Tombstone{Kind: memory.TombstoneKindDecisionTopic, ID: "password=ottercanary42", DeletedAt: time.Now()}
	var rejected *secrets.RejectionError
	check := func(err error) {
		t.Helper()
		if !errors.As(err, &rejected) || strings.Contains(err.Error(), "ottercanary42") {
			t.Fatal("expected safe rejection")
		}
	}
	_, err := Export(db, legacyTombstones{db, marker}, root, ExportOptions{Decisions: true})
	check(err)
	dir := filepath.Join(root, tombstonesDir)
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatal("wrote unsafe marker")
	}
	if err := os.WriteFile(filepath.Join(dir, "legacy.md"), MarshalTombstone(marker), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = Import(db, db, root, ImportOptions{Force: true, Decisions: true})
	check(err)
	_, err = Export(db, db, root, ExportOptions{Decisions: true})
	check(err)
	all, err := db.ListTombstones()
	if err != nil || len(all) != 0 {
		t.Fatal("unsafe tombstone persisted")
	}
}
