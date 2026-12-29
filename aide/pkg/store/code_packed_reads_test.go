//go:build indicis_backend

package store

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/code"
)

func packedReadID(n int) string { return fmt.Sprintf("%026d", n) }

func packedReadBatch() []code.FileBatch {
	// File order, declaration order and public ID order are all different.
	when := time.Unix(123, 456).UTC()
	ref := func(n int, name, kind string) *code.Reference {
		return &code.Reference{ID: packedReadID(n), SymbolName: name, Kind: kind,
			Line: n, Column: 4, Context: "use " + name, Language: "go", CreatedAt: when}
	}
	return []code.FileBatch{
		{Path: "src/a.go", ModTime: when, SizeBytes: 200, ContentHash: "hash", ParserFingerprint: "parser",
			Symbols: []*code.Symbol{
				{ID: packedReadID(3), Name: "Work", Kind: code.KindFunction, StartLine: 1, BodyStartLine: 2, EndLine: 9, Language: "go", CreatedAt: when},
				{ID: packedReadID(2), Name: "Inner", Kind: code.KindVariable, StartLine: 3, EndLine: 4, Language: "go", CreatedAt: when},
			},
			References: []*code.Reference{
				ref(17, "Work", code.RefKindCall), ref(14, "Queue", code.RefKindTypeRef),
				ref(12, "Work", code.RefKindImport), ref(13, "External", code.RefKindCall),
			}},
		{Path: "src/z.go", ModTime: when, Symbols: []*code.Symbol{
			{ID: packedReadID(1), Name: "Queue", Kind: code.KindType, StartLine: 1, EndLine: 8, Language: "go", CreatedAt: when},
		}, References: []*code.Reference{
			ref(15, "Queue", code.RefKindTypeRef), ref(16, "Work", code.RefKindCall), ref(11, "Work", code.RefKindCall),
		}},
		{Path: "empty.go", ModTime: when},
	}
}

func TestPackedReadParity(t *testing.T) {
	bolt, cleanup := setupTestCodeStore(t)
	defer cleanup()
	packed := openTestPacked(t, t.TempDir())
	defer packed.Close()
	for _, s := range []*CodeStore{bolt, packed} {
		if err := s.IndexFiles(packedReadBatch()); err != nil {
			t.Fatal(err)
		}
	}

	compare := func(label string, read func(*CodeStore) (any, error)) {
		t.Helper()
		want, err := read(bolt)
		if err != nil {
			t.Fatalf("Bolt %s: %v", label, err)
		}
		got, err := read(packed)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: packed %+v, Bolt %+v, err %v", label, got, want, err)
		}
	}
	compare("symbol", func(s *CodeStore) (any, error) { return s.GetSymbol(packedReadID(2)) })
	compare("reference", func(s *CodeStore) (any, error) { return s.GetReference(packedReadID(15)) })
	compare("file", func(s *CodeStore) (any, error) { return s.GetFileInfo("src/a.go") })
	compare("declarations", func(s *CodeStore) (any, error) { return s.GetFileSymbols("src/a.go") })
	compare("narrowest", func(s *CodeStore) (any, error) { return s.GetContainingSymbol("src/a.go", 3) })
	compare("empty", func(s *CodeStore) (any, error) { return s.GetFileSymbols("empty.go") })
	compare("file references", func(s *CodeStore) (any, error) { return s.GetFileReferences("src/a.go") })
	compare("seed", func(s *CodeStore) (any, error) { return s.SeedFile("src/a.go", "hash", "parser") })
	compare("source after seed", func(s *CodeStore) (any, error) { return s.GetFileReferences("src/a.go") })
	for _, names := range [][]string{nil, {}, {"Wo", "ork"}, {"work"}, {""}} {
		compare(fmt.Sprintf("candidates %#v", names), func(s *CodeStore) (any, error) {
			return s.FileReferenceCandidates("src/a.go", names)
		})
	}
	for _, query := range []code.ReferenceSearchOptions{
		{SymbolName: "Work", Limit: 2},
		{SymbolName: "Work", Kind: code.RefKindCall, FilePath: "rc/z.", Limit: 1},
		{SymbolName: "Work", Kind: code.RefKindImport},
		{SymbolName: "Wor"}, {SymbolName: "work"}, {SymbolName: "Queue", FilePath: "missing"},
	} {
		compare(fmt.Sprintf("search %+v", query), func(s *CodeStore) (any, error) {
			return s.SearchReferences(query)
		})
	}
	for _, limit := range []int{-1, 0, 1, 2} {
		compare(fmt.Sprintf("symbols %d", limit), func(s *CodeStore) (any, error) { return s.ListAllSymbols(limit) })
		compare(fmt.Sprintf("references %d", limit), func(s *CodeStore) (any, error) { return s.ListAllReferences(limit) })
		compare(fmt.Sprintf("top %d", limit), func(s *CodeStore) (any, error) { return s.TopReferencedSymbols(limit, "") })
	}
	compare("filtered top", func(s *CodeStore) (any, error) { return s.TopReferencedSymbols(1, code.KindType) })

	got, err := packed.ListAllFileInfo()
	if err != nil {
		t.Fatal(err)
	}
	want, err := bolt.ListAllFileInfo()
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range want {
		file.SymbolIDs = nil
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("packed catalog should return ordered metadata without expanding symbol IDs")
	}
}

