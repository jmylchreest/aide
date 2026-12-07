package store

import (
	"context"
	"errors"
	"io"

	bolt "go.etcd.io/bbolt"
)

// Compare only record keys. Decoding memory content or fetching stored search
// fields would make this check unnecessarily expensive on every open.
func (c *CombinedStore) orphanMemoryIDs(ctx context.Context) ([]string, error) {
	index, err := c.search.index.Advanced()
	if err != nil {
		return nil, err
	}
	reader, err := index.Reader()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	ids, err := reader.DocIDReaderAll()
	if err != nil {
		return nil, err
	}
	defer ids.Close()
	var orphans []string
	err = c.bolt.db.View(func(tx *bolt.Tx) error {
		bucket := tx.Bucket(BucketMemories)
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			internal, err := ids.Next()
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			if internal == nil {
				return nil
			}
			id, err := reader.ExternalID(internal)
			if err != nil {
				return err
			}
			if bucket.Get([]byte(id)) == nil {
				orphans = append(orphans, id)
			}
		}
	})
	return orphans, err
}
