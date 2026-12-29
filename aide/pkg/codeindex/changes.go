package codeindex

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/jmylchreest/aide/aide/pkg/checkout"
	"github.com/jmylchreest/aide/aide/pkg/code"
	"github.com/jmylchreest/aide/aide/pkg/store"
)

// ApplyChanges reconciles the final state of a debounced set. A remove followed
// by a recreate is common during checkout and atomic saves. Never sweep paths
// outside the event set and changed ignore scopes or treat a read error as evidence of deletion.
func ApplyChanges(ctx context.Context, cs store.CodeIndexStore, parser *code.Parser, root string, paths []string) (result Result, err error) {
	if len(paths) == 0 {
		return
	}
	if owner, ok := cs.(interface{ LockIndex() func() }); ok {
		unlock := owner.LockIndex()
		defer unlock()
	}
	paths, ignore, err := expandRules(ctx, cs, root, paths)
	if err != nil {
		return result, err
	}

	fingerprints := map[string]string{}
	// Amortize copy-on-write costs across small files without retaining an
	// entire checkout update in memory.
	writes := fileWrites{ctx: ctx, store: cs, result: &result, maxFiles: 1024}
	defer writes.finish(&err)
	paths = slices.Clone(paths)
	slices.Sort(paths)
	seen := make(map[string]bool, len(paths))
	var failures []error
	for _, path := range paths {
		if e := ctx.Err(); e != nil {
			return result, errors.Join(e, errors.Join(failures...))
		}
		abs, rel, e := checkout.SourcePath(root, path)
		if e != nil {
			failures = append(failures, e)
			continue
		}
		if seen[rel] || !code.SupportedFile(abs) {
			continue
		}
		seen[rel] = true
		info, e := os.Stat(abs)
		var f code.FileBatch
		switch {
		case errors.Is(e, os.ErrNotExist):
			f = code.FileBatch{Path: rel, Removed: true}
		case e != nil:
			failures = append(failures, e)
			continue
		case info.IsDir() || ignore.ShouldIgnoreFile(rel) || ignore.PrunedParent(rel):
			f = code.FileBatch{Path: rel, Removed: true}
		default:
			prepared, e := prepareFile(cs, parser, abs, rel, fingerprints, false, nil)
			if e != nil {
				failures = append(failures, fmt.Errorf("%s: %w", rel, e))
				continue
			}
			if prepared.unchanged {
				result.Skipped++
				continue
			}
			if prepared.batch == nil {
				continue
			}
			f = *prepared.batch
			f.ModTime = info.ModTime()
		}
		if e := writes.add(f); e != nil {
			return result, errors.Join(e, errors.Join(failures...))
		}
	}
	return result, errors.Join(writes.flush(), errors.Join(failures...))
}
