package contextshare

import (
	"errors"
	"os"
	"path/filepath"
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
