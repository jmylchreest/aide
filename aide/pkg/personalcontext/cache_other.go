//go:build !unix && !windows

package personalcontext

import "io/fs"

const DiskCacheSupported = false

func CachePathAllowed(fs.FileInfo) bool { return false }

func protectCache(data []byte) ([]byte, error) { return data, nil }

func unprotectCache(data []byte) ([]byte, error) { return data, nil }
