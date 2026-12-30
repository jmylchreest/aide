//go:build indicis_backend

package store

import (
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// copyBenchmarkSnapshot never opens a database in the supplied snapshot.
// Require an offline main-checkout copy. Do not follow a live worktree pointer.
func copyBenchmarkSnapshot(t testing.TB, domain string) string {
	t.Helper()
	root := os.Getenv("AIDE_BENCH_SNAPSHOT")
	if root == "" {
		t.Skip("set AIDE_BENCH_SNAPSHOT to a private, offline project copy")
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	marker := filepath.Join(".git", "aide-checkout-id")
	info, err := dir.Lstat(marker)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 64 {
		t.Fatal("missing or invalid checkout marker")
	}
	data, err := dir.ReadFile(marker)
	if err != nil {
		t.Fatal(err)
	}
	id := strings.TrimSpace(string(data))
	if b, e := hex.DecodeString(id); e != nil || len(b) != 16 {
		t.Fatal("invalid checkout ID")
	}
	mem := ".aide/memory"
	base := filepath.ToSlash(filepath.Join(mem, "checkouts", id))
	switch domain {
	case "memory":
		base = mem
	case "findings", "survey":
		base += "/" + domain
	case "code":
	default:
		t.Fatal("unsupported snapshot domain")
	}
	dst := t.TempDir()
	entries, err := fs.ReadDir(dir.FS(), base)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if strings.Contains(name, "sync-conflict") || strings.HasPrefix(name, ".aide-") {
			continue
		}
		switch domain {
		case "memory":
			if name != "store.db" && name != "memory.db" && name != "memory.storage.json" && !strings.HasPrefix(name, "search.") {
				continue
			}
		case "code":
			if name != "code" && name != "code.storage.json" && !strings.HasPrefix(name, "code-") {
				continue
			}
		}
		src := base + "/" + name
		if err = fs.WalkDir(dir.FS(), src, func(path string, e fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !e.IsDir() && !e.Type().IsRegular() {
				return fs.ErrInvalid
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		dest := filepath.Join(dst, name)
		if entry.IsDir() {
			tree, err := fs.Sub(dir.FS(), src)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.CopyFS(dest, tree); err != nil {
				t.Fatal(err)
			}
		} else {
			if err = copyBenchmarkFile(dir, src, dest); err != nil {
				t.Fatal(err)
			}
		}
	}
	return dst
}

func copyBenchmarkFile(root *os.Root, src, dest string) error {
	in, err := root.Open(filepath.FromSlash(src))
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = out.ReadFrom(in)
	return errors.Join(err, out.Close())
}
