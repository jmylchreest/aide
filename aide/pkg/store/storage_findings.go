package store

import (
	"encoding/json"
	"github.com/jmylchreest/aide/aide/pkg/findings"
	bolt "go.etcd.io/bbolt"
)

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
