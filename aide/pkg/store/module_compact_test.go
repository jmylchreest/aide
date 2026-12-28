package store

import (
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/code"
	bolt "go.etcd.io/bbolt"
)

// Compact indexes written before the module projection stored untagged names.
func TestModuleReferencesUntaggedCompact(t *testing.T) {
	s, err := checkoutCode(t.TempDir(), true).Open()
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.AddReference(&code.Reference{ID: "r", FilePath: "a.go", SymbolName: "fmt", Kind: "import"}); err != nil {
		t.Fatal(err)
	}
	if err = s.db.Update(func(tx *bolt.Tx) error {
		return tx.Bucket(BucketReferencesByFile).Put(composeFileKey("a.go", "r"), []byte("fmt"))
	}); err != nil {
		t.Fatal(err)
	}
	got, err := s.ModuleReferences("a.go")
	if err != nil || len(got) != 1 || got[0] != (ModuleReference{Name: "fmt", Import: true}) {
		t.Fatalf("legacy compact projection: %+v, %v", got, err)
	}
	if err = s.db.Update(func(tx *bolt.Tx) error { return tx.Bucket(BucketReferences).Put([]byte("r"), []byte{compactReference}) }); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ModuleReferences("a.go"); err == nil {
		t.Fatal("damaged compact row silently omitted")
	}
}