func TestPackedMissingReads(t *testing.T) {
	s := openTestPacked(t, t.TempDir())
	defer s.Close()
	if err := s.IndexFiles(packedReadBatch()); err != nil {
		t.Fatal(err)
	}
	for name, read := range map[string]func() (any, error){
		"symbol":       func() (any, error) { return s.GetSymbol(packedReadID(40)) },
		"reference":    func() (any, error) { return s.GetReference(packedReadID(40)) },
		"file":         func() (any, error) { return s.GetFileInfo("missing") },
		"file symbols": func() (any, error) { return s.GetFileSymbols("missing") },
		"empty hash":   func() (any, error) { return s.SeedFile("src/a.go", "", "parser") },
		"stale hash":   func() (any, error) { return s.SeedFile("src/a.go", "other", "parser") },
		"stale parser": func() (any, error) { return s.SeedFile("src/a.go", "hash", "other") },
	} {
		if _, err := read(); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: expected ErrNotFound, got %v", name, err)
		}
	}
	if refs, err := s.GetFileReferences("missing"); err != nil || len(refs) != 0 {
		t.Fatalf("missing file returned %d references, err %v", len(refs), err)
	}
}

func TestPackedReadLimits(t *testing.T) {
	s := openTestPacked(t, t.TempDir())
	defer s.Close()
	f := code.FileBatch{Path: "x.go"}
	for i := 1001; i > 0; i-- {
		f.Symbols = append(f.Symbols, &code.Symbol{ID: packedReadID(i), Name: fmt.Sprintf("Work%d", i), Kind: code.KindFunction, StartLine: i, EndLine: i})
		f.References = append(f.References, &code.Reference{ID: packedReadID(2000 + i), SymbolName: "Call", Kind: code.RefKindCall, Line: i})
	}
	if err := s.IndexFiles([]code.FileBatch{f}); err != nil {
		t.Fatal(err)
	}
	syms, err := s.ListAllSymbols(0)
	if err != nil || len(syms) != 1000 || syms[0].StartLine != 1 || syms[999].StartLine != 1000 {
		t.Fatalf("default symbol window returned %d entries, err %v", len(syms), err)
	}
	refs, err := s.ListAllReferences(0)
	if err != nil || len(refs) != 1000 || refs[0].Line != 1 || refs[999].Line != 1000 {
		t.Fatalf("default reference window returned %d entries, err %v", len(refs), err)
	}
	refs, err = s.SearchReferences(code.ReferenceSearchOptions{SymbolName: "Call"})
	if err != nil || len(refs) != 100 || refs[0].Line != 1 || refs[99].Line != 100 {
		t.Fatalf("default name search returned %d entries, err %v", len(refs), err)
	}
}
