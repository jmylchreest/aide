package store

import (
	"encoding/json"
	"log"
	"strings"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/writeguard"

	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/oklog/ulid/v2"
	bolt "go.etcd.io/bbolt"
)

// AddMemory stores a new memory entry. If the memory has no ID, one is generated automatically.
func (s *BoltStore) AddMemory(m *memory.Memory) error {
	if err := writeguard.Prepare(s, writeguard.MemoryAdd, m, &m.Content); err != nil {
		return err
	}

	if m.ID == "" {
		m.ID = ulid.Make().String()
	}
	if m.CreatedAt.IsZero() {
		m.CreatedAt = time.Now()
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketMemories)
		data, err := json.Marshal(m)
		if err != nil {
			return err
		}
		if err := markSearchPending(tx, BucketMeta); err != nil {
			return err
		}
		return b.Put([]byte(m.ID), data)
	})
}

// GetMemory retrieves a memory by ID.
func (s *BoltStore) GetMemory(id string) (*memory.Memory, error) {
	var m memory.Memory
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketMemories)
		data := b.Get([]byte(id))
		if data == nil {
			return ErrNotFound
		}
		return json.Unmarshal(data, &m)
	})
	if err != nil {
		return nil, err
	}
	return &m, nil
}

// UpdateMemory updates an existing memory entry (replaces content in place).
func (s *BoltStore) UpdateMemory(m *memory.Memory) error {
	if err := writeguard.Prepare(s, writeguard.MemoryUpdate, m, &m.Content); err != nil {
		return err
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketMemories)
		// Verify it exists first.
		if b.Get([]byte(m.ID)) == nil {
			return ErrNotFound
		}
		data, err := json.Marshal(m)
		if err != nil {
			return err
		}
		if err := markSearchPending(tx, BucketMeta); err != nil {
			return err
		}
		return b.Put([]byte(m.ID), data)
	})
}

// DeleteMemory removes a memory by ID. When the memory existed, a tombstone
// is recorded in the same transaction so the deletion propagates through
// share export/import instead of the record resurrecting.
func (s *BoltStore) DeleteMemory(id string) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketMemories)
		existed := b.Get([]byte(id)) != nil
		if err := b.Delete([]byte(id)); err != nil {
			return err
		}
		if !existed {
			return nil
		}
		if err := markSearchPending(tx, BucketMeta); err != nil {
			return err
		}
		return putDeletionMarker(tx, &memory.Tombstone{
			ID:        id,
			Kind:      memory.TombstoneKindMemory,
			DeletedAt: time.Now(),
		})
	})
}

func (s *BoltStore) memoryCount() (int, error) {
	var count int
	err := s.db.View(func(tx *bolt.Tx) error {
		count = tx.Bucket(BucketMemories).Stats().KeyN
		return nil
	})
	return count, err
}

// ListMemories returns memories matching the given options.
func (s *BoltStore) ListMemories(opts memory.SearchOptions) ([]*memory.Memory, error) {
	opts.ApplyDefaults()

	// Build exclude set for O(1) lookup.
	excludeSet := make(map[string]bool, len(opts.ExcludeTags))
	for _, t := range opts.ExcludeTags {
		excludeSet[t] = true
	}

	var memories []*memory.Memory

	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketMemories)
		cursor := b.Cursor()
		var k, v []byte
		if opts.AfterID == "" {
			k, v = cursor.First()
		} else {
			k, v = cursor.Seek([]byte(opts.AfterID))
			if string(k) == opts.AfterID {
				k, v = cursor.Next()
			}
		}
	memoryLoop:
		for ; k != nil; k, v = cursor.Next() {
			var m memory.Memory
			if err := json.Unmarshal(v, &m); err != nil {
				log.Printf("store: skipping malformed memory entry: %v", err)
				continue
			}

			// Apply filters.
			if opts.Category != "" && m.Category != opts.Category {
				continue
			}
			if opts.Plan != "" && m.Plan != opts.Plan {
				continue
			}
			if len(opts.Tags) > 0 && !memory.HasAnyTag(m.Tags, opts.Tags) {
				continue
			}
			// Exclude memories with any excluded tag.
			if len(excludeSet) > 0 {
				for _, tag := range m.Tags {
					if excludeSet[tag] {
						continue memoryLoop
					}
				}
			}

			memories = append(memories, &m)
			if opts.Limit > 0 && len(memories) >= opts.Limit {
				break
			}
		}
		return nil
	})

	return memories, err
}

