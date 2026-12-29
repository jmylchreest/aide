package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/gofrs/flock"
	"github.com/jmylchreest/aide/aide/pkg/code"
	"github.com/jmylchreest/aide/aide/pkg/config"
	bolt "go.etcd.io/bbolt"
)

func codeEnvOverride() bool {
	return os.Getenv("AIDE_CODE_EXPERIMENTAL_BACKEND") != "" || os.Getenv("AIDE_CODE_EXPERIMENTAL_COMPACT_REFS") != ""
}

func activeCodeLocation(dir string) (CodeLocation, error) {
	return configuredCodeLocation(dir, config.Get().Code)
}

func configuredCodeLocation(dir string, cfg config.CodeConfig) (CodeLocation, error) {
	p, err := readProfile(dir, "code")
	if err != nil {
		return CodeLocation{}, err
	}
	switch p.Previous {
	case "", "bleve", boltIndicis, packedIndicis:
	default:
		return CodeLocation{}, errors.New("unsupported previous code storage profile")
	}
	if p.Backend == packedIndicis && p.Compact || p.PreviousCompact && (p.Previous == packedIndicis || p.Previous == "") {
		return CodeLocation{}, errors.New("invalid compact code storage profile")
	}
	mode, compact := cfg.ExperimentalBackend, cfg.ExperimentalCompactRefs
	if mode == "" {
		mode = "bleve"
	}
	// A migration supersedes the setting it replaced. Temporary overrides
	// still select an isolated checkout without changing that choice.
	defaults := cfg.ExperimentalBackend == "" && !compact
	replaced := p.Previous == mode && p.PreviousCompact == compact
	if p.Backend != "" && !codeEnvOverride() && (defaults || replaced) {
		mode, compact = p.Backend, p.Compact
	}
	loc := codeLocation(dir, compact, mode)
	loc.profile = p
	return loc, nil
}

func codeMigrationTarget(dir, target string) (CodeLocation, error) {
	if target == packedIndicis {
		return codeLocation(dir, false, packedIndicis), nil
	}
	if target != "bleve" {
		return CodeLocation{}, fmt.Errorf("unknown code migration target %q", target)
	}
	src, err := activeCodeLocation(dir)
	if err != nil {
		return CodeLocation{}, err
	}
	if !src.IsPacked() {
		return src, nil
	}
	if p := src.profile; p.Backend == packedIndicis && p.Previous != "" && p.Previous != packedIndicis {
		return codeLocation(dir, p.PreviousCompact, p.Previous), nil
	}
	return codeLocation(dir, false, "bleve"), nil
}

// A shared lease protects independent owners of isolated code profiles.
// Only migration needs exclusive access, including during directory swaps.
func lockCodeProfile(dir string, exclusive bool) (func() error, error) {
	if err := requireLocalDir(dir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	lock := flock.New(filepath.Join(dir, "code.storage.lock"))
	try := lock.TryRLock
	if exclusive {
		try = lock.TryLock
	}
	ok, err := try()
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("checkout code store in use, stop its owner before migration: %s", dir)
	}
	return lock.Unlock, nil
}

func (loc CodeLocation) lockSelection(exclusive bool) (func() error, error) {
	release, err := lockCodeProfile(loc.checkout, exclusive)
	if err != nil {
		return nil, err
	}
	p, err := readProfile(loc.checkout, "code")
	if err != nil {
		return nil, errors.Join(err, release())
	}
	if p != loc.profile {
		return nil, errors.Join(errors.New("checkout storage profile changed, retry the open"), release())
	}
	return release, nil
}

func (loc CodeLocation) openCheckout() (*CodeStore, error) {
	auto := loc.auto && loc.profile.Backend == ""
	release, err := loc.lockSelection(auto)
	if err != nil {
		return nil, err
	}
	if auto {
		dir := loc.checkout
		dst := codeLocation(dir, false, packedIndicis)
		if err = migrateCodeLocked(context.Background(), dir, loc, dst); err == nil {
			loc = dst
		} else {
			if current, readErr := readProfile(dir, "code"); readErr != nil || current != loc.profile {
				return nil, errors.Join(err, readErr, release())
			}
			log.Printf("store: code automatic migration deferred: %v", err)
		}
	}
	s, err := loc.openStore()
	if err != nil {
		return nil, errors.Join(err, release())
	}
	s.releaseProfile = release
	return s, nil
}

func migrateCodeProfile(ctx context.Context, dir, target string) (err error) {
	if codeEnvOverride() {
		return errors.New("unset AIDE_CODE_EXPERIMENTAL_BACKEND and AIDE_CODE_EXPERIMENTAL_COMPACT_REFS before migrating code")
	}
	release, err := lockCodeProfile(dir, true)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, release()) }()
	src, err := activeCodeLocation(dir)
	if err != nil {
		return err
	}
	dst, err := codeMigrationTarget(dir, target)
	if err != nil {
		return err
	}
	return migrateCodeLocked(ctx, dir, src, dst)
}

