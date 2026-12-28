package store

import (
	"encoding/json"
	"fmt"
	"log"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/memory"
	bolt "go.etcd.io/bbolt"
)

func (s *BoltStore) IncrementState(key, agent string) (*memory.State, error) {
	if key == "" {
		return nil, fmt.Errorf("state key is required")
	}
	result := &memory.State{Key: key, Agent: agent}
	err := s.db.Update(func(tx *bolt.Tx) error {
		return incrementCounter(tx.Bucket(BucketState), result)
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func incrementCounter(b *bolt.Bucket, result *memory.State) error {
	key, agent, updated := result.Key, result.Agent, result.UpdatedAt
	var count int64
	if data := b.Get([]byte(key)); data != nil {
		if err := json.Unmarshal(data, result); err != nil {
			return err
		}
		if result.Key != key || result.Agent != agent {
			return fmt.Errorf("stored counter key or agent mismatch")
		}
		var err error
		count, err = strconv.ParseInt(result.Value, 10, 64)
		if err != nil || count < 0 || count == math.MaxInt64 {
			return fmt.Errorf("state counter is invalid or exhausted")
		}
	}
	result.Value = strconv.FormatInt(count+1, 10)
	result.UpdatedAt = updated
	return putState(b, result)
}

// CompleteTool commits both scopes together. Return changes only after commit
// so subscribers never see a partially updated session or a rolled-back count.
func (s *BoltStore) CompleteTool(tool, session, agent string) ([]*memory.State, error) {
	if tool == "" {
		return nil, fmt.Errorf("tool name is required")
	}
	var changed []*memory.State
	err := s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketState)
		now := time.Now()
		stamp := now.UTC().Format("2006-01-02T15:04:05.000Z")
		state := func(scope, key, value string) *memory.State {
			if scope != "" {
				key = "agent:" + scope + ":" + key
			}
			return &memory.State{Key: key, Agent: scope, Value: value, UpdatedAt: now}
		}
		start := state(session, "startedAt", stamp)
		if b.Get([]byte(start.Key)) == nil {
			changed = append(changed, start)
		}
		changed = append(changed, state(session, "lastToolUse", stamp), state(session, "lastTool", tool))
		counters := []*memory.State{state(session, "toolCalls", "")}
		if agent != "" {
			changed = append(changed, state(agent, "currentTool", ""))
			if agent != session {
				changed = append(changed, state(agent, "lastTool", tool))
				counters = append(counters, state(agent, "toolCalls", ""))
			}
		}
		for _, st := range changed {
			if err := putState(b, st); err != nil {
				return err
			}
		}
		for _, st := range counters {
			if err := incrementCounter(b, st); err != nil {
				return err
			}
		}
		changed = append(changed, counters...)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return changed, nil
}

// InitState creates state only when its key is absent. The lookup and insert
// share a write transaction, so replayed startup cannot overwrite a reset.
func (s *BoltStore) InitState(proposed *memory.State) (*memory.State, bool, error) {
	if proposed == nil || proposed.Key == "" {
		return nil, false, fmt.Errorf("state key is required")
	}
	var result memory.State
	created := false
	err := s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketState)
		if data := b.Get([]byte(proposed.Key)); data != nil {
			return json.Unmarshal(data, &result)
		}
		result = *proposed
		if err := putState(b, &result); err != nil {
			return err
		}
		created = true
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return &result, created, nil
}

// InitStateBounded creates a missing key within an exact agent namespace's
// capacity. Existing keys are resolved before scanning capacity, preserving
// replay idempotence. The entire lookup/count/insert shares a write transaction.
func (s *BoltStore) InitStateBounded(proposed *memory.State, maxAgentEntries int) (*memory.State, bool, error) {
	if proposed == nil || strings.TrimSpace(proposed.Key) == "" {
		return nil, false, fmt.Errorf("state key is required")
	}
	if strings.TrimSpace(proposed.Agent) == "" {
		return nil, false, fmt.Errorf("state agent is required")
	}
	if maxAgentEntries < 1 || maxAgentEntries > memory.MaxStateAgentEntries {
		return nil, false, fmt.Errorf("max agent entries must be between 1 and %d", memory.MaxStateAgentEntries)
	}
	var result memory.State
	created := false
	err := s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketState)
		if data := b.Get([]byte(proposed.Key)); data != nil {
			if err := json.Unmarshal(data, &result); err != nil {
				return fmt.Errorf("invalid existing state: %w", err)
			}
			if result.Key != proposed.Key {
				return fmt.Errorf("existing state key does not match stored key")
			}
			if result.Agent != proposed.Agent {
				return fmt.Errorf("state key belongs to another agent")
			}
			return nil
		}
		count := 0
		if err := b.ForEach(func(key, data []byte) error {
			var existing memory.State
			// An undecodable entry cannot safely be assigned to an agent; refusing
			// insertion avoids silently undercounting potentially matching state.
			if err := json.Unmarshal(data, &existing); err != nil {
				return fmt.Errorf("cannot verify state capacity: %w", err)
			}
			if existing.Key != string(key) {
				return fmt.Errorf("cannot verify state capacity: stored state key mismatch")
			}
			if existing.Agent == proposed.Agent {
				count++
				if count >= maxAgentEntries {
					return memory.ErrStateAgentLimit
				}
			}
			return nil
		}); err != nil {
			return err
		}
		result = *proposed
		if err := putState(b, &result); err != nil {
			return err
		}
		created = true
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	return &result, created, nil
}