// SearchMemories performs a simple text search across memories.
// Use SearchMemoriesAll to include normally excluded records.
func (s *BoltStore) SearchMemories(query string, limit int) ([]*memory.Memory, error) {
	return s.searchSubstring(query, limit, memory.DefaultExcludeTags, "")
}

// SearchMemoriesAll performs a simple text search without exclude-tag filtering.
func (s *BoltStore) SearchMemoriesAll(query string, limit int) ([]*memory.Memory, error) {
	return s.searchSubstring(query, limit, nil, "")
}

func (s *BoltStore) searchSubstring(query string, limit int, exclude []string, category string) ([]*memory.Memory, error) {
	var memories []*memory.Memory
	queryLower := strings.ToLower(query)

	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketMemories)
		return b.ForEach(func(_, v []byte) error {
			if limit > 0 && len(memories) >= limit {
				return nil
			}

			var m memory.Memory
			if err := json.Unmarshal(v, &m); err != nil {
				log.Printf("store: skipping malformed memory entry: %v", err)
				return nil
			}

			// Simple substring search in content.
			if (category == "" || string(m.Category) == category) && !memory.HasAnyTag(m.Tags, exclude) && strings.Contains(strings.ToLower(m.Content), queryLower) {
				memories = append(memories, &m)
			}
			return nil
		})
	})

	return memories, err
}

// ClearMemories removes all memories.
func (s *BoltStore) ClearMemories() (int, error) {
	var count int
	var keysToDelete [][]byte

	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketMemories)
		return b.ForEach(func(k, _ []byte) error {
			keysToDelete = append(keysToDelete, append([]byte(nil), k...))
			return nil
		})
	})
	if err != nil {
		return 0, err
	}

	if len(keysToDelete) > 0 {
		err = s.db.Update(func(tx *bolt.Tx) error {
			b := tx.Bucket(BucketMemories)
			if err := markSearchPending(tx, BucketMeta); err != nil {
				return err
			}
			for _, k := range keysToDelete {
				if err := b.Delete(k); err != nil {
					return err
				}
				count++
			}
			return nil
		})
	}

	return count, err
}

// TouchMemory increments AccessCount and updates LastAccessed for the given memory IDs.
// This is a lightweight operation for tracking access patterns (foundation for memory decay).
func (s *BoltStore) TouchMemory(ids []string) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	var touched int
	now := time.Now()
	err := s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketMemories)
		for _, id := range ids {
			data := b.Get([]byte(id))
			if data == nil {
				continue
			}
			var m memory.Memory
			if err := json.Unmarshal(data, &m); err != nil {
				log.Printf("store: touchMemory: skipping malformed entry %s: %v", id, err)
				continue
			}
			m.AccessCount++
			m.LastAccessed = now
			updated, err := json.Marshal(&m)
			if err != nil {
				log.Printf("store: touchMemory: marshal error for %s: %v", id, err)
				continue
			}
			if err := b.Put([]byte(id), updated); err != nil {
				return err
			}
			touched++
		}
		return nil
	})
	return touched, err
}

// SearchMemoriesWithScore gives substring matches a zero relevance score.
func (s *BoltStore) SearchMemoriesWithScore(query string, limit int, exclude []string) ([]SearchResult, error) {
	return s.SearchMemoriesInCategory(query, limit, exclude, "")
}

func (s *BoltStore) SearchMemoriesInCategory(query string, limit int, exclude []string, category string) ([]SearchResult, error) {
	if exclude == nil {
		exclude = memory.DefaultExcludeTags
	}
	matches, err := s.searchSubstring(query, limit, exclude, category)
	if err != nil {
		return nil, err
	}
	out := make([]SearchResult, 0, len(matches))
	for _, m := range matches {
		out = append(out, SearchResult{ID: m.ID, Content: m.Content, Category: string(m.Category), Memory: m})
	}
	return out, nil
}
