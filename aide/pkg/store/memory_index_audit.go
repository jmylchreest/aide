package store

import (
	"encoding/json"

	"github.com/jmylchreest/aide/aide/pkg/memory"
)

// The caller holds memoryMu. After an interrupted publication the next
// successful partial write cannot clear pending work for other records.
func (s *domainSearch) Reindex(items []*memory.Memory) error {
	if err := s.repairSearchLocked(); err != nil {
		return err
	}
	docs := make([]domainDocument, 0, len(items))
	for _, m := range items {
		raw, err := json.Marshal(m)
		if err != nil {
			return err
		}
		doc, err := projectedDocument("memory", m.ID, raw, s.backend == "indicis")
		if err != nil {
			return err
		}
		docs = append(docs, doc)
	}
	return s.apply(docs, nil)
}

func (s *domainSearch) IndexMemory(m *memory.Memory) error {
	return s.Reindex([]*memory.Memory{m})
}

func (s *domainSearch) DeleteMemory(id string) error {
	if err := s.repairSearchLocked(); err != nil {
		return err
	}
	return s.apply(nil, []string{id})
}
