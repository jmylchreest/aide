package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/gofrs/flock"
	"github.com/jmylchreest/aide/aide/pkg/config"
	"github.com/jmylchreest/aide/aide/pkg/findings"
	bolt "go.etcd.io/bbolt"
)

// FindingsDataPath reports the active record store. Indicis holds the
// records and postings in the same collection.
func FindingsDataPath(dir string) string {
	p, err := readProfile(dir, "findings")
	if err != nil {
		return ""
	}
	if p.Backend == "indicis" {
		return domainPath(dir, "findings", p.Backend)
	}
	return filepath.Join(dir, "findings.db")
}

func lockFindings(dir string) (func() error, error) {
	if err := requireLocalDir(dir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	lock := flock.New(filepath.Join(dir, "findings.storage.lock"))
	ok, err := lock.TryLock()
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("findings store in use, stop its owner first: %s", dir)
	}
	// Finish or unwind a prior interrupted switch before opening either
	// backend. Read-only status does not acquire this lease or alter files.
	if err := recoverFindings(dir); err != nil {
		return nil, errors.Join(err, lock.Unlock())
	}
	return lock.Unlock, nil
}

func openFindingsStore(cfg searchableStoreConfig[findings.Finding]) (ss *searchableStore[findings.Finding], err error) {
	release, err := lockFindings(cfg.Dir)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, release())
		} else {
			ss.release = release
		}
	}()
	p, err := readProfile(cfg.Dir, "findings")
	if err != nil {
		return nil, err
	}
	if p.Backend == "" && config.Get().Storage.AutoMigrate && hasIndicis {
		if e := migrateFindingsLocked(context.Background(), cfg.Dir, "indicis"); e != nil {
			log.Printf("store: findings automatic migration deferred: %v", e)
		}
		p, err = readProfile(cfg.Dir, "findings")
		if err != nil {
			return nil, err
		}
	}
	if p.Backend != "indicis" {
		return newSearchableStore(cfg)
	}
	idx, err := openPrimary(cfg.Dir)
	if err != nil {
		return nil, err
	}
	path := domainPath(cfg.Dir, "findings", "indicis")
	return &searchableStore[findings.Finding]{domainSearch: &domainSearch{domain: "findings", backend: "indicis", searchPath: path, idx: idx}, dbPath: path, cfg: cfg}, nil
}

// A directory where older owners expect a Bolt file stops them from
// creating a divergent store. Never initialize or repair a missing primary
// from an inactive snapshot that predates later edits.
const findingsGuard = "aide-indicis-v1"

func openPrimary(dir string) (primaryIndex, error) {
	if !hasIndicis {
		return nil, errors.New("findings use Indicis, use an indicis_backend build to open or roll back")
	}
	guard := filepath.Join(dir, "findings.db")
	if err := requireLocalDir(guard); err != nil {
		return nil, err
	}
	if info, err := os.Lstat(filepath.Join(guard, findingsGuard)); err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("missing Indicis findings guard, check migration state")
	}
	path := domainPath(dir, "findings", "indicis")
	if err := requireLocalDir(path); err != nil {
		return nil, err
	}
	files, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		if strings.HasPrefix(f.Name(), "commit-") && f.Type().IsRegular() {
			return openPrimaryAt(path)
		}
	}
	return nil, fmt.Errorf("no committed findings generation at %s, restore the current collection", path)
}

func openPrimaryAt(path string) (primaryIndex, error) {
	idx, err := openIndicisDomain(path, "findings")
	if err != nil {
		return nil, err
	}
	p, ok := idx.(primaryIndex)
	if !ok {
		_ = idx.Close()
		return nil, errors.New("Indicis build does not support primary records")
	}
	return p, nil
}

func visitPrimary(ctx context.Context, idx primaryIndex, visit func([]byte, []byte) error) error {
	ids, err := idx.SortedIDs(ctx)
	if err != nil {
		return err
	}
	for batch := range slices.Chunk(ids, projectionBatch) {
		if err := ctx.Err(); err != nil {
			return err
		}
		rows, err := idx.Lookup(batch)
		if err != nil {
			return err
		}
		if len(rows) != len(batch) {
			return errProjectionDrift
		}
		for i, raw := range rows {
			if _, err := projectedDocument("findings", batch[i], raw, true); err != nil {
				return err
			}
			if visit != nil {
				if err := visit([]byte(batch[i]), raw); err != nil {
					return err
				}
			}
		}
	}
	return ctx.Err()
}

// Change only the acceptance flag. A newer writer may have recorded extra
// evidence that this version of the typed finding cannot represent.
func (s *FindingsStoreImpl) setAccepted(f *findings.Finding) error {
	var fields map[string]json.RawMessage
	if s.nativeRows() {
		rows, err := s.idx.Lookup([]string{f.ID})
		if err != nil {
			return err
		}
		if len(rows) != 1 {
			return errProjectionDrift
		}
		if err = json.Unmarshal(rows[0], &fields); err != nil {
			return err
		}
	} else {
		if err := s.db.View(func(tx *bolt.Tx) error { return json.Unmarshal(tx.Bucket(s.rows).Get([]byte(f.ID)), &fields) }); err != nil {
			return err
		}
	}
	if fields == nil {
		return errProjectionDrift
	}
	fields["accepted"] = json.RawMessage("true")
	raw, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	if err = s.repairSearchLocked(); err != nil {
		return err
	}
	return s.writeLocked(f, raw)
}

