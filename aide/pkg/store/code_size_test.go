package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCodeIndexSizeBolt(t *testing.T) {
	root := t.TempDir()
	for _, loc := range []CodeLocation{
		codeLocation(root, false, ""),
		codeLocation(root, true, ""),
		codeLocation(root, false, boltIndicis),
	} {
		if err := os.MkdirAll(filepath.Dir(loc.Index), 0700); err != nil {
			t.Fatal(err)
		}
		for _, path := range []string{loc.Index, loc.Index + ".keys-2"} {
			if err := os.WriteFile(path, []byte("bolt"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if got, err := loc.IndexSize(); err != nil || got != 4 {
			t.Errorf("%s size = %d, %v, want only the 4-byte Bolt file", loc.Index, got, err)
		}
	}
}

func TestCodeIndexSizePacked(t *testing.T) {
	loc := codeLocation(filepath.Join(t.TempDir(), "checkout[1]"), false, packedIndicis)
	write := func(path, contents string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(loc.Index+".keys-1", "old")
	write(loc.Index+".keys-1.sha", "oldsha")
	if _, err := loc.IndexSize(); !os.IsNotExist(err) {
		t.Fatalf("locator without a primary should report a missing index, got %v", err)
	}
	write(filepath.Join(loc.Index, "CURRENT"), "12")
	write(filepath.Join(loc.Index, "packs", "data"), "packed")
	write(loc.Index+".keys-12", "new")
	write(loc.Index+".keys-12.sha", "newsha")
	write(filepath.Join(loc.Search, "block"), "search")
	for _, suffix := range []string{".keys-12.tmp", ".keys-12.sha.tmp", ".keys-invalid", ".keys-012", ".keys-0", ".lock", ".incomplete"} {
		write(loc.Index+suffix, "unrelated")
	}
	if err := os.Symlink(filepath.Join(loc.Search, "block"), filepath.Join(loc.Index, "link")); err != nil {
		t.Logf("symlink case unavailable: %v", err)
	}
	const want = 2 + 6 + 2*(3+6)
	if got, err := loc.IndexSize(); err != nil || got != want {
		t.Fatalf("packed size = %d, %v, want %d bytes of data, locators and checksums", got, err, want)
	}
}
