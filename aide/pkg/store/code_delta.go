package store

import (
	"bytes"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/code"
	bolt "go.etcd.io/bbolt"
)

// Extraction generates new IDs and timestamps even for unchanged rows.
// Match every other field, including positions, and consume duplicates once.
// Only source-derived batches use this path. Explicit caller IDs on the
// legacy IndexFileBatch API retain their replacement semantics.
func retainRows[T comparable](tx *bolt.Tx, path string, incoming []*T, primary, byFile []byte,
	decode func(string, []byte, *T) error, key func(T) T, drop func(string, T) error) ([]*T, error) {
	// One-based chains avoid a separate slice allocation per distinct row.
	// Build backwards so duplicates still consume IDs in input order.
	pending := make(map[T]int, len(incoming))
	links := make([]int, len(incoming))
	for i := len(incoming) - 1; i >= 0; i-- {
		k := key(*incoming[i])
		links[i] = pending[k]
		pending[k] = i + 1
	}
	prefix := fileKeyPrefix(path)
	files := tx.Bucket(byFile)
	c := files.Cursor()
	b := tx.Bucket(primary)
	rows := b.Cursor()
	var removed []string
	for k, _ := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, _ = c.Next() {
		rawID := k[len(prefix):]
		id := string(rawID)
		found, data := rows.Seek(rawID)
		if !bytes.Equal(found, rawID) || data == nil {
			return nil, fmt.Errorf("missing %s row %q", path, id)
		}
		var old T
		if err := decode(id, data, &old); err != nil {
			return nil, fmt.Errorf("load %s row %q: %w", path, id, err)
		}
		match := key(old)
		if n := pending[match]; n > 0 {
			*incoming[n-1] = old
			pending[match] = links[n-1]
			links[n-1] = -1
			continue
		}
		// The primary cursor is already on the verified key. Only the separate
		// by-file bucket has a live traversal that must defer its deletes.
		if err := drop(id, old); err != nil {
			return nil, err
		}
		if err := rows.Delete(); err != nil {
			return nil, err
		}
		removed = append(removed, id)
	}
	if n := uint64(len(removed)); n > 0 {
		if b.Sequence() < n {
			return nil, fmt.Errorf("code bucket count underflow")
		}
		if err := b.SetSequence(b.Sequence() - n); err != nil {
			return nil, err
		}
	}
	for _, id := range removed {
		if err := files.Delete(composeFileKey(path, id)); err != nil {
			return nil, err
		}
	}
	var added []*T
	for i, v := range incoming {
		if links[i] != -1 {
			added = append(added, v)
		}
	}
	return added, nil
}

func (s *CodeStore) fileDelta(tx *bolt.Tx, f code.FileBatch, deleted *[]string) ([]*code.Symbol, []*code.Reference, error) {
	syms, err := retainRows(tx, f.Path, f.Symbols, BucketSymbols, BucketSymbolsByFile,
		func(_ string, b []byte, s *code.Symbol) error { return json.Unmarshal(b, s) },
		func(v code.Symbol) code.Symbol { v.ID = ""; v.CreatedAt = time.Time{}; return v },
		func(id string, _ code.Symbol) error {
			if err := s.savePrevious(tx, id); err != nil {
				return err
			}
			*deleted = append(*deleted, id)
			return nil
		})
	if err != nil {
		return nil, nil, err
	}
	refs, err := retainRows(tx, f.Path, f.References, BucketReferences, BucketReferencesByFile, decodeReference,
		func(v code.Reference) code.Reference { v.ID = ""; v.CreatedAt = time.Time{}; return v },
		func(id string, v code.Reference) error {
			return tx.Bucket(BucketRefIndex).Delete(composeNameRefKey(v.SymbolName, id))
		})
	return syms, refs, err
}

// Keep only superseded symbol bodies needed to hydrate the previous search
// generation. A long-lived Bolt read transaction would block mmap growth.
var previousSymbols = []byte("watch_previous_symbols")

func (s *CodeStore) savePrevious(tx *bolt.Tx, id string) error {
	if !s.retainPrevious {
		return nil
	}
	b, err := tx.CreateBucketIfNotExists(previousSymbols)
	if err != nil {
		return err
	}
	key := []byte(id)
	if b.Get(key) != nil {
		return nil
	}
	return b.Put(key, tx.Bucket(BucketSymbols).Get(key))
}
