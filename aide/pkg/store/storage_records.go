package store

import (
	"context"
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
	bolt "go.etcd.io/bbolt"
)

// Findings and survey have the same publication and recovery protocol.
// Schema 1 survey profiles have a native digest index but still own Bolt
// records. Only schema 2 gives Indicis ownership of the full survey rows.
type recordLayout struct {
	domain       string
	nativeSchema int
	migrations   func() migrationConfig
}

var (
	findingRecords = recordLayout{"findings", 1, findingsMigrationConfig}
	surveyRecords  = recordLayout{"survey", surveyPrimarySchema, surveyMigrationConfig}
)

func (l recordLayout) native(p storageProfile) bool {
	return p.Domain == l.domain && p.Backend == "indicis" && p.Schema == l.nativeSchema
}
func (l recordLayout) database() string    { return l.domain + ".db" }
func (l recordLayout) transferDir() string { return ".aide-" + l.domain + "-transfer-v1" }

// FindingsDataPath locates the active records without opening them.
func FindingsDataPath(dir string) string { return findingRecords.dataPath(dir) }

// SurveyDataPath locates the active records, including search-only upgrades.
func SurveyDataPath(dir string) string { return surveyRecords.dataPath(dir) }

func (l recordLayout) dataPath(dir string) string {
	p, err := readProfile(dir, l.domain)
	if err != nil {
		return ""
	}
	if l.native(p) {
		return domainPath(dir, l.domain, p.Backend)
	}
	return filepath.Join(dir, l.database())
}

func (l recordLayout) lock(dir string) (func() error, error) {
	if err := requireLocalDir(dir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	lock := flock.New(filepath.Join(dir, l.domain+".storage.lock"))
	ok, err := lock.TryLock()
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("%s store in use, stop its owner first: %s", l.domain, dir)
	}
	// Finish or unwind a prior interrupted switch before opening either
	// backend. Read-only status does not acquire this lease or alter files.
	if err := l.recover(dir); err != nil {
		return nil, errors.Join(err, lock.Unlock())
	}
	return lock.Unlock, nil
}

func openRecordStore[T any](l recordLayout, cfg searchableStoreConfig[T]) (ss *searchableStore[T], err error) {
	release, err := l.lock(cfg.Dir)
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
	p, err := readProfile(cfg.Dir, l.domain)
	if err != nil {
		return nil, err
	}
	if (p.Backend == "" || p.surveySearchOnly()) && config.Get().Storage.AutoMigrate && hasIndicis {
		if e := l.migrateLocked(context.Background(), cfg.Dir, "indicis"); e != nil {
			log.Printf("store: %s automatic migration deferred: %v", l.domain, e)
		}
		p, err = readProfile(cfg.Dir, l.domain)
		if err != nil {
			return nil, err
		}
	}
	if !l.native(p) {
		return newSearchableStore(cfg)
	}
	idx, err := l.openPrimary(cfg.Dir)
	if err != nil {
		return nil, err
	}
	path := domainPath(cfg.Dir, l.domain, "indicis")
	return &searchableStore[T]{domainSearch: &domainSearch{domain: l.domain, backend: "indicis", searchPath: path, idx: idx}, dbPath: path, cfg: cfg}, nil
}

// A directory where older owners expect a Bolt file stops them from
// creating a divergent store. Never initialize or repair a missing primary
// from an inactive snapshot that predates later edits.
const recordGuard = "aide-indicis-v1"

func (l recordLayout) openPrimary(dir string) (primaryIndex, error) {
	path, err := l.checkPrimary(dir)
	if err != nil {
		return nil, err
	}
	return l.openPrimaryAt(path)
}

