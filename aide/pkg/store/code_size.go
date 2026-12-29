package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// IndexSize reports the logical bytes of the primary code store. Status
// accounts for the derived search index separately.
func (loc CodeLocation) IndexSize() (int64, error) {
	if !loc.IsPacked() {
		info, err := os.Stat(loc.Index)
		if err != nil {
			return 0, err
		}
		return info.Size(), nil
	}

	var total int64
	add := func(entry os.DirEntry) error {
		if !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if os.IsNotExist(err) {
			return nil // A previous generation was collected during the walk.
		}
		if err != nil {
			return err
		}
		total += info.Size()
		return nil
	}
	err := filepath.WalkDir(loc.Index, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			if path != loc.Index && os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if path == loc.Index && !entry.IsDir() {
			return fmt.Errorf("expected packed code directory at %s", path)
		}
		return add(entry)
	})
	if err != nil {
		return 0, err
	}

	// Packed locators and their checksums sit alongside the primary.
	// Include all generations still on disk, excluding staging and lock files.
	entries, err := os.ReadDir(filepath.Dir(loc.Index))
	if err != nil {
		return 0, err
	}
	prefix := filepath.Base(loc.Index) + ".keys-"
	for _, entry := range entries {
		name, ok := strings.CutPrefix(entry.Name(), prefix)
		if !ok {
			continue
		}
		number := strings.TrimSuffix(name, ".sha")
		gen, err := strconv.ParseUint(number, 10, 64)
		if err != nil || gen == 0 || strconv.FormatUint(gen, 10) != number {
			continue
		}
		if err := add(entry); err != nil {
			return 0, err
		}
	}
	return total, nil
}