func migrateFindings(ctx context.Context, dir, target string) (err error) {
	release, err := lockFindings(dir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, release()) }()
	return migrateFindingsLocked(ctx, dir, target)
}

func migrateFindingsLocked(ctx context.Context, dir, target string) (err error) {
	p, err := readProfile(dir, "findings")
	if err != nil {
		return err
	}
	if p.Backend == "indicis" {
		src, e := openPrimary(dir)
		if e != nil {
			return e
		}
		defer func() { err = errors.Join(err, src.Close()) }()
		if target == "indicis" {
			return visitPrimary(ctx, src, nil)
		}
		return restoreFindings(ctx, dir, src)
	}
	path := filepath.Join(dir, "findings.db")
	if target == "bleve" {
		return migrateDomain(ctx, path, "findings", target)
	}
	if _, err = protectSource(path, "findings"); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	fresh := os.IsNotExist(err)
	if !fresh && err != nil {
		return err
	}
	if !fresh && (!info.Mode().IsRegular() || info.Size() == 0) {
		return fmt.Errorf("invalid findings source %s", path)
	}
	var db *bolt.DB
	if !fresh {
		db, err = bolt.Open(path, 0600, &bolt.Options{ReadOnly: true, Timeout: 250 * time.Millisecond})
		if err != nil {
			return err
		}
		defer func() {
			if db != nil {
				err = errors.Join(err, db.Close())
			}
		}()
		version, e := GetFindingsSchemaVersion(db)
		if e != nil {
			return e
		}
		if version != FindingsSchemaVersion {
			return fmt.Errorf("unsupported findings schema %d", version)
		}
	}
	stage, err := os.MkdirTemp(dir, ".aide-rebuild-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	candidate := filepath.Join(stage, "collection")
	idx, err := openPrimaryAt(candidate)
	if err != nil {
		return err
	}
	s, _ := searchSource(db, "findings")
	s.backend = "indicis"
	if !fresh {
		err = s.scan(ctx, idx, true, true)
	}
	if err = errors.Join(err, idx.Close()); err != nil {
		return err
	}
	idx, err = openPrimaryAt(candidate)
	if err != nil {
		return err
	}
	if !fresh {
		err = s.scan(ctx, idx, false, true)
	}
	if err == nil {
		err = visitPrimary(ctx, idx, nil)
	}
	if err = errors.Join(err, idx.Close()); err != nil {
		return err
	}
	guard := filepath.Join(stage, "guard")
	if err = os.Mkdir(guard, 0700); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(guard, findingsGuard), []byte("Use aide storage rollback to restore Bolt.\n"), 0600); err != nil {
		return err
	}
	if err = syncStorageDir(guard); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return installDerived(candidate, domainPath(dir, "findings", "indicis"), func() error {
		// Windows cannot rename a mapped Bolt file. The checkout lease still
		// excludes all profile-aware owners until the switch is complete.
		if db != nil && runtime.GOOS == "windows" {
			e := db.Close()
			db = nil
			if e != nil {
				return e
			}
		}
		return switchFindings(ctx, dir, guard, "indicis", fresh)
	})
}

