package store

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/secrets"
	bolt "go.etcd.io/bbolt"
)

type SecretAuditor interface {
	AuditSecrets(context.Context) (secrets.Report, error)
}

func (c *CombinedStore) AuditSecrets(ctx context.Context) (secrets.Report, error) {
	return c.bolt.AuditSecrets(ctx)
}

// AuditSecrets uses the source buckets so forgotten records, older revisions and unindexed
// memories are covered. A malformed record makes the audit incomplete.
func (s *BoltStore) AuditSecrets(ctx context.Context) (secrets.Report, error) {
	var report secrets.Report
	err := s.db.View(func(tx *bolt.Tx) error {
		for _, name := range [][]byte{BucketMemories, BucketDecisions, BucketTombstones} {
			b := tx.Bucket(name)
			if b == nil {
				continue
			}
			if err := b.ForEach(func(k, v []byte) error {
				if err := ctx.Err(); err != nil {
					return err
				}
				var record any = &memory.Memory{}
				switch string(name) {
				case string(BucketTombstones):
					record = &memory.Tombstone{}
				case string(BucketDecisions):
					record = &memory.Decision{}
				}
				if err := json.Unmarshal(v, record); err != nil {
					return errors.New("cannot audit malformed record")
				}
				return report.Inspect(string(name), string(k), record)
			}); err != nil {
				return err
			}
		}
		return nil
	})
	return report, err
}
