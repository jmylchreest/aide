package store

import (
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/code"
	bolt "go.etcd.io/bbolt"
)

func TestVisitModuleDefinitions(t *testing.T) {
	cs, done := setupTestCodeStore(t)
	defer done()
	for _, sym := range []*code.Symbol{
		{ID: "3", Name: "α", FilePath: "b.go", DocComment: "a long comment"},
		{ID: "1", Name: "α", FilePath: "a.go", Signature: "func α()"},
		{ID: "2", Name: "α", FilePath: "a.go", StartLine: 8},
		{ID: "4", Name: "β", FilePath: "a/quoted\"name.go"},
	} {
		if err := cs.AddSymbol(sym); err != nil {
			t.Fatal(err)
		}
	}
	want, err := cs.ListAllSymbols(-1)
	if err != nil {
		t.Fatal(err)
	}
	var got [][2]string
	if err := cs.VisitModuleDefinitions(func(name, path string) {
		got = append(got, [2]string{name, path})
	}); err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) || len(got) != 4 {
		t.Fatalf("visited %d definitions for %d symbols", len(got), len(want))
	}
	for i, sym := range want {
		if got[i] != [2]string{sym.Name, sym.FilePath} {
			t.Fatalf("definition %d got %q, want %q in %q", i, got[i], sym.Name, sym.FilePath)
		}
	}
	if err := cs.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(BucketSymbols).Put([]byte("5"), []byte("{"))
	}); err != nil {
		t.Fatal(err)
	}
	if err := cs.VisitModuleDefinitions(func(string, string) {}); err == nil {
		t.Fatal("silently accepted a malformed symbol record")
	}
}
