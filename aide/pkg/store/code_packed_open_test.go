//go:build indicis_backend

package store

import (
	"errors"
	"os"
	"slices"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/code"
)

func openTestPacked(t *testing.T, dir string) *CodeStore {
	t.Helper()
	cs, err := codeLocation(dir, false, packedIndicis).Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func TestPackedExclusiveOpenAndInterruptedPublication(t *testing.T) {
	dir := t.TempDir()
	loc := codeLocation(dir, false, packedIndicis)
	s, err := loc.Open()
	if err != nil {
		t.Fatal(err)
	}
	reject := func() {
		t.Helper()
		if other, err := loc.Open(); err == nil {
			_ = other.Close()
			t.Fatal("unexpectedly opened an unsafe packed pair")
		}
	}
	reject()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(loc.Index+".incomplete", nil, 0600); err != nil {
		t.Fatal(err)
	}
	reject()
	if err := os.Remove(loc.Index + ".incomplete"); err != nil {
		t.Fatal(err)
	}
	// Rejecting an unfinished publication must release the lock.
	openTestPacked(t, dir)
}

func TestPackedFileEdits(t *testing.T) {
	s := openTestPacked(t, t.TempDir())
	var notifications []string
	s.SetFileChangeHandler(func(path string) { notifications = append(notifications, path) })
	sym := &code.Symbol{Name: "First", Kind: "function", FilePath: "a.go"}
	if err := s.AddSymbol(sym); err != nil {
		t.Fatal(err)
	}
	if sym.ID == "" {
		t.Fatal("missing symbol id")
	}
	sym.Name = "Second"
	if err := s.AddSymbol(sym); err != nil {
		t.Fatal(err)
	}
	ref := &code.Reference{SymbolName: "Second", Kind: "call", Line: 4, FilePath: "a.go"}
	if err := s.AddReference(ref); err != nil {
		t.Fatal(err)
	}
	ref.Line = 10
	if err := s.AddReference(ref); err != nil {
		t.Fatal(err)
	}
	if err := s.SetFileInfo(&code.FileInfo{Path: "a.go", SizeBytes: 30, ContentHash: "source"}); err != nil {
		t.Fatal(err)
	}
	info, err := s.GetFileInfo("a.go")
	if err != nil || info.ContentHash != "source" || !slices.Equal(info.SymbolIDs, []string{sym.ID}) {
		t.Fatalf("file rows: %+v %v", info, err)
	}
	if got, err := s.GetReference(ref.ID); err != nil || got.Line != 10 {
		t.Fatalf("updated reference: %v %v", got, err)
	}
	for name, count := range map[string]int{"First": 0, "Second": 1} {
		if hits, err := s.SearchSymbols(name, code.SearchOptions{}); err != nil || len(hits) != count {
			t.Fatalf("search %q: %v %v", name, hits, err)
		}
	}
	if err := s.ClearFileReferences("a.go"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetReference(ref.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing reference: %v", err)
	}
	if err := s.DeleteSymbol(sym.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetSymbol(sym.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing symbol: %v", err)
	}
	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(notifications, []string{"a.go", "a.go", "a.go", "a.go", "a.go", "a.go", "a.go", ""}) {
		t.Fatalf("published changes: %v", notifications)
	}
}
