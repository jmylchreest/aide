package personalcontext

import (
	"errors"
	"io/fs"
	"slices"
	"unsafe"

	"golang.org/x/sys/windows"
)

const DiskCacheSupported = true

// Windows permission bits do not represent a file's ACL. DPAPI protects the
// snapshot itself using the current user's logon credentials and verifies it
// before the helper trusts any file contents.
func CachePathAllowed(fs.FileInfo) bool { return true }

func protectCache(data []byte) ([]byte, error) {
	in := windows.DataBlob{Size: uint32(len(data)), Data: unsafe.SliceData(data)}
	var out windows.DataBlob
	if err := windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	return takeCacheBlob(out)
}

func unprotectCache(data []byte) ([]byte, error) {
	in := windows.DataBlob{Size: uint32(len(data)), Data: unsafe.SliceData(data)}
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	return takeCacheBlob(out)
}

func takeCacheBlob(blob windows.DataBlob) ([]byte, error) {
	if blob.Data == nil {
		return nil, errors.New("Windows returned an empty cache blob")
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(blob.Data)))
	return slices.Clone(unsafe.Slice(blob.Data, blob.Size)), nil
}
