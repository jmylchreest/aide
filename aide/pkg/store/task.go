package store

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/oklog/ulid/v2"
	bolt "go.etcd.io/bbolt"
)

// Keep the verifier in the task row so claim and completion each need only
// one transaction. Ordinary readers decode memory.Task and skip this field.
type taskRecord struct {
	memory.Task
	ClaimDigest []byte `json:"claimDigest,omitempty"`
}

// AddTask creates a new task. If the task has no ID, one is generated automatically.
func (s *BoltStore) AddTask(t *memory.Task) error {
	if t.ID == "" {
		t.ID = ulid.Make().String()
	}
	if t.CreatedAt.IsZero() {
		t.CreatedAt = time.Now()
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketTasks)
		if t.Attempt != "" || b.Get([]byte(t.ID)) != nil {
			return fmt.Errorf("new task must be unbound and unique")
		}
		data, err := json.Marshal(t)
		if err != nil {
			return err
		}
		return b.Put([]byte(t.ID), data)
	})
}

// CreateTask is an alias for AddTask.
func (s *BoltStore) CreateTask(t *memory.Task) error {
	return s.AddTask(t)
}

// GetTask retrieves a task by ID.
func (s *BoltStore) GetTask(id string) (*memory.Task, error) {
	var t memory.Task
	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketTasks)
		data := b.Get([]byte(id))
		if data == nil {
			return ErrNotFound
		}
		return json.Unmarshal(data, &t)
	})
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// ClaimTask atomically claims a task for an agent.
func (s *BoltStore) ClaimTask(taskID, agentID string) (*memory.Task, error) {
	return s.ClaimTaskInWorktree(taskID, agentID, "")
}

// ClaimTaskInWorktree stores the checkout in the same write as the claim.
func (s *BoltStore) ClaimTaskInWorktree(taskID, agentID, worktree string) (*memory.Task, error) {
	return s.transitionTask(taskID, agentID, worktree, nil)
}

func (s *BoltStore) transitionTask(taskID, agentID, worktree string, h *memory.TaskHandoff) (*memory.Task, error) {
	var task taskRecord
	err := s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketTasks)
		data := b.Get([]byte(taskID))
		if data == nil {
			return ErrNotFound
		}

		if err := json.Unmarshal(data, &task); err != nil {
			return err
		}

		if task.Status != memory.TaskStatusPending {
			return ErrAlreadyClaimed
		}

		if h != nil {
			if err := s.validateHandoff(tx, &task.Task, *h); err != nil {
				return err
			}
		} else if task.Attempt != "" {
			return fmt.Errorf("verified task requires a revision-bound claim")
		}
		if h == nil || !h.Release {
			if worktree != "" {
				task.Worktree = worktree
			}
			var secret [32]byte
			if _, err := rand.Read(secret[:]); err != nil {
				return err
			}
			task.ClaimToken = base64.RawURLEncoding.EncodeToString(secret[:])
			digest := sha256.Sum256([]byte(task.ClaimToken))
			task.ClaimDigest = digest[:]
			task.Status = memory.TaskStatusClaimed
			task.ClaimedBy = agentID
			task.ClaimedAt = time.Now()
		}

		data, err := json.Marshal(task)
		if err != nil {
			return err
		}
		return b.Put([]byte(taskID), data)
	})

	if err != nil {
		return nil, err
	}
	return &task.Task, nil
}

// CompleteTask supports direct completion of unclaimed standalone tasks.
func (s *BoltStore) CompleteTask(taskID, result string) error {
	return s.CompleteClaim(taskID, result, "")
}

// CompleteClaim consumes the winner's proof exactly once. A retry cannot
// replace the result or move the timestamp, even with the original token.
func (s *BoltStore) CompleteClaim(taskID, result, token string) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketTasks)
		data := b.Get([]byte(taskID))
		if data == nil {
			return ErrNotFound
		}

		var task taskRecord
		if err := json.Unmarshal(data, &task); err != nil {
			return err
		}

		switch task.Status {
		case memory.TaskStatusDone:
			return fmt.Errorf("task already completed")
		case memory.TaskStatusClaimed:
			if len(task.ClaimDigest) == 0 {
				return fmt.Errorf("task predates claim tokens, reconcile and re-create the task before retrying")
			}
			digest := sha256.Sum256([]byte(token))
			if token == "" || subtle.ConstantTimeCompare(task.ClaimDigest, digest[:]) != 1 {
				return fmt.Errorf("completion requires the winning claim token")
			}
		case memory.TaskStatusPending:
			if task.ParentSessionID != "" || task.Attempt != "" || token != "" {
				return fmt.Errorf("claim the task before completing it")
			}
		default:
			return fmt.Errorf("cannot complete a task in status %q", task.Status)
		}
		task.ClaimDigest = nil
		task.Status = memory.TaskStatusDone
		task.CompletedAt = time.Now()
		task.Result = result

		data, err := json.Marshal(task)
		if err != nil {
			return err
		}
		return b.Put([]byte(taskID), data)
	})
}

