package store

import (
	"encoding/json"
	"fmt"

	bolt "go.etcd.io/bbolt"
)

// VisitModuleDefinitions visits the name and path of every symbol in index
// order, in one read snapshot. The callback may retain the strings but must
// not write to the store during the visit.
func (s *CodeStore) VisitModuleDefinitions(visit func(name, path string)) error {
	if s.packed != nil {
		s.viewMu.RLock()
		defer s.viewMu.RUnlock()
		return s.packed.visitDefinitions(visit)
	}
	return s.db.View(func(tx *bolt.Tx) error {
		return tx.Bucket(BucketSymbols).ForEach(func(k, v []byte) error {
			var row struct {
				Name string `json:"name"`
				Path string `json:"file"`
			}
			if err := json.Unmarshal(v, &row); err != nil {
				return fmt.Errorf("read module definition %q: %w", k, err)
			}
			visit(row.Name, row.Path)
			return nil
		})
	})
}
