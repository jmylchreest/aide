// Package store provides storage backends for aide.
// This file implements schema versioning and migration for BBolt and Bleve search indexes.
package store

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/blevesearch/bleve/v2/mapping"
	bolt "go.etcd.io/bbolt"
)

// SchemaVersion is the current schema version for the main store.
// Increment this when adding new migrations to the migrations slice.
var SchemaVersion uint64 = 2

// CodeSchemaVersion is the current schema version for the code store.
// Increment this when adding new migrations to the codeMigrations slice.
var CodeSchemaVersion uint64 = 5

// FindingsSchemaVersion is the current schema version for the findings store.
// Increment this when adding new migrations to the findingsMigrations slice.
var FindingsSchemaVersion uint64 = 1

// SurveySchemaVersion is the current schema version for the survey store.
// Increment this when adding new migrations to the surveyMigrations slice.
var SurveySchemaVersion uint64 = 2

// migration represents a single schema migration step.
type migration struct {
	version     uint64
	description string
	migrate     func(tx *bolt.Tx) error
}

// migrations is the ordered list of all main store schema migrations.
var migrations = []migration{
	{version: 1, description: "baseline schema stamp", migrate: func(tx *bolt.Tx) error { return nil }},
	{version: 2, description: "index observe events by timestamp and ID", migrate: migrateObserveTimeIndex},
}

// codeMigrations is the ordered list of all code store schema migrations.
var codeMigrations = []migration{
	{version: 1, description: "baseline code schema stamp", migrate: func(tx *bolt.Tx) error { return nil }},
	{version: 2, description: "backfill BucketSymbolsByFile / BucketReferencesByFile and convert BucketRefIndex to composite keys", migrate: migrateCodeV2},
	{version: 3, description: "clear stored file mtimes so the grammar packs' new import queries are re-extracted", migrate: migrateCodeV3},
	{version: 4, description: "initialize transactional code bucket counts", migrate: migrateCodeV4},
	// Older writers would treat a tagged name as a literal reverse-index key.
	// Keep legacy rows readable without rewriting millions of references.
	{version: 5, description: "allow tagged file reference names", migrate: func(*bolt.Tx) error { return nil }},
}

// migrateCodeV3 zeroes the recorded ModTime on every indexed file so the next
// reconcile re-parses all of them.
//
// The index is refreshed only when a file's mtime differs from the one stored
// beside it, which makes it blind to changes in HOW files are parsed: editing
// a grammar pack's queries touches no source file, so an existing index keeps
// serving references extracted by the old ones. That is not hypothetical — the
// packs gained dynamic-import captures (import(), require(), importlib) and
// the tsx pack gained import captures at all, and survey's module clustering
// reads those references straight from this index with no fallback.
//
// Zeroing the timestamp rather than deleting the rows keeps every symbol and
// reference queryable until its file is re-read, so the index degrades to
// stale rather than empty while reconcile catches up. Bumping the schema
// version is the existing mechanism for "stored data no longer matches how we
// produce it"; a query fingerprint would be a second, parallel one.
func migrateCodeV3(tx *bolt.Tx) error {
	b := tx.Bucket(BucketFileIndex)
	if b == nil {
		return nil // nothing indexed yet
	}
	type fileInfo struct {
		Path      string          `json:"path"`
		ModTime   time.Time       `json:"modTime"`
		SymbolIDs []string        `json:"symbols"`
		Tokens    int             `json:"tokens,omitempty"`
		SizeBytes int64           `json:"size,omitempty"`
		Rest      json.RawMessage `json:"-"`
	}
	return b.ForEach(func(k, v []byte) error {
		var info fileInfo
		if err := json.Unmarshal(v, &info); err != nil {
			return nil // unreadable row: reconcile will replace it
		}
		if info.ModTime.IsZero() {
			return nil
		}
		info.ModTime = time.Time{}
		data, err := json.Marshal(info)
		if err != nil {
			return err
		}
		return b.Put(k, data)
	})
}

