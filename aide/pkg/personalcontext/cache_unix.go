//go:build unix

package personalcontext

import (
	"io/fs"
	"os"
	"syscall"
)

const DiskCacheSupported = true

func CachePathAllowed(info fs.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && int(stat.Uid) == os.Geteuid() && info.Mode().Perm()&0o077 == 0
}

func protectCache(data []byte) ([]byte, error) { return data, nil }

func unprotectCache(data []byte) ([]byte, error) { return data, nil }