func migrateCodeLocked(ctx context.Context, dir string, src, dst CodeLocation) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := dst.validate(); err != nil {
		return err
	}
	for _, loc := range []CodeLocation{src, dst} {
		if err := requireLocalDir(filepath.Dir(loc.Index)); err != nil {
			return err
		}
		if err := requireLocalDir(loc.Search); err != nil {
			return err
		}
	}
	p := storageProfile{Domain: "code", Version: 1, Schema: 1, Backend: dst.backend, Compact: dst.compact}
	if src.Index != dst.Index {
		p.Previous, p.PreviousCompact = src.backend, src.compact
	} else if src.profile.Backend == dst.backend && src.profile.Compact == dst.compact {
		p = src.profile
	}
	publish := func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if p == src.profile {
			return nil
		}
		return writeProfile(dir, p)
	}
	info, err := os.Lstat(src.Index)
	if os.IsNotExist(err) {
		// An empty first open is allowed. Existing search files or a pending
		// publication are evidence of a missing primary, not a new checkout.
		if files, e := os.ReadDir(src.Search); len(files) > 0 || (e != nil && !os.IsNotExist(e)) {
			return fmt.Errorf("missing code primary with existing search data at %s", src.Search)
		}
		if _, e := os.Lstat(src.Index + ".incomplete"); !os.IsNotExist(e) {
			return errors.New("unfinished code publication, reconcile before migration")
		}
		if _, e := os.Lstat(dst.Index); !os.IsNotExist(e) {
			return fmt.Errorf("missing source index, refusing to activate existing %s", dst.Index)
		}
		return publish()
	}
	if err != nil {
		return err
	}
	if err = src.validate(); err != nil {
		return err
	}
	if src.IsPacked() && !info.IsDir() || !src.IsPacked() && (!info.Mode().IsRegular() || info.Size() == 0) {
		return fmt.Errorf("invalid code source %s", src.Index)
	}
	if src.Index == dst.Index {
		s, err := src.openStore()
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, s.Close()) }()
		if err = s.CheckSearchIndex(); err != nil {
			return err
		}
		return publish()
	}
	// Earlier AIDE releases only lock the database itself. Keep that reader
	// open until the verified target and its profile have both been published.
	from, err := codeMigrationReader(src)
	if err != nil {
		if errors.Is(err, bolt.ErrTimeout) {
			return fmt.Errorf("cannot read code source %s, stop its owner before migration: %w", src.Index, err)
		}
		return err
	}
	err = installCodeProfile(ctx, dir, from, dst, publish)
	if err != nil || src.IsPacked() || !dst.IsPacked() {
		return errors.Join(err, from.Close())
	}
	// Rollback copies the latest packed rows. It never reads the old Bolt
	// snapshot. Only retire the pair that supplied this verified copy.
	if e := retireCodeSource(dir, src, info, from); e != nil {
		log.Printf("store: code migration published, cleanup incomplete for %s and %s: %v", src.Index, src.Search, e)
	}
	return nil
}

func installCodeProfile(ctx context.Context, dir string, from *CodeStore, dst CodeLocation, publish func() error) (err error) {
	staging, err := os.MkdirTemp(dir, ".aide-code-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	candidate := codeLocation(staging, dst.compact, dst.backend)
	if err = copyCodeProfile(ctx, from, candidate); err != nil {
		return err
	}
	// Recheck the inactive database just before replacement. An older owner
	// may have opened it while the candidate was being built.
	release, err := lockInactiveCode(dst)
	if err != nil {
		return fmt.Errorf("cannot replace code target %s, stop its owner before migration: %w", dst.Index, err)
	}
	if release != nil {
		if runtime.GOOS == "windows" {
			// Windows prevents directory swaps with a mapped Bolt file.
			if err = release(); err != nil {
				return err
			}
		} else {
			defer func() { err = errors.Join(err, release()) }()
		}
	}
	return installDerived(filepath.Dir(candidate.Index), filepath.Dir(dst.Index), publish)
}

func lockInactiveCode(loc CodeLocation) (func() error, error) {
	path := loc.Index
	if loc.IsPacked() {
		path += ".lock"
	}
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("expected regular file %s", path)
	}
	if loc.IsPacked() {
		lock := flock.New(path)
		ok, err := lock.TryRLock()
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, errors.New("packed store in use")
		}
		return lock.Unlock, nil
	}
	db, err := bolt.Open(path, 0600, &bolt.Options{ReadOnly: true, Timeout: 250 * time.Millisecond})
	if err != nil {
		return nil, err
	}
	return db.Close, nil
}