// migrateCodeV2 backfills the file-keyed secondary indexes from existing
// symbol/reference rows and rewrites BucketRefIndex from the v1 JSON-slice
// format into the v2 composite-key (`<name>\x00<refID>`) format.
//
// Runs inside the migration framework's existing tx, so all mutations
// commit atomically — either the schema fully upgrades or it stays at v1
// and is retried on next open.
func migrateCodeV2(tx *bolt.Tx) error {
	for _, name := range [][]byte{BucketSymbolsByFile, BucketReferencesByFile} {
		if _, err := tx.CreateBucketIfNotExists(name); err != nil {
			return fmt.Errorf("create bucket %q: %w", string(name), err)
		}
	}

	// Backfill BucketSymbolsByFile from BucketSymbols.
	symBucket := tx.Bucket(BucketSymbols)
	byFileSyms := tx.Bucket(BucketSymbolsByFile)
	if symBucket != nil {
		if err := symBucket.ForEach(func(k, v []byte) error {
			var sym struct {
				FilePath string `json:"FilePath"`
			}
			if err := json.Unmarshal(v, &sym); err != nil {
				return nil
			}
			if sym.FilePath == "" {
				return nil
			}
			key := append([]byte(sym.FilePath), 0x00)
			key = append(key, k...)
			return byFileSyms.Put(key, nil)
		}); err != nil {
			return fmt.Errorf("backfill symbols_by_file: %w", err)
		}
	}

	// Backfill BucketReferencesByFile from BucketReferences and prepare new
	// BucketRefIndex composite-key entries from the same scan.
	refBucket := tx.Bucket(BucketReferences)
	byFileRefs := tx.Bucket(BucketReferencesByFile)
	type refKey struct {
		name, id []byte
	}
	var newIndexEntries []refKey
	if refBucket != nil {
		if err := refBucket.ForEach(func(k, v []byte) error {
			var ref struct {
				FilePath, SymbolName string
			}
			if err := json.Unmarshal(v, &ref); err != nil {
				return nil
			}
			if ref.FilePath != "" {
				key := append([]byte(ref.FilePath), 0x00)
				key = append(key, k...)
				if err := byFileRefs.Put(key, []byte(ref.SymbolName)); err != nil {
					return err
				}
			}
			if ref.SymbolName != "" {
				newIndexEntries = append(newIndexEntries, refKey{
					name: []byte(ref.SymbolName),
					id:   append([]byte(nil), k...),
				})
			}
			return nil
		}); err != nil {
			return fmt.Errorf("backfill references_by_file: %w", err)
		}
	}

	// Wipe v1 BucketRefIndex (JSON-slice format) and rewrite from scratch in
	// composite-key form. Cleaner than trying to detect mixed state.
	refIdx := tx.Bucket(BucketRefIndex)
	if refIdx != nil {
		var oldKeys [][]byte
		_ = refIdx.ForEach(func(k, _ []byte) error {
			oldKeys = append(oldKeys, append([]byte(nil), k...))
			return nil
		})
		for _, k := range oldKeys {
			if err := refIdx.Delete(k); err != nil {
				return fmt.Errorf("clear v1 refindex entry: %w", err)
			}
		}
		for _, e := range newIndexEntries {
			key := make([]byte, 0, len(e.name)+1+len(e.id))
			key = append(key, e.name...)
			key = append(key, 0x00)
			key = append(key, e.id...)
			if err := refIdx.Put(key, nil); err != nil {
				return fmt.Errorf("write v2 refindex entry: %w", err)
			}
		}
	}
	return nil
}

// findingsMigrations is the ordered list of all findings store schema migrations.
var findingsMigrations = []migration{
	{version: 1, description: "baseline findings schema stamp", migrate: func(tx *bolt.Tx) error { return nil }},
}

// surveyMigrations is the ordered list of all survey store schema migrations.
var surveyMigrations = []migration{
	{version: 1, description: "baseline survey schema stamp", migrate: func(tx *bolt.Tx) error { return nil }},
	{version: 2, description: "index survey entries by analyzer and file", migrate: backfillSurveyFileIndex},
}

// migrationConfig holds the parameters for a migration run.
type migrationConfig struct {
	metaBucket []byte
	versionKey string
	target     uint64
	migrations []migration
}

// mainMigrationConfig returns the config for the main store.
func mainMigrationConfig() migrationConfig {
	return migrationConfig{
		metaBucket: BucketMeta,
		versionKey: "schema_version",
		target:     SchemaVersion,
		migrations: migrations,
	}
}

