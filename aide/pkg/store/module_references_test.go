package store

import (
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/code"
	bolt "go.etcd.io/bbolt"
)

func TestModuleReferencesMixedGenerations(t *testing.T) {
	cs, done := setupTestCodeStore(t)
	defer done()
	for _, ref := range []*code.Reference{
		{ID: "1", FilePath: "a", Kind: "import", SymbolName: "α"},
		{ID: "2", FilePath: "a", Kind: "call", SymbolName: "α"},
		{ID: "3", FilePath: "a", Kind: "import", SymbolName: "legacy"},
		{ID: "4", FilePath: "aa", Kind: "call", SymbolName: "neighbor"},
	} {
		if err := cs.AddReference(ref); err != nil {
			t.Fatal(err)
		}
	}
	if err := cs.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(BucketReferencesByFile).Put(composeFileKey("a", "3"), []byte("legacy"))
	}); err != nil {
		t.Fatal(err)
	}
	got, err := cs.ModuleReferences("a")
	if err != nil || len(got) != 3 || got[0] != (ModuleReference{"α", true}) || got[1] != (ModuleReference{"α", false}) || got[2] != (ModuleReference{"legacy", true}) {
		t.Fatalf("%+v %v", got, err)
	}
	if err := cs.ClearFileReferences("a"); err != nil {
		t.Fatal(err)
	}
	if err := cs.db.View(func(tx *bolt.Tx) error {
		if n := tx.Bucket(BucketRefIndex).Stats().KeyN; n != 1 {
			t.Fatalf("stale reverse index: %d", n)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
