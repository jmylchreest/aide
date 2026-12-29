//go:build indicis_backend

package store

import (
	"slices"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/code"
)

func TestPackedSurveyProjections(t *testing.T) {
	open, cs := packedFixture(t)
	defer func() { cs.Close() }()
	type def struct{ name, path string }
	check := func(want []def, wantRefs []ModuleReference) {
		t.Helper()
		var got []def
		err := cs.VisitModuleDefinitions(func(name, path string) {
			got = append(got, def{name, path})
		})
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("definitions %+v, want %+v, error %v", got, want, err)
		}
		refs, err := cs.ModuleReferences("a.go")
		if err != nil || !slices.Equal(refs, wantRefs) {
			t.Fatalf("references %+v, want %+v, error %v", refs, wantRefs, err)
		}
	}
	initial := []def{{"BeforeChange", "file.go"}, {"Stationary", "file.go"}}
	check(initial, nil)
	batch := packedBatch("Another", 6)
	batch[0].Path = "a.go"
	batch[0].References = []*code.Reference{
		{SymbolName: "β", Kind: "import", Line: 1},
		{SymbolName: "β", Kind: "call", Line: 7},
		{SymbolName: "Another", Kind: "type_ref", Line: 8},
	}
	densityPublish(t, cs, append(batch, code.FileBatch{Path: "empty.go"}))
	want := append([]def{{"Another", "a.go"}, {"Stationary", "a.go"}}, initial...)
	refs := []ModuleReference{{"β", true}, {"β", false}, {"Another", false}}
	check(want, refs)
	if err := cs.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := open()
	if err != nil {
		t.Fatal(err)
	}
	cs = next
	check(want, refs)
	densityPublish(t, cs, []code.FileBatch{{Path: "a.go", Removed: true}})
	check(initial, nil)
}

func TestPackedSurveyRejectsIncompletePages(t *testing.T) {
	_, cs := packedFixture(t)
	defer cs.Close()
	info := cs.pages().files["file.go"]
	info.R++
	info.S++
	cs.pages().files["file.go"] = info
	if _, err := cs.ModuleReferences("file.go"); err == nil {
		t.Fatal("accepted short references page")
	}
	if err := cs.VisitModuleDefinitions(func(string, string) {}); err == nil {
		t.Fatal("accepted short symbols page")
	}
}
