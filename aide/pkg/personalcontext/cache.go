package personalcontext

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
)

func OpenCache(home, name string) *os.Root {
	if !DiskCacheSupported {
		return nil
	}
	path := filepath.Join(home, name)
	if err := os.Mkdir(path, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || !CachePathAllowed(info) {
		return nil
	}
	dir, err := os.OpenRoot(path)
	if err != nil {
		return nil
	}
	opened, err := dir.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		dir.Close()
		return nil
	}
	return dir
}

// ReadCache opens a complete, size-limited private cache entry.
func ReadCache(dir *os.Root, name string) ([]byte, error) {
	info, err := dir.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || !CachePathAllowed(info) {
		return nil, errors.New("cache entry is not private")
	}
	f, err := dir.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxResponse+4097))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxResponse+4096 {
		return nil, errors.New("cache entry is too large")
	}
	return unprotectCache(data)
}

// WriteCache publishes a complete replacement. A read-only or unavailable
// cache is treated as a cache miss by callers.
func WriteCache(dir *os.Root, name string, data []byte) {
	protected, err := protectCache(data)
	if err != nil {
		return
	}
	var suffix [16]byte
	rand.Read(suffix[:])
	tmp := "snapshot-" + hex.EncodeToString(suffix[:])
	f, err := dir.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return
	}
	defer dir.Remove(tmp)
	_, writeErr := f.Write(protected)
	closeErr := f.Close()
	if writeErr == nil && closeErr == nil {
		_ = dir.Rename(tmp, name)
	}
}
