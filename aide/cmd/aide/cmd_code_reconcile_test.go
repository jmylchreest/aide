package main

import (
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/code"
	"github.com/jmylchreest/aide/aide/pkg/store"
)

// Simulate a waiting watcher at the exact boundary between reading file
// membership and classifying symbols. An unlocked sweep would delete the
// replacement symbol because only the old ID appears in its membership list.
type reconcileStore struct {
	*store.CodeStore
	gate                               sync.Mutex
	listed                             bool
	checks                             int
	failPublish, failRefs, failCleanup error
}

func (s *reconcileStore) LockIndex() func() {
	s.gate.Lock()
	return s.gate.Unlock
}

func (s *reconcileStore) ListAllFileInfo() ([]*code.FileInfo, error) {
	infos, err := s.CodeStore.ListAllFileInfo()
	s.listed = true
	if err == nil && s.gate.TryLock() {
		defer s.gate.Unlock()
		err = s.IndexFiles([]code.FileBatch{{Path: "file.go", Symbols: []*code.Symbol{{Name: "Replacement", Kind: code.KindFunction}}}})
	}
	return infos, err
}

func (s *reconcileStore) BeginChanges() (func() error, error) {
	return func() error { return s.failPublish }, nil
}

func (s *reconcileStore) ListAllReferences(limit int) ([]*code.Reference, error) {
	if s.failRefs != nil {
		return nil, s.failRefs
	}
	return s.CodeStore.ListAllReferences(limit)
}

func (s *reconcileStore) CheckSearchIndex() error {
	if s.gate.TryLock() {
		s.gate.Unlock()
		return errors.New("checked a potentially unpublished reader outside the checkout lock")
	}
	s.checks++
	if s.checks > 1 && s.failCleanup != nil {
		return s.failCleanup
	}
	return s.CodeStore.CheckSearchIndex()
}

func reconcileFixture(t *testing.T) (*Indexer, *reconcileStore) {
	t.Helper()
	m, cs, root := retrievalFixture(t)
	if err := os.WriteFile(filepath.Join(root, "file.go"), []byte("package p\nfunc Current(){}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	s := &reconcileStore{CodeStore: cs}
	idx := NewIndexerFromStore(s, m.grammarLoader, root)
	t.Cleanup(func() { _ = idx.Close() })
	return idx, s
}

func TestReconcileProtectsMembershipAndOrphanSweep(t *testing.T) {
	idx, s := reconcileFixture(t)
	res, err := idx.Reconcile()
	if err != nil || !s.listed || res.Removed != 0 {
		t.Fatalf("unexpected sweep %+v, listed %v, error %v", res, s.listed, err)
	}
	syms, err := s.GetFileSymbols("file.go")
	if err != nil || len(syms) != 1 || syms[0].Name != "Current" {
		t.Fatalf("stale cleanup changed current symbols %v, %v", syms, err)
	}
}

func TestReconcileReturnsPublicationFailure(t *testing.T) {
	idx, s := reconcileFixture(t)
	s.failPublish = errors.New("publication failed")
	res, err := idx.Reconcile()
	if !errors.Is(err, s.failPublish) || s.listed || res.Errors != 1 {
		t.Fatalf("result %+v, listed %v, error %v", res, s.listed, err)
	}
}

func TestReconcileChecksOrphanPublicationAndReadErrors(t *testing.T) {
	idx, s := reconcileFixture(t)
	orphan := &code.Symbol{Name: "Orphan", Kind: code.KindFunction, FilePath: "missing.go"}
	if err := s.AddSymbol(orphan); err != nil {
		t.Fatal(err)
	}
	s.failRefs = errors.New("reference list failed")
	if _, err := idx.Reconcile(); !errors.Is(err, s.failRefs) {
		t.Fatalf("expected failed reference list, got %v", err)
	}
	if _, err := s.GetSymbol(orphan.ID); err != nil {
		t.Fatalf("partial sweep deleted an orphan: %v", err)
	}
	s.failRefs = nil
	s.checks = 0
	s.failCleanup = errors.New("cleanup publication failed")
	res, err := idx.Reconcile()
	if !errors.Is(err, s.failCleanup) || res.Removed != 1 || s.checks != 2 {
		t.Fatalf("expected failed cleanup publication, result %+v, checks %d, error %v", res, s.checks, err)
	}
}

func TestCodeReconcileWithoutDaemonUsesLinkedCheckout(t *testing.T) {
	root := t.TempDir()
	wt := newLinkedCheckout(t, root)
	t.Chdir(wt)
	dir := filepath.Join(root, ".aide", "memory")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{filepath.Join(root, "main.go"), filepath.Join(wt, "linked.go")} {
		if err := os.WriteFile(file, []byte("package p\nfunc Here(){}\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	db := filepath.Join(dir, "memory.db")
	if err := cmdCodeReconcile(db); err != nil {
		t.Fatal(err)
	}
	loc, err := getCodeLocation(db)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := loc.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	paths, err := cs.IndexedPaths()
	if err != nil || len(paths) != 1 || paths[0] != "linked.go" {
		t.Fatalf("indexed wrong source tree %v, %v", paths, err)
	}
}