// codeMigrationConfig returns the config for the code store.
func codeMigrationConfig() migrationConfig {
	return migrationConfig{
		metaBucket: BucketCodeMeta,
		versionKey: "schema_version",
		target:     CodeSchemaVersion,
		migrations: codeMigrations,
	}
}

// findingsMigrationConfig returns the config for the findings store.
func findingsMigrationConfig() migrationConfig {
	return migrationConfig{
		metaBucket: BucketFindingsMeta,
		versionKey: "schema_version",
		target:     FindingsSchemaVersion,
		migrations: findingsMigrations,
	}
}

// surveyMigrationConfig returns the config for the survey store.
func surveyMigrationConfig() migrationConfig {
	return migrationConfig{
		metaBucket: BucketSurveyMeta,
		versionKey: "schema_version",
		target:     SurveySchemaVersion,
		migrations: surveyMigrations,
	}
}

// RunMigrations applies pending schema migrations to the main store database.
func RunMigrations(db *bolt.DB) error {
	return runMigrations(db, mainMigrationConfig())
}

// RunCodeMigrations applies pending schema migrations to the code store database.
func RunCodeMigrations(db *bolt.DB) error {
	return runMigrations(db, codeMigrationConfig())
}

// RunFindingsMigrations applies pending schema migrations to the findings store database.
func RunFindingsMigrations(db *bolt.DB) error {
	return runMigrations(db, findingsMigrationConfig())
}

// RunSurveyMigrations applies pending schema migrations to the survey store database.
func RunSurveyMigrations(db *bolt.DB) error {
	return runMigrations(db, surveyMigrationConfig())
}

// GetSchemaVersion reads the current schema version from the main store meta bucket.
func GetSchemaVersion(db *bolt.DB) (uint64, error) {
	return getSchemaVersion(db, BucketMeta, "schema_version")
}

// GetCodeSchemaVersion reads the current schema version from the code store meta bucket.
func GetCodeSchemaVersion(db *bolt.DB) (uint64, error) {
	return getSchemaVersion(db, BucketCodeMeta, "schema_version")
}

// GetFindingsSchemaVersion reads the current schema version from the findings store meta bucket.
func GetFindingsSchemaVersion(db *bolt.DB) (uint64, error) {
	return getSchemaVersion(db, BucketFindingsMeta, "schema_version")
}

// GetSurveySchemaVersion reads the current schema version from the survey store meta bucket.
func GetSurveySchemaVersion(db *bolt.DB) (uint64, error) {
	return getSchemaVersion(db, BucketSurveyMeta, "schema_version")
}

// runMigrations is the parameterized migration engine.
func runMigrations(db *bolt.DB, cfg migrationConfig) error {
	current, err := getSchemaVersion(db, cfg.metaBucket, cfg.versionKey)
	if err != nil {
		return fmt.Errorf("reading schema version: %w", err)
	}

	if current > cfg.target {
		return fmt.Errorf("database schema version %d is ahead of binary version %d (downgrade not supported)", current, cfg.target)
	}

	if current == cfg.target {
		return nil
	}

	// Collect pending migrations.
	var pending []migration
	for _, m := range cfg.migrations {
		if m.version > current {
			pending = append(pending, m)
		}
	}

	if len(pending) == 0 {
		// No migrations to run but version differs — just stamp.
		return setSchemaVersion(db, cfg.metaBucket, cfg.versionKey, cfg.target)
	}

	// Apply all pending migrations in a single transaction.
	err = db.Update(func(tx *bolt.Tx) error {
		for _, m := range pending {
			log.Printf("store: applying migration v%d: %s", m.version, m.description)
			if err := m.migrate(tx); err != nil {
				return fmt.Errorf("migration v%d (%s) failed: %w", m.version, m.description, err)
			}
		}

		// Write the new version inside the same transaction.
		meta := tx.Bucket(cfg.metaBucket)
		if meta == nil {
			return fmt.Errorf("meta bucket %q not found", string(cfg.metaBucket))
		}
		buf := make([]byte, 8)
		binary.BigEndian.PutUint64(buf, cfg.target)
		return meta.Put([]byte(cfg.versionKey), buf)
	})
	if err != nil {
		return fmt.Errorf("migration failed: %w", err)
	}

	return nil
}

