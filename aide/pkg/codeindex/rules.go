package codeindex

import (
	"context"
	"os"
	"path/filepath"

	"github.com/jmylchreest/aide/aide/pkg/aideignore"
	"github.com/jmylchreest/aide/aide/pkg/checkout"
	"github.com/jmylchreest/aide/aide/pkg/code"
	"github.com/jmylchreest/aide/aide/pkg/store"
)

// A rule change may hide existing rows or reveal files without an event of
// their own. Expand only affected subtrees, before making any store changes.
func expandRules(ctx context.Context, cs store.CodeIndexStore, root string, paths []string) ([]string, *aideignore.Matcher, error) {
	dirs := map[string]bool{}
	for _, p := range paths {
		if aideignore.IsIgnoreFile(p) {
			_, rel, e := checkout.SourcePath(root, p)
			if e != nil {
				return nil, nil, e
			}
			dirs[filepath.Dir(rel)] = true
		}
	}
	if len(dirs) > 0 {
		aideignore.InvalidateGitignoreCache()
	}
	m, e := aideignore.New(root)
	if e != nil || len(dirs) == 0 {
		return paths, m, e
	}
	for d := range dirs {
		for parent := filepath.Dir(d); parent != d; parent = filepath.Dir(parent) {
			if dirs[parent] {
				delete(dirs, d)
				break
			}
			if parent == "." {
				break
			}
		}
	}
	out := append([]string(nil), paths...)
	for d := range dirs {
		dir := filepath.Join(root, d)
		if m.PrunedParent(d) {
			continue
		}
		e = filepath.WalkDir(dir, func(p string, entry os.DirEntry, err error) error {
			if err != nil {
				if p == dir && os.IsNotExist(err) {
					return nil
				}
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			rel, err := filepath.Rel(root, p)
			if err != nil {
				return err
			}
			if entry.IsDir() {
				if m.ShouldIgnoreDir(rel) {
					return filepath.SkipDir
				}
				return nil
			}
			if code.SupportedFile(rel) && !m.ShouldIgnoreFile(rel) {
				out = append(out, rel)
			}
			return nil
		})
		if e != nil {
			return nil, nil, e
		}
	}
	keys, e := indexedPaths(cs)
	if e != nil {
		return nil, nil, e
	}
	for _, k := range keys {
		for d := filepath.Dir(k); ; d = filepath.Dir(d) {
			if dirs[d] {
				out = append(out, k)
				break
			}
			if d == filepath.Dir(d) {
				break
			}
		}
	}
	return out, m, nil
}

// Enumerate keys without decoding potentially millions of symbol IDs.
func indexedPaths(cs store.CodeIndexStore) ([]string, error) {
	if l, ok := cs.(interface{ IndexedPaths() ([]string, error) }); ok {
		return l.IndexedPaths()
	}
	infos, err := cs.ListAllFileInfo()
	if err != nil {
		return nil, err
	}
	keys := make([]string, len(infos))
	for i, info := range infos {
		keys[i] = info.Path
	}
	return keys, nil
}
