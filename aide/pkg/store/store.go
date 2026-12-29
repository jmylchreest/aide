// Package store provides storage backends for aide.
package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/memory"

	bolt "go.etcd.io/bbolt"
)

// ProjectRootFromDB returns the project root a store path sits under. It is
// the inverse of the ".aide/memory/memory.db" layout, so the two must change
// together.
func ProjectRootFromDB(dbPath string) string {
	return filepath.Dir(filepath.Dir(filepath.Dir(dbPath)))
}

// Common errors.
var (
	ErrNotFound       = memory.ErrNotFound
	ErrAlreadyClaimed = errors.New("task already claimed")
	ErrConflict       = errors.New("decision conflict")
)

// Bucket names.
var (
	BucketMemories          = []byte("memories")
	BucketTasks             = []byte("tasks")
	BucketMessages          = []byte("messages")
	BucketDecisions         = []byte("decisions")
	BucketState             = []byte("state")
	BucketTokenEvents       = []byte("token_events")
	BucketObserveEvents     = []byte("observe_events")
	BucketInstinctProposals = []byte("instinct_proposals")
	BucketTombstones        = []byte("tombstones")
	BucketMeta              = []byte("meta")
)

// BoltStore implements storage using bbolt.
type BoltStore struct {
	db *bolt.DB
}

// NewReadOnlyBoltStore opens an EXISTING store for reading: no write lock,
// no bucket creation, no migrations. Used by the estate cascade to read an
// ancestor's decisions when its daemon is not running — the short timeout
// fails fast instead of contending with a daemon starting concurrently.
// Callers must treat a nil error as read-only access to whatever schema
// the file has (buckets may be absent; readers must nil-guard).
func NewReadOnlyBoltStore(path string) (*BoltStore, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	db, err := bolt.Open(path, 0o600, &bolt.Options{
		ReadOnly: true,
		Timeout:  500 * time.Millisecond,
	})
	if err != nil {
		return nil, err
	}
	return &BoltStore{db: db}, nil
}

// DefaultBoltLockTimeout is generous enough to absorb concurrent CLI access
// from skills and bash commands queueing behind each other.
const DefaultBoltLockTimeout = 10 * time.Second

// NewBoltStore creates a new bbolt-backed store.
func NewBoltStore(path string) (*BoltStore, error) {
	return NewBoltStoreWithTimeout(path, DefaultBoltLockTimeout)
}

// NewBoltStoreWithTimeout is NewBoltStore with an explicit lock timeout.
// Callers racing for the lock rather than queueing for it want a short one,
// so that losing fails fast instead of blocking.
func NewBoltStoreWithTimeout(path string, lockTimeout time.Duration) (*BoltStore, error) {
	protect, err := protectSource(path, "memory")
	if err != nil {
		return nil, err
	}
	db, err := bolt.Open(path, 0o600, indexerBoltOptions(lockTimeout))
	if err != nil {
		return nil, err
	}

	// Initialize buckets.
	err = db.Update(func(tx *bolt.Tx) error {
		if protect && (tx.Bucket(BucketMemories) == nil || tx.Bucket(BucketDecisions) == nil) {
			return errors.New("incomplete project database with existing search data, restore the original database")
		}
		buckets := [][]byte{
			BucketMemories,
			BucketTasks,
			BucketMessages,
			BucketDecisions,
			BucketState,
			BucketTokenEvents,
			BucketObserveEvents,
			BucketInstinctProposals,
			BucketTombstones,
			BucketMeta,
		}
		for _, bucket := range buckets {
			if _, err := tx.CreateBucketIfNotExists(bucket); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		db.Close()
		return nil, err
	}

	if err := RunMigrations(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("schema migration failed: %w", err)
	}

	return &BoltStore{db: db}, nil
}

// Close closes the database.
func (s *BoltStore) Close() error {
	return s.db.Close()
}

// itob converts a uint64 to a byte slice.
func itob(v uint64) []byte {
	b := make([]byte, 8)
	for i := uint(0); i < 8; i++ {
		b[7-i] = byte(v >> (i * 8))
	}
	return b
}

// GetMeta reads a string value from the meta bucket.
func (s *BoltStore) GetMeta(key string) (string, error) {
	var val string
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketMeta)
		if b == nil {
			return ErrNotFound
		}
		data := b.Get([]byte(key))
		if data == nil {
			return ErrNotFound
		}
		val = string(data)
		return nil
	})
	return val, err
}

// SetMeta writes a string value to the meta bucket.
func (s *BoltStore) SetMeta(key, value string) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketMeta)
		if b == nil {
			return fmt.Errorf("meta bucket not found")
		}
		return b.Put([]byte(key), []byte(value))
	})
}

// hasAnyTag checks if any of the filter tags exist in the memory tags.