// Rollback is an export of the latest native generation. The original
// Bolt snapshot may contain resolved reviews or omit new acceptances.
func restoreFindings(ctx context.Context, dir string, primary primaryIndex) (err error) {
	stage, err := os.MkdirTemp(dir, ".aide-rebuild-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	candidate := filepath.Join(stage, "findings.db")
	db, err := bolt.Open(candidate, 0600, nil)
	if err != nil {
		return err
	}
	err = db.Update(func(tx *bolt.Tx) error {
		if _, e := tx.CreateBucket(BucketFindingsMeta); e != nil {
			return e
		}
		b, e := tx.CreateBucket(BucketFindings)
		if e != nil {
			return e
		}
		return visitPrimary(ctx, primary, b.Put)
	})
	if err == nil {
		err = RunFindingsMigrations(db)
	}
	if err = errors.Join(err, db.Close()); err != nil {
		return err
	}
	db, err = bolt.Open(candidate, 0600, nil)
	if err != nil {
		return err
	}
	s, _ := searchSource(db, "findings")
	s.backend = "indicis"
	err = s.scan(ctx, primary, false, true)
	if err == nil {
		s.backend = "bleve"
		s.searchPath = domainPath(stage, "findings", "bleve")
		err = s.rebuild(ctx, false)
	}
	if s.idx != nil {
		err = errors.Join(err, s.idx.Close())
	}
	if err = errors.Join(err, db.Close()); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return installDerived(s.searchPath, domainPath(dir, "findings", "bleve"), func() error {
		return switchFindings(ctx, dir, candidate, "bleve", false)
	})
}

// Keep the last Bolt source outside staging. A failed rename or profile
// write must leave the source recoverable even if restoration itself fails.
func switchFindings(ctx context.Context, dir, candidate, target string, fresh bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	path := filepath.Join(dir, "findings.db")
	var prior string
	if !fresh {
		backup := filepath.Join(dir, findingsTransfer)
		if err := os.Mkdir(backup, 0700); err != nil {
			return err
		}
		prior = filepath.Join(backup, "findings.db")
		if err := os.Rename(path, prior); err != nil {
			_ = os.Remove(backup)
			return err
		}
	}
	restore := func(e error) error {
		if prior != "" {
			e = errors.Join(e, os.Rename(prior, path))
			_ = os.Remove(filepath.Dir(prior))
		}
		return e
	}
	if prior != "" {
		if err := syncStorageDir(filepath.Dir(prior)); err != nil {
			return restore(err)
		}
	}
	if err := os.Rename(candidate, path); err != nil {
		return restore(err)
	}
	err := syncStorageDir(dir)
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		err = writeProfile(dir, storageProfile{Version: 1, Domain: "findings", Backend: target, Schema: 1})
	}
	if err != nil {
		if e := os.Rename(path, candidate); e != nil {
			return errors.Join(err, e)
		}
		return restore(err)
	}
	if prior != "" {
		if err := retireFindings(prior); err != nil {
			// The profile has already committed. Never undo the active collection
			// because finalizing a backup failed. The next owner retries this step.
			log.Printf("store: finalize prior findings storage: %v", err)
		}
	}
	return nil
}

const findingsTransfer = ".aide-findings-transfer-v1"

// The file type identifies the previous owner. A regular file plus
// an Indicis profile means the transfer committed. Only the fixed transfer
// path participates in recovery, never the offline snapshots.
func recoverFindings(dir string) error {
	transfer := filepath.Join(dir, findingsTransfer)
	if info, e := os.Lstat(transfer); os.IsNotExist(e) {
		return nil
	} else if e != nil {
		return e
	} else if !info.IsDir() {
		return fmt.Errorf("invalid findings transfer directory: %s", transfer)
	}
	prior := filepath.Join(transfer, "findings.db")
	before, err := os.Lstat(prior)
	if os.IsNotExist(err) {
		return os.Remove(transfer)
	}
	if err != nil {
		return err
	}
	validate := func(path string, info os.FileInfo) error {
		if info.IsDir() {
			if flag, e := os.Lstat(filepath.Join(path, findingsGuard)); e == nil && flag.Mode().IsRegular() {
				return nil
			}
		} else if info.Mode().IsRegular() && info.Size() > 0 {
			return nil
		}
		return fmt.Errorf("unrecognized findings state at %s", path)
	}
	if err = validate(prior, before); err != nil {
		return err
	}
	p, err := readProfile(dir, "findings")
	if err != nil {
		return err
	}
	if before.IsDir() && p.Backend == "" {
		return errors.New("interrupted findings rollback has lost its source profile")
	}
	path := filepath.Join(dir, "findings.db")
	now, err := os.Lstat(path)
	if err == nil {
		if err = validate(path, now); err != nil {
			return err
		}
		if now.IsDir() == before.IsDir() {
			return errors.New("conflicting findings stores, preserve both before recovery")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if before.IsDir() != (p.Backend == "indicis") {
		if now == nil {
			return errors.New("missing findings target after profile publication")
		}
		return retireFindings(prior)
	}
	// The profile never changed. Preserve the unfinished export separately
	// and return its predecessor to the canonical location.
	if now != nil {
		backup, e := os.MkdirTemp(dir, ".aide-retired-")
		if e != nil {
			return e
		}
		if e = os.Rename(path, filepath.Join(backup, "interrupted")); e != nil {
			return e
		}
	}
	if err = os.Rename(prior, path); err != nil {
		return err
	}
	if err = os.Remove(transfer); err != nil {
		return err
	}
	return syncStorageDir(dir)
}

func retireFindings(prior string) error {
	info, err := os.Lstat(prior)
	if err != nil {
		return err
	}
	transfer := filepath.Dir(prior)
	// Detach the whole guard before removing the marker. A crash during
	// cleanup must never leave an unrecognizable transfer in the live path.
	backup, err := os.MkdirTemp(filepath.Dir(transfer), ".aide-retired-")
	if err != nil {
		return err
	}
	dest := filepath.Join(backup, "findings.db")
	if err = os.Rename(prior, dest); err != nil {
		return err
	}
	if err = syncStorageDir(backup); err != nil {
		return err
	}
	if info.IsDir() {
		_ = os.Remove(filepath.Join(dest, findingsGuard))
		_ = os.Remove(dest)
		_ = os.Remove(backup)
	}
	return os.Remove(transfer)
}
