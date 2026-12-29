package handler

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/jmylchreest/aide/aide/pkg/config"
)

func TestCheckoutIndexedFollowsSelectedStore(t *testing.T) {
	old := config.Get()
	t.Cleanup(func() { config.Set(old) })
	config.Set(&config.Config{})
	t.Setenv("AIDE_CODE_EXPERIMENTAL_BACKEND", "")
	t.Setenv("AIDE_CODE_EXPERIMENTAL_COMPACT_REFS", "")
	dir := t.TempDir()
	write := func(name, data string) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if checkoutIndexed(dir) {
		t.Fatal("empty checkout reported indexed")
	}
	write("code/index.db", "legacy")
	if !checkoutIndexed(dir) {
		t.Fatal("legacy index was ignored")
	}
	write("code.storage.json", `{"domain":"code","version":1,"schema":99,"backend":"indicis"}`)
	if checkoutIndexed(dir) {
		t.Fatal("unknown profile fell back to a legacy index")
	}
	write("code.storage.json", `{"domain":"code","version":1,"schema":1,"backend":"indicis"}`)
	if checkoutIndexed(dir) {
		t.Fatal("retired Bolt store masked a missing packed index")
	}

	// Verified automatic migration removes the legacy code store.
	dir = t.TempDir()
	write("code.storage.json", `{"domain":"code","version":1,"schema":1,"backend":"indicis"}`)
	write("code-indicis-packed-v2/index.db/commit-1", "published")
	if !checkoutIndexed(dir) {
		t.Fatal("selected packed directory was ignored")
	}
	write("code-indicis-packed-v2/index.db.incomplete", "")
	if checkoutIndexed(dir) {
		t.Fatal("unfinished packed index reported indexed")
	}
	write("code.storage.json", `{"domain":"code","version":1,"schema":1,"backend":"bolt-indicis","compact":true}`)
	write("code-compact-v1-bolt-indicis-v1/index.db", "compact")
	if !checkoutIndexed(dir) {
		t.Fatal("selected compact profile was ignored")
	}
}
