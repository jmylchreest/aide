// Package codeindex reconciles a checkout's generated index with its source.
package codeindex

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/jmylchreest/aide/aide/pkg/aideignore"
	"github.com/jmylchreest/aide/aide/pkg/anchor"
	"github.com/jmylchreest/aide/aide/pkg/checkout"
	"github.com/jmylchreest/aide/aide/pkg/code"
	"github.com/jmylchreest/aide/aide/pkg/store"
)

type Seed func(path, hash, parser string) (code.FileBatch, error)
type Result struct{ Indexed, Symbols, References, Skipped, Seeded, Removed int }
type Progress struct {
	Path    string
	Symbols int
	Skipped bool
}

// Run reads actual bytes before skipping or seeding. A full-root walk also drops
// deleted and newly ignored files. All paths and persisted keys are checkout-local.
func Run(ctx context.Context, cs store.CodeIndexStore, parser *code.Parser, root string, paths []string, force bool, seed Seed, progress func(Progress) error) (result Result, err error) {
	if owner, ok := cs.(interface{ LockIndex() func() }); ok {
		release := owner.LockIndex()
		defer release()
	}
	if len(paths) == 0 {
		paths = []string{"."}
	}
	ignore, err := aideignore.New(root)
	if err != nil {
		return result, err
	}
	skip := ignore.WalkFunc(root)
	writes := fileWrites{ctx: ctx, store: cs, result: &result, progress: progress, maxFiles: 32}
	defer writes.finish(&err)
	seen := map[string]bool{}
	full := false
	fingerprints := map[string]string{}
	for _, path := range paths {
		if !filepath.IsAbs(path) {
			path = filepath.Join(root, path)
		}
		path = filepath.Clean(path)
		_, requested, err := checkout.SourcePath(root, path)
		if err != nil {
			return result, err
		}
		err = filepath.Walk(path, func(abs string, info os.FileInfo, walkErr error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if walkErr != nil {
				return walkErr
			}
			if abs == path && requested == "." && info.IsDir() {
				full = true
			}
			if yes, dir := skip(abs, info); yes {
				if dir {
					return filepath.SkipDir
				}
				return nil
			}
			if info.IsDir() || !code.SupportedFile(abs) {
				return nil
			}
			if !anchor.Contains(anchor.RealPath(root), anchor.RealPath(abs)) {
				return fmt.Errorf("source symlink escapes checkout: %s", abs)
			}
			rel, err := filepath.Rel(root, abs)
			if err != nil {
				return err
			}
			if seen[rel] {
				return nil
			}
			seen[rel] = true
			prepared, err := prepareFile(cs, parser, abs, rel, fingerprints, force, seed)
			if err != nil {
				return err
			}
			if prepared.unchanged {
				result.Skipped++
				if progress != nil {
					return progress(Progress{Path: rel, Skipped: true})
				}
				return nil
			}
			if prepared.batch == nil {
				return nil
			}
			f := *prepared.batch
			if prepared.seeded {
				result.Seeded++
			}
			f.ModTime = info.ModTime()
			return writes.add(f)
		})
		if err != nil {
			return result, err
		}
	}
	if err := writes.flush(); err != nil {
		return result, err
	}
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	if full {
		keys, err := indexedPaths(cs)
		if err != nil {
			return result, err
		}
		for _, path := range keys {
			if !seen[path] {
				seen[path] = true
				if err := writes.add(code.FileBatch{Path: path, Removed: true}); err != nil {
					return result, err
				}
			}
		}
		return result, writes.flush()
	}
	return result, nil
}

// prepareFile either verifies the current bundle, seeds compatible records, or
// parses the same source bytes for symbols and references.
type preparedFile struct {
	batch     *code.FileBatch
	unchanged bool
	seeded    bool
}

func prepareFile(cs store.CodeIndexStore, parser *code.Parser, abs, rel string, fingerprints map[string]string, force bool, seed Seed) (preparedFile, error) {
	data, err := os.ReadFile(abs)
	if err != nil {
		return preparedFile{}, err
	}
	lang := code.DetectLanguage(abs, data)
	fingerprint := fingerprints[lang]
	if fingerprint == "" {
		fingerprint, err = parser.Fingerprint(lang)
		if err != nil {
			return preparedFile{}, nil
		}
		fingerprints[lang] = fingerprint
	}
	hash := code.ContentHash(data)
	if !force {
		if catalog, ok := cs.(interface {
			MatchesSource(string, string, string) bool
		}); ok {
			if catalog.MatchesSource(rel, hash, fingerprint) {
				return preparedFile{unchanged: true}, nil
			}
		} else if old, err := cs.GetFileInfo(rel); err == nil && old.ContentHash == hash && old.ParserFingerprint == fingerprint {
			return preparedFile{unchanged: true}, nil
		}
	}
	f := code.FileBatch{Path: rel, ContentHash: hash, ParserFingerprint: fingerprint, SizeBytes: int64(len(data))}
	if seed != nil && !force {
		if candidate, err := seed(rel, hash, fingerprint); err == nil && candidate.Path == rel && !candidate.Removed {
			candidate.SizeBytes = int64(len(data))
			return preparedFile{batch: &candidate, seeded: true}, nil
		}
	}
	f.Symbols, f.References, err = parser.ParseForIndex(data, lang, rel)
	if err != nil {
		return preparedFile{}, err
	}
	return preparedFile{batch: &f}, nil
}