func (l recordLayout) checkPrimary(dir string) (string, error) {
	if !hasIndicis {
		return "", fmt.Errorf("%s records use Indicis, use an indicis_backend build to open or roll back", l.domain)
	}
	guard := filepath.Join(dir, l.database())
	if err := requireLocalDir(guard); err != nil {
		return "", err
	}
	if info, err := os.Lstat(filepath.Join(guard, recordGuard)); err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("missing Indicis %s guard, check migration state", l.domain)
	}
	path := domainPath(dir, l.domain, "indicis")
	if err := requireLocalDir(path); err != nil {
		return "", err
	}
	files, err := os.ReadDir(path)
	if err != nil {
		return "", err
	}
	for _, f := range files {
		if strings.HasPrefix(f.Name(), "commit-") && f.Type().IsRegular() {
			return path, nil
		}
	}
	return "", fmt.Errorf("no committed %s generation at %s, restore the current collection", l.domain, path)
}

func (l recordLayout) openPrimaryAt(path string) (primaryIndex, error) {
	idx, err := openIndicisDomain(path, l.domain)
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

func visitPrimary(ctx context.Context, domain string, idx primaryIndex, visit func([]byte, []byte) error) error {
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
			if _, err := projectedDocument(domain, batch[i], raw, true); err != nil {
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

func (l recordLayout) migrate(ctx context.Context, dir, target string) (err error) {
	release, err := l.lock(dir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, release()) }()
	return l.migrateLocked(ctx, dir, target)
}

func (l recordLayout) migrateLocked(ctx context.Context, dir, target string) (err error) {
	p, err := readProfile(dir, l.domain)
	if err != nil {
		return err
	}
	if l.native(p) {
		src, e := l.openPrimary(dir)
		if e != nil {
			return e
		}
		defer func() { err = errors.Join(err, src.Close()) }()
		if target == "indicis" {
			if err := visitPrimary(ctx, l.domain, src, nil); err != nil {
				return err
			}
			retireLegacySearch(dir, l.domain)
			return nil
		}
		return l.restore(ctx, dir, src)
	}
	path := filepath.Join(dir, l.database())
	if target == "bleve" {
		return migrateDomain(ctx, path, l.domain, target)
	}
	if _, err = protectSource(path, l.domain); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	fresh := os.IsNotExist(err)
	if !fresh && err != nil {
		return err
	}
	if !fresh && (!info.Mode().IsRegular() || info.Size() == 0) {
		return fmt.Errorf("invalid %s source %s", l.domain, path)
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
		cfg := l.migrations()
		version, e := getSchemaVersion(db, cfg.metaBucket, cfg.versionKey)
		if e != nil {
			return e
		}
		if l.domain == "survey" {
			if e = validateSurveyBuckets(db); e != nil {
				return e
			}
		}
		if version != cfg.target {
			return fmt.Errorf("unsupported %s schema %d", l.domain, version)
		}
	}
	stage, err := os.MkdirTemp(dir, ".aide-rebuild-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	candidate := filepath.Join(stage, "collection")
	idx, err := l.openPrimaryAt(candidate)
	if err != nil {
		return err
	}
	s, _ := searchSource(db, l.domain)
	s.backend = "indicis"
	if !fresh {
		err = s.scan(ctx, idx, scanMode{build: true, records: true})
	}
	if err = errors.Join(err, idx.Close()); err != nil {
		return err
	}
	idx, err = l.openPrimaryAt(candidate)
	if err != nil {
		return err
	}
	if !fresh {
		err = s.scan(ctx, idx, scanMode{records: true})
	}
	if err == nil {
		err = visitPrimary(ctx, l.domain, idx, nil)
	}
	if err = errors.Join(err, idx.Close()); err != nil {
		return err
	}
	guard := filepath.Join(stage, "guard")
	if err = os.Mkdir(guard, 0700); err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(guard, recordGuard), []byte("Use aide storage rollback to restore Bolt.\n"), 0600); err != nil {
		return err
	}
	if err = syncStorageDir(guard); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return installDerived(candidate, domainPath(dir, l.domain, "indicis"), func() error {
		// Windows cannot rename a mapped Bolt file. The checkout lease still
		// excludes all profile-aware owners until the switch is complete.
		if db != nil && runtime.GOOS == "windows" {
			e := db.Close()
			db = nil
			if e != nil {
				return e
			}
		}
		if e := l.switchRecords(ctx, dir, guard, "indicis", info); e != nil {
			return e
		}
		retireLegacySearch(dir, l.domain)
		return nil
	})
}

// Rollback exports the latest native generation. The original
// snapshot can contain stale detections or omit recently added entries.
func (l recordLayout) restore(ctx context.Context, dir string, primary primaryIndex) (err error) {
	stage, err := os.MkdirTemp(dir, ".aide-rebuild-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	candidate := filepath.Join(stage, l.database())
	db, err := bolt.Open(candidate, 0600, nil)
	if err != nil {
		return err
	}
	s, _ := searchSource(db, l.domain)
	err = db.Update(func(tx *bolt.Tx) error {
		if _, e := tx.CreateBucket(s.meta); e != nil {
			return e
		}
		b, e := tx.CreateBucket(s.rows)
		if e != nil {
			return e
		}
		return visitPrimary(ctx, l.domain, primary, b.Put)
	})
	if err == nil {
		// The survey migration backfills its exact analyzer/file index using the restored rows.
		err = runMigrations(db, l.migrations())
	}
	if err = errors.Join(err, db.Close()); err != nil {
		return err
	}
	db, err = bolt.Open(candidate, 0600, nil)
	if err != nil {
		return err
	}
	s.db = db
	s.backend = "indicis"
	err = s.scan(ctx, primary, scanMode{records: true})
	if err == nil {
		s.backend = "bleve"
		s.searchPath = domainPath(stage, l.domain, "bleve")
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
	return installDerived(s.searchPath, domainPath(dir, l.domain, "bleve"), func() error {
		guard, e := os.Lstat(filepath.Join(dir, l.database()))
		if e != nil {
			return e
		}
		return l.switchRecords(ctx, dir, candidate, "bleve", guard)
	})
}

// Keep the last Bolt source outside staging. A failed rename or profile
// write must leave the source recoverable even if restoration itself fails.
func (l recordLayout) switchRecords(ctx context.Context, dir, candidate, target string, source os.FileInfo) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	path := filepath.Join(dir, l.database())
	var prior string
	if source != nil {
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !os.SameFile(source, info) || (info.Mode().IsRegular() && (info.Size() != source.Size() || !info.ModTime().Equal(source.ModTime()))) {
			return fmt.Errorf("%s source was replaced during migration", l.domain)
		}
		backup := filepath.Join(dir, l.transferDir())
		if err := os.Mkdir(backup, 0700); err != nil {
			return err
		}
		prior = filepath.Join(backup, l.database())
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
		schema := 1
		if target == "indicis" {
			schema = l.nativeSchema
		}
		err = writeProfile(dir, storageProfile{Version: 1, Domain: l.domain, Backend: target, Schema: schema})
	}
	if err != nil {
		if e := os.Rename(path, candidate); e != nil {
			return errors.Join(err, e)
		}
		return restore(err)
	}
	if prior != "" {
		if err := l.retire(prior, source); err != nil {
			// The profile has already committed. Never undo the active collection
			// because finalizing a backup failed. The next owner retries this step.
			log.Printf("store: finalize prior %s storage: %v", l.domain, err)
		}
	}
	return nil
}

// The file type identifies the previous owner. A regular file plus
// an Indicis profile means the transfer committed. Only the fixed transfer
// path participates in recovery, never the offline snapshots.
func (l recordLayout) recover(dir string) error {
	transfer := filepath.Join(dir, l.transferDir())
	if info, e := os.Lstat(transfer); os.IsNotExist(e) {
		return nil
	} else if e != nil {
		return e
	} else if !info.IsDir() {
		return fmt.Errorf("invalid record transfer directory: %s", transfer)
	}
	prior := filepath.Join(transfer, l.database())
	before, err := os.Lstat(prior)
	if os.IsNotExist(err) {
		return os.Remove(transfer)
	}
	if err != nil {
		return err
	}
	validate := func(path string, info os.FileInfo) error {
		if info.IsDir() {
			if flag, e := os.Lstat(filepath.Join(path, recordGuard)); e == nil && flag.Mode().IsRegular() {
				return nil
			}
		} else if info.Mode().IsRegular() && info.Size() > 0 {
			return nil
		}
		return fmt.Errorf("unrecognized record state at %s", path)
	}
	if err = validate(prior, before); err != nil {
		return err
	}
	p, err := readProfile(dir, l.domain)
	if err != nil {
		return err
	}
	if before.IsDir() && p.Backend == "" {
		return errors.New("interrupted rollback has lost its source profile")
	}
	path := filepath.Join(dir, l.database())
	now, err := os.Lstat(path)
	if err == nil {
		if err = validate(path, now); err != nil {
			return err
		}
		if now.IsDir() == before.IsDir() {
			return errors.New("conflicting record stores, preserve both before recovery")
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if before.IsDir() != l.native(p) {
		if now == nil {
			return errors.New("missing record target after profile publication")
		}
		// A previous owner died before cleanup. Retain the unverified
		// source unless it can still be compared to the published survey.
		if l.domain == "survey" && before.Mode().IsRegular() {
			if err := verifyRetiredSurvey(dir, prior); err == nil {
				if err = l.retire(prior, before); err != nil {
					return err
				}
				retireLegacySearch(dir, l.domain)
				return nil
			} else {
				log.Printf("store: retaining interrupted survey source: %v", err)
			}
		}
		return l.retire(prior, nil)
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

func (l recordLayout) retire(prior string, verified os.FileInfo) error {
	info, err := os.Lstat(prior)
	if err != nil {
		return err
	}
	transfer := filepath.Dir(prior)
	if err = syncStorageDir(filepath.Dir(transfer)); err != nil {
		return err
	}
	if l.domain == "survey" && verified != nil && info.Mode().IsRegular() && os.SameFile(verified, info) &&
		info.Size() == verified.Size() && info.ModTime().Equal(verified.ModTime()) {
		if err = os.Remove(prior); err != nil {
			return err
		}
		return os.Remove(transfer)
	}
	// Detach the whole guard before removing the marker. A crash during
	// cleanup must never leave an unrecognizable transfer in the live path.
	backup, err := os.MkdirTemp(filepath.Dir(transfer), ".aide-retired-")
	if err != nil {
		return err
	}
	dest := filepath.Join(backup, l.database())
	if err = os.Rename(prior, dest); err != nil {
		return err
	}
	if err = syncStorageDir(backup); err != nil {
		return err
	}
	if info.IsDir() {
		_ = os.Remove(filepath.Join(dest, recordGuard))
		_ = os.Remove(dest)
		_ = os.Remove(backup)
	}
	return os.Remove(transfer)
}

// Survey rows and their secondary keys are rebuildable. An unexpected
// bucket could contain data that this migration does not know how to copy.
func validateSurveyBuckets(db *bolt.DB) error {
	return db.View(func(tx *bolt.Tx) error {
		return tx.ForEach(func(k []byte, b *bolt.Bucket) error {
			switch string(k) {
			case string(BucketSurvey), string(secondaryBucket):
				return nil
			case string(BucketSurveyMeta):
				return b.ForEach(func(key, value []byte) error {
					if value != nil {
						switch string(key) {
						case "schema_version", string(searchableIndexDirtyKey), string(searchRevisionKey),
							string(legacyMappingKey), "indicis_search_mapping", "search_indexed_bleve", "search_indexed_indicis":
							return nil
						}
					}
					return fmt.Errorf("unexpected survey metadata %q", key)
				})
			}
			return fmt.Errorf("unexpected bucket %q in survey source", k)
		})
	})
}

func verifyRetiredSurvey(dir, prior string) (err error) {
	path, err := surveyRecords.checkPrimary(dir)
	if err != nil {
		return err
	}
	idx, err := openSurveyReader(path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, idx.Close()) }()
	db, err := bolt.Open(prior, 0600, &bolt.Options{ReadOnly: true, Timeout: 250 * time.Millisecond})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	if err = validateSurveyBuckets(db); err != nil {
		return err
	}
	v, err := GetSurveySchemaVersion(db)
	if err != nil {
		return err
	}
	if v != SurveySchemaVersion {
		return fmt.Errorf("unsupported survey schema %d", v)
	}
	s, _ := searchSource(db, "survey")
	return s.scan(context.Background(), idx, scanMode{records: true})
}