// UpdateTask updates an existing task.
func (s *BoltStore) UpdateTask(t *memory.Task) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketTasks)
		current := b.Get([]byte(t.ID))
		if current == nil {
			return ErrNotFound
		}
		var saved memory.Task
		if err := json.Unmarshal(current, &saved); err != nil {
			return err
		}
		if saved.Status == memory.TaskStatusDone || saved.Status == memory.TaskStatusClaimed ||
			t.Status == memory.TaskStatusDone || t.Status == memory.TaskStatusClaimed || saved.ParentSessionID != t.ParentSessionID {
			return fmt.Errorf("use task claim and completion for ownership transitions")
		}
		if saved.Attempt != "" || t.Attempt != "" {
			return fmt.Errorf("use a verified handoff to change a bound task")
		}
		data, err := json.Marshal(t)
		if err != nil {
			return err
		}
		return b.Put([]byte(t.ID), data)
	})
}

// ListTasks returns tasks matching the given status.
func (s *BoltStore) ListTasks(status memory.TaskStatus) ([]*memory.Task, error) {
	var tasks []*memory.Task

	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketTasks)
		return b.ForEach(func(k, v []byte) error {
			var t memory.Task
			if err := json.Unmarshal(v, &t); err != nil {
				log.Printf("store: skipping malformed task entry: %v", err)
				return nil
			}
			if status == "" || t.Status == status {
				tasks = append(tasks, &t)
			}
			return nil
		})
	})

	return tasks, err
}

// DeleteTask removes a task by ID.
func (s *BoltStore) DeleteTask(id string) error {
	return s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketTasks)
		return b.Delete([]byte(id))
	})
}

// PruneCompletedTasks removes done tasks whose CompletedAt is older than
// maxAge. Pending/claimed/blocked tasks are never pruned — they may still
// be wanted regardless of age. Returns count deleted.
func (s *BoltStore) PruneCompletedTasks(maxAge time.Duration) (int, error) {
	if maxAge <= 0 {
		return 0, nil // 0 (or less) disables pruning: retain done tasks forever
	}
	cutoff := time.Now().Add(-maxAge)
	var deleted int
	var keysToDelete [][]byte

	err := s.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketTasks)
		return b.ForEach(func(k, v []byte) error {
			var t memory.Task
			if err := json.Unmarshal(v, &t); err != nil {
				log.Printf("store: skipping malformed task entry: %v", err)
				return nil
			}
			if t.Status != memory.TaskStatusDone {
				return nil
			}
			// Defensive: a done task missing CompletedAt is treated as
			// "old enough" — better to prune than to leak indefinitely.
			if t.CompletedAt.IsZero() || t.CompletedAt.Before(cutoff) {
				keysToDelete = append(keysToDelete, k)
			}
			return nil
		})
	})
	if err != nil {
		return 0, err
	}
	if len(keysToDelete) == 0 {
		return 0, nil
	}
	err = s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketTasks)
		for _, k := range keysToDelete {
			if err := b.Delete(k); err != nil {
				return err
			}
			deleted++
		}
		return nil
	})
	return deleted, err
}

// ClearTasks removes tasks matching the given status.
// If status is empty, removes all tasks.
func (s *BoltStore) ClearTasks(status memory.TaskStatus) (int, error) {
	var deleted int

	err := s.db.Update(func(tx *bolt.Tx) error {
		b := tx.Bucket(BucketTasks)

		// Collect keys to delete (can't delete while iterating)
		var keysToDelete [][]byte
		err := b.ForEach(func(k, v []byte) error {
			if status == "" {
				keysToDelete = append(keysToDelete, k)
				return nil
			}

			var t memory.Task
			if err := json.Unmarshal(v, &t); err != nil {
				return nil // skip malformed
			}
			if t.Status == status {
				keysToDelete = append(keysToDelete, k)
			}
			return nil
		})
		if err != nil {
			return err
		}

		// Delete collected keys
		for _, k := range keysToDelete {
			if err := b.Delete(k); err != nil {
				return err
			}
			deleted++
		}
		return nil
	})

	return deleted, err
}
