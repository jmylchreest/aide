package store

import (
	"errors"
	"testing"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/code"
	bolt "go.etcd.io/bbolt"
)

func TestTransactionalCodeCounts(t *testing.T) {
	cs, done := setupTestCodeStore(t)
	defer done()
	check := func(n int) {
		t.Helper()
		st, err := cs.Stats()
		if err != nil || st.Symbols != n || st.References != n || st.Files != n {
			t.Fatalf("want %d of each, got %+v %v", n, st, err)
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	check(0)
	sym := &code.Symbol{ID: "s", Name: "hello", FilePath: "a.go"}
	ref := &code.Reference{ID: "r", SymbolName: "hello", FilePath: "a.go"}
	for range 2 {
		must(cs.IndexFileBatch("a.go", []*code.Symbol{sym}, []*code.Reference{ref}, time.Now(), 1))
		must(cs.AddSymbol(sym))
		must(cs.AddReference(ref))
		check(1)
	}
	abort := errors.New("rollback")
	if err := cs.db.Update(func(tx *bolt.Tx) error {
		if err := deleteCounted(tx.Bucket(BucketSymbols), []byte("s")); err != nil {
			return err
		}
		return abort
	}); !errors.Is(err, abort) {
		t.Fatal(err)
	}
	check(1)
	must(cs.db.Update(func(tx *bolt.Tx) error {
		for _, key := range [][]byte{BucketSymbols, BucketReferences, BucketFileIndex} {
			if err := tx.Bucket(key).SetSequence(0); err != nil {
				return err
			}
		}
		return migrateCodeV4(tx)
	}))
	check(1)
	must(cs.ClearFile("a.go"))
	must(cs.ClearFileReferences("a.go"))
	must(cs.ClearFile("a.go"))
	must(cs.ClearFileReferences("a.go"))
	check(0)
	must(cs.IndexFileBatch("a.go", []*code.Symbol{sym}, []*code.Reference{ref}, time.Now(), 1))
	must(cs.Clear())
	check(0)
}