// getSchemaVersion reads a schema version from the specified bucket and key.
func getSchemaVersion(db *bolt.DB, metaBucket []byte, versionKey string) (uint64, error) {
	var version uint64
	err := db.View(func(tx *bolt.Tx) error {
		meta := tx.Bucket(metaBucket)
		if meta == nil {
			return nil // Fresh DB, no meta bucket yet
		}
		data := meta.Get([]byte(versionKey))
		if data == nil {
			return nil // No version set
		}
		if len(data) != 8 {
			return fmt.Errorf("corrupt schema_version: expected 8 bytes, got %d", len(data))
		}
		version = binary.BigEndian.Uint64(data)
		return nil
	})
	return version, err
}

// setSchemaVersion writes a schema version to the specified bucket and key.
func setSchemaVersion(db *bolt.DB, metaBucket []byte, versionKey string, version uint64) error {
	return db.Update(func(tx *bolt.Tx) error {
		meta := tx.Bucket(metaBucket)
		if meta == nil {
			return fmt.Errorf("meta bucket %q not found", string(metaBucket))
		}
		buf := make([]byte, 8)
		binary.BigEndian.PutUint64(buf, version)
		return meta.Put([]byte(versionKey), buf)
	})
}

// MappingHash computes a deterministic SHA-256 hex digest of a Bleve index mapping.
// Used to detect when a mapping has changed and the search index needs rebuilding.
func MappingHash(m mapping.IndexMapping) string {
	data, err := json.Marshal(m)
	if err != nil {
		// This should never happen with a valid mapping; return empty to force rebuild.
		return ""
	}
	h := sha256.Sum256(data)
	return fmt.Sprintf("%x", h)
}

// -------------------------------------------------------------------
// Example migrations (commented out) showing common patterns.
// Copy and adapt these when adding real migrations.
// -------------------------------------------------------------------
//
// // Example 1: Add a field with a default value.
// // Iterates a bucket, unmarshals each value, sets the new field, re-marshals.
// {version: 2, description: "add priority field to memories", migrate: func(tx *bolt.Tx) error {
// 	b := tx.Bucket(BucketMemories)
// 	c := b.Cursor()
// 	for k, v := c.First(); k != nil; k, v = c.Next() {
// 		var m map[string]interface{}
// 		if err := json.Unmarshal(v, &m); err != nil {
// 			return err
// 		}
// 		if _, ok := m["priority"]; !ok {
// 			m["priority"] = 0.5
// 		}
// 		data, err := json.Marshal(m)
// 		if err != nil {
// 			return err
// 		}
// 		if err := b.Put(k, data); err != nil {
// 			return err
// 		}
// 	}
// 	return nil
// }},
//
// // Example 2: Add a new bucket.
// {version: 3, description: "add sessions bucket", migrate: func(tx *bolt.Tx) error {
// 	_, err := tx.CreateBucketIfNotExists([]byte("sessions"))
// 	return err
// }},
//
// // Example 3: Rename a field.
// {version: 4, description: "rename 'desc' to 'description' in tasks", migrate: func(tx *bolt.Tx) error {
// 	b := tx.Bucket(BucketTasks)
// 	c := b.Cursor()
// 	for k, v := c.First(); k != nil; k, v = c.Next() {
// 		var m map[string]interface{}
// 		if err := json.Unmarshal(v, &m); err != nil {
// 			return err
// 		}
// 		if val, ok := m["desc"]; ok {
// 			m["description"] = val
// 			delete(m, "desc")
// 			data, err := json.Marshal(m)
// 			if err != nil {
// 				return err
// 			}
// 			if err := b.Put(k, data); err != nil {
// 				return err
// 			}
// 		}
// 	}
// 	return nil
// }},

// migrateCodeV4 visits existing primary buckets once. Subsequent opens only
// need the sequences in their headers to check search drift and report stats.
func migrateCodeV4(tx *bolt.Tx) error {
	for _, key := range [][]byte{BucketSymbols, BucketReferences, BucketFileIndex} {
		if b := tx.Bucket(key); b != nil {
			var count uint64
			if err := b.ForEach(func(_, _ []byte) error { count++; return nil }); err != nil {
				return err
			}
			if err := b.SetSequence(count); err != nil {
				return err
			}
		}
	}
	return nil
}