// Copy only the Bolt primary. Do not open the old search directory or
// upgrade the source schema during the build.
func codeMigrationReader(loc CodeLocation) (*CodeStore, error) {
	if loc.IsPacked() {
		return loc.openStore()
	}
	db, err := bolt.Open(loc.Index, 0600, &bolt.Options{ReadOnly: true, Timeout: 250 * time.Millisecond})
	if err != nil {
		return nil, err
	}
	v, err := GetCodeSchemaVersion(db)
	want := CodeSchemaVersion
	if loc.compact {
		want += compactSchemaBase
	}
	if err == nil && v != want {
		err = fmt.Errorf("code schema %d requires a compatible AIDE owner before migration (expected %d)", v, want)
	}
	if err == nil {
		err = db.View(func(tx *bolt.Tx) error {
			for _, b := range [][]byte{BucketSymbols, BucketFileIndex, BucketReferences, BucketReferencesByFile} {
				if tx.Bucket(b) == nil {
					return fmt.Errorf("missing code bucket %q", b)
				}
			}
			return nil
		})
	}
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return &CodeStore{db: db, compactRefs: loc.compact}, nil
}

func copyCodeProfile(ctx context.Context, from *CodeStore, candidate CodeLocation) error {
	to, err := candidate.openStore()
	if err != nil {
		return err
	}
	want, err := scanCodeProfile(ctx, from, to)
	if err = errors.Join(err, to.Close()); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	check, err := candidate.openStore()
	if err != nil {
		return err
	}
	got, err := scanCodeProfile(ctx, check, nil)
	if err = errors.Join(err, check.Close()); err != nil {
		return err
	}
	if !bytes.Equal(want, got) {
		return errors.New("code migration verification failed after reopen")
	}
	return nil
}

// Hash complete, ordered file batches on both passes. The catalog alone
// cannot establish that IDs, definitions and references survived a copy.
func scanCodeProfile(ctx context.Context, source, dest *CodeStore) ([]byte, error) {
	stats, err := source.Stats()
	if err != nil {
		return nil, err
	}
	paths, err := source.IndexedPaths()
	if err != nil {
		return nil, err
	}
	// Persist an explicit empty catalog. Otherwise rollback cannot distinguish
	// an intact empty index from a lost primary with an older profile on disk.
	if dest != nil && dest.PackedCode() && len(paths) == 0 {
		if err := dest.Clear(); err != nil {
			return nil, err
		}
	}
	var finish func() error
	if dest != nil {
		defer dest.LockIndex()()
		finish, err = dest.BeginChanges()
		if err != nil {
			return nil, err
		}
	}
	hash := sha256.New()
	encoder := json.NewEncoder(hash)
	var actual code.IndexStats
	var batch []code.FileBatch
	rows := 0
	for _, path := range paths {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		info, err := source.GetFileInfo(path)
		if err != nil {
			return nil, err
		}
		syms, err := source.GetFileSymbols(path)
		if err != nil {
			return nil, err
		}
		refs, err := source.fileReferenceCandidates(path, nil, true)
		if err != nil {
			return nil, err
		}
		if info.Path != path || len(info.SymbolIDs) != len(syms) {
			return nil, fmt.Errorf("invalid code catalog entry for %q", path)
		}
		for i, s := range syms {
			if s.ID == "" || s.ID != info.SymbolIDs[i] || s.FilePath != path {
				return nil, fmt.Errorf("detached symbol for %q", path)
			}
		}
		for _, r := range refs {
			if r.ID == "" || r.FilePath != path {
				return nil, fmt.Errorf("detached reference for %q", path)
			}
		}
		actual.Files++
		actual.Symbols += len(syms)
		actual.References += len(refs)
		f := code.FileBatch{Path: path, ModTime: info.ModTime, SizeBytes: info.SizeBytes, ContentHash: info.ContentHash, ParserFingerprint: info.ParserFingerprint}
		if len(syms) > 0 {
			f.Symbols = syms
		}
		if len(refs) > 0 {
			f.References = refs
		}
		if err = encoder.Encode(f); err != nil {
			return nil, err
		}
		if err = encoder.Encode(info.Tokens); err != nil {
			return nil, err
		}
		if dest != nil {
			batch = append(batch, f)
			rows += len(syms) + len(refs)
			if len(batch) >= 32 || rows >= 4096 {
				if err = dest.IndexFiles(batch); err != nil {
					return nil, err
				}
				batch, rows = nil, 0
			}
		}
	}
	if actual != *stats {
		return nil, fmt.Errorf("incomplete code scan, read %+v, expected %+v", actual, *stats)
	}
	if dest != nil {
		if err = dest.IndexFiles(batch); err != nil {
			return nil, err
		}
		if err = finish(); err != nil {
			return nil, err
		}
	}
	return hash.Sum(nil), ctx.Err()
}
