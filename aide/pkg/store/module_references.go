package store

import (
	"bytes"
	"encoding/json"

	"github.com/jmylchreest/aide/aide/pkg/code"
	bolt "go.etcd.io/bbolt"
)

// ModuleReference is the information needed for the survey's module edges.
type ModuleReference struct {
	Name   string
	Import bool
}

// Legacy values are UTF-8 names. A leading invalid UTF-8 byte distinguishes
// new values without a full rewrite during migration. Names need no escaping.
func encodeFileReference(r *code.Reference) []byte {
	tag := byte(0xff)
	if r.Kind == "import" {
		tag = 0xfe
	}
	return append([]byte{tag}, r.SymbolName...)
}

func fileReferenceName(v []byte) (name string, isImport, tagged bool) {
	if len(v) > 0 && (v[0] == 0xff || v[0] == 0xfe) {
		return string(v[1:]), v[0] == 0xfe, true
	}
	return string(v), false, false
}

// ModuleReferences reads the covering index. Older rows are resolved in the
// same snapshot until their file is reindexed. Remote callers can continue
// to use GetFileReferences.
func (s *CodeStore) ModuleReferences(path string) ([]ModuleReference, error) {
	var refs []ModuleReference
	err := s.db.View(func(tx *bolt.Tx) error {
		prefix := fileKeyPrefix(path)
		c := tx.Bucket(BucketReferencesByFile).Cursor()
		for k, v := c.Seek(prefix); k != nil && bytes.HasPrefix(k, prefix); k, v = c.Next() {
			name, imp, tagged := fileReferenceName(v)
			if !tagged {
				data := tx.Bucket(BucketReferences).Get(k[len(prefix):])
				var r code.Reference
				if json.Unmarshal(data, &r) != nil {
					continue
				}
				name, imp = r.SymbolName, r.Kind == "import"
			}
			refs = append(refs, ModuleReference{Name: name, Import: imp})
		}
		return nil
	})
	return refs, err
}