// SetState stores a state key-value pair. Callers may preset UpdatedAt to
// preserve a historic timestamp (recovery flows); zero-value is stamped with
// time.Now().
func (s *BoltStore) SetState(st *memory.State) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		return putState(tx.Bucket(BucketState), st)
	})
}

// All state writers share the same verification and history transaction.
func putState(b *bolt.Bucket, st *memory.State) error {
	if st.UpdatedAt.IsZero() {
		st.UpdatedAt = time.Now()
	}
	if err := updateVerification(b, st); err != nil {
		return err
	}
	data, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return b.Put([]byte(st.Key), data)
}

// GetState retrieves a state value by key.
func (s *BoltStore) GetState(key string) (*memory.State, error) {
	var st memory.State
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketState)
		data := b.Get([]byte(key))
		if data == nil {
			return ErrNotFound
		}
		return json.Unmarshal(data, &st)
	})
	if err != nil {
		return nil, err
	}
	return &st, nil
}

// DeleteState removes a state key.
func (s *BoltStore) DeleteState(key string) error {
	if strings.HasPrefix(key, historyPrefix) {
		return fmt.Errorf("verification history is read-only")
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketState)
		return b.Delete([]byte(key))
	})
}

// ListState returns all state entries, optionally filtered by agent.
func (s *BoltStore) ListState(agentFilter string) ([]*memory.State, error) {
	var states []*memory.State

	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketState)
		return b.ForEach(func(k, v []byte) error {
			var st memory.State
			if err := json.Unmarshal(v, &st); err != nil {
				log.Printf("store: skipping malformed state entry: %v", err)
				return nil
			}
			// Filter by agent if specified.
			if agentFilter == "" || st.Agent == agentFilter {
				states = append(states, &st)
			}
			return nil
		})
	})

	return states, err
}

// ClearState clears mutable state. Retain attempt IDs so late results cannot
// attach to a new run after a board is cleared.
func (s *BoltStore) ClearState(agentID string) (int, error) {
	var count int
	err := s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketState)
		var keysToDelete [][]byte
		if err := b.ForEach(func(k, v []byte) error {
			if strings.HasPrefix(string(k), historyPrefix) {
				return nil
			}
			if agentID != "" {
				var st memory.State
				if json.Unmarshal(v, &st) != nil || st.Agent != agentID {
					return nil
				}
			}
			keysToDelete = append(keysToDelete, k)
			return nil
		}); err != nil {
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

	return count, err
}

// CleanupStaleState removes agent-specific state entries older than maxAge.
// Global state (no agent) is preserved.
func (s *BoltStore) CleanupStaleState(maxAge time.Duration) (int, error) {
	if maxAge <= 0 {
		return 0, nil // 0 (or less) disables pruning: retain state forever
	}
	var count int
	var keysToDelete [][]byte
	cutoff := time.Now().Add(-maxAge)

	// Staleness is judged per AGENT, not per entry: an agent (or session —
	// sessions store their counters agent-scoped too) is stale only when its
	// NEWEST entry is older than the cutoff. Judging per entry would prune
	// write-once keys like startedAt out from under a live session whose
	// other keys are still being refreshed.
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketState)

		newest := map[string]time.Time{}
		if err := b.ForEach(func(k, v []byte) error {
			var st memory.State
			if err := json.Unmarshal(v, &st); err != nil {
				return nil // malformed entries are handled in the next pass
			}
			if st.Agent != "" && st.UpdatedAt.After(newest[st.Agent]) {
				newest[st.Agent] = st.UpdatedAt
			}
			return nil
		}); err != nil {
			return err
		}

		return b.ForEach(func(k, v []byte) error {
			var st memory.State
			if err := json.Unmarshal(v, &st); err != nil {
				log.Printf("store: skipping malformed state entry: %v", err)
				return nil
			}
			// Only clean up agent-specific state belonging to stale agents.
			if st.Agent != "" && newest[st.Agent].Before(cutoff) {
				keysToDelete = append(keysToDelete, k)
			}
			return nil
		})
	})
	if err != nil {
		return 0, err
	}

	// Then delete them.
	err = s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketState)
		for _, k := range keysToDelete {
			if err := b.Delete(k); err != nil {
				return err
			}
			count++
		}
		return nil
	})

	return count, err
}
