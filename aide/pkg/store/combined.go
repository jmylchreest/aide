// Package store provides storage backends for aide.
// This file implements a combined store that writes to both bbolt and bleve search.
// CombinedStore implements the Store interface, delegating non-memory operations
// to BoltStore and adding bleve full-text search for memory operations.
package store

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/instinct"
	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/observe"
)

// Verify CombinedStore implements Store at compile time.
var _ Store = (*CombinedStore)(nil)

// CombinedStore wraps both BoltStore and SearchStore for consistent memory operations.
// It implements the full Store interface so it can be used as a drop-in replacement
// for BoltStore in any context that expects store.Store.
type CombinedStore struct {
	// Serialize memory mutations with individual rebuild batches.
	memoryMu sync.RWMutex
	bolt     *BoltStore
	search   *SearchStore
}

// NewCombinedStore creates a store that writes memories to both bbolt and search index.
func NewCombinedStore(dbPath string) (*CombinedStore, error) {
	return NewCombinedStoreWithTimeout(dbPath, DefaultBoltLockTimeout)
}

// NewCombinedStoreWithTimeout is NewCombinedStore with an explicit bolt lock
// timeout. See NewBoltStoreWithTimeout.
func NewCombinedStoreWithTimeout(dbPath string, lockTimeout time.Duration) (*CombinedStore, error) {
	bolt, err := NewBoltStoreWithTimeout(dbPath, lockTimeout)
	if err != nil {
		return nil, err
	}

	// Search index path is alongside the bolt db
	searchPath := GetSearchPath(dbPath)
	search, err := NewSearchStore(SearchConfig{Path: searchPath})
	if err != nil {
		bolt.Close()
		return nil, err
	}

	cs := &CombinedStore{
		bolt:   bolt,
		search: search,
	}

	if err := cs.ensureSearchMapping(); err != nil {
		search.Close()
		bolt.Close()
		return nil, err
	}

	return cs, nil
}

// Bolt returns the underlying BoltStore. Used by code that needs direct
// access to bbolt-only operations (observe sink, schema migrations).
func (c *CombinedStore) Bolt() *BoltStore { return c.bolt }

// --- Observe Event Operations (delegated to BoltStore) ---

func (c *CombinedStore) AddObserveEvent(e *observe.Event) error {
	return c.bolt.AddObserveEvent(e)
}
func (c *CombinedStore) AddObserveEvents(events []*observe.Event) ([]bool, error) {
	return c.bolt.AddObserveEvents(events)
}
func (c *CombinedStore) ListObserveEvents(f ObserveFilter) ([]*observe.Event, error) {
	return c.bolt.ListObserveEvents(f)
}
func (c *CombinedStore) CleanupObserveEvents(maxAge time.Duration) (int, error) {
	return c.bolt.CleanupObserveEvents(maxAge)
}

// --- Instinct Proposal Operations (delegated to BoltStore) ---

func (c *CombinedStore) AddInstinctProposal(p *instinct.Proposal) error {
	return c.bolt.AddInstinctProposal(p)
}
func (c *CombinedStore) GetInstinctProposal(id string) (*instinct.Proposal, error) {
	return c.bolt.GetInstinctProposal(id)
}
func (c *CombinedStore) ListInstinctProposals(f InstinctFilter) ([]*instinct.Proposal, error) {
	return c.bolt.ListInstinctProposals(f)
}
func (c *CombinedStore) UpdateInstinctProposalStatus(id string, status instinct.Status, reason string, acceptedMemoryID string) (*instinct.Proposal, error) {
	return c.bolt.UpdateInstinctProposalStatus(id, status, reason, acceptedMemoryID)
}
func (c *CombinedStore) CleanupInstinctProposals(rejectedTTL time.Duration) (int, int, error) {
	return c.bolt.CleanupInstinctProposals(rejectedTTL)
}

// ensureSearchMapping checks if the search index mapping has changed and rebuilds if needed.
func (c *CombinedStore) ensureSearchMapping() error {
	m, err := buildIndexMapping()
	if err != nil {
		return err
	}
	hash := MappingHash(m)
	stored, err := c.bolt.GetMeta("search_mapping_hash")
	if err == nil && hash == stored {
		count, err := c.bolt.memoryCount()
		if err != nil {
			return err
		}
		indexed, err := c.search.Count()
		if err != nil {
			return err
		}
		if indexed == uint64(count) {
			orphans, err := c.orphanMemoryIDs(context.Background())
			if err != nil {
				return err
			}
			if len(orphans) == 0 {
				return nil
			}
		}
		log.Printf("store: rebuilding memory index (%d indexed, %d stored)", indexed, count)
	} else if err == nil {
		log.Printf("store: search mapping changed, rebuilding index")
	}
	if err := c.search.Clear(); err != nil {
		return err
	}
	if err := c.SyncSearchIndex(); err != nil {
		return err
	}
	return c.bolt.SetMeta("search_mapping_hash", hash)
}

// Close closes both stores.
func (c *CombinedStore) Close() error {
	c.search.Close()
	return c.bolt.Close()
}

// --- Memory Operations (dual-write to bolt + bleve) ---

// AddMemory stores a memory in both bbolt and search index.
func (c *CombinedStore) AddMemory(m *memory.Memory) error {
	c.memoryMu.Lock()
	defer c.memoryMu.Unlock()
	if err := c.bolt.AddMemory(m); err != nil {
		return err
	}
	// Search index failure is non-fatal - log but continue
	if err := c.search.IndexMemory(m); err != nil {
		log.Printf("store: search index failed for memory %s: %v", m.ID, err)
	}
	return nil
}

// UpdateMemory updates a memory in both bbolt and search index.
func (c *CombinedStore) UpdateMemory(m *memory.Memory) error {
	c.memoryMu.Lock()
	defer c.memoryMu.Unlock()
	if err := c.bolt.UpdateMemory(m); err != nil {
		return err
	}
	// Re-index in search (delete + re-add)
	if err := c.search.DeleteMemory(m.ID); err != nil {
		log.Printf("store: search delete failed for memory %s: %v", m.ID, err)
	}
	if err := c.search.IndexMemory(m); err != nil {
		log.Printf("store: search re-index failed for memory %s: %v", m.ID, err)
	}
	return nil
}

// DeleteMemory removes a memory from both stores.
func (c *CombinedStore) DeleteMemory(id string) error {
	c.memoryMu.Lock()
	defer c.memoryMu.Unlock()
	if err := c.bolt.DeleteMemory(id); err != nil {
		return err
	}
	if err := c.search.DeleteMemory(id); err != nil {
		log.Printf("store: search delete failed for memory %s: %v", id, err)
	}
	return nil
}

// GetMemory retrieves a memory by ID from bbolt.
func (c *CombinedStore) GetMemory(id string) (*memory.Memory, error) {
	return c.bolt.GetMemory(id)
}

// ListMemories returns memories from bbolt (source of truth).
func (c *CombinedStore) ListMemories(opts memory.SearchOptions) ([]*memory.Memory, error) {
	return c.bolt.ListMemories(opts)
}

// SearchMemories performs full-text search using bleve, returning []*memory.Memory
// to satisfy the Store interface. Falls back to bolt substring search on error.
// Default exclusions apply before counting hits toward the limit.
func (c *CombinedStore) SearchMemories(query string, limit int) ([]*memory.Memory, error) {
	return c.searchMemories(query, limit, nil)
}

func (c *CombinedStore) searchMemories(query string, limit int, exclude []string) ([]*memory.Memory, error) {
	hits, err := c.SearchMemoriesWithScore(query, limit, exclude)
	if err != nil {
		return nil, err
	}
	out := make([]*memory.Memory, 0, len(hits))
	for _, hit := range hits {
		out = append(out, hit.Memory)
	}
	return out, nil
}

func (c *CombinedStore) SearchMemoriesUnfiltered(query string, limit int) ([]*memory.Memory, error) {
	return c.searchMemories(query, limit, []string{})
}

// SearchMemoriesWithScore pages ranked hits until the requested number of
// eligible records is reached. Bolt holds the authoritative tags.
func (c *CombinedStore) SearchMemoriesWithScore(query string, limit int, exclude []string) ([]SearchResult, error) {
	return c.SearchMemoriesInCategory(query, limit, exclude, "")
}

func (c *CombinedStore) SearchMemoriesInCategory(query string, limit int, exclude []string, category string) ([]SearchResult, error) {
	c.memoryMu.RLock()
	defer c.memoryMu.RUnlock()
	if limit <= 0 {
		limit = 10
	}
	if exclude == nil {
		exclude = memory.DefaultExcludeTags
	}
	seenSessions := make(map[string]bool)
	var out []SearchResult
	pageSize := min(max(limit, 16), 128)
	for offset := 0; ; offset += pageSize {
		hits, err := c.search.searchPage(query, pageSize, offset, category)
		if err != nil {
			return c.bolt.SearchMemoriesInCategory(query, limit, exclude, category)
		}
		for _, hit := range hits {
			m, err := c.bolt.GetMemory(hit.ID)
			if err == ErrNotFound {
				continue
			}
			if err != nil {
				return nil, err
			}
			if (category != "" && string(m.Category) != category) || memory.HasAnyTag(m.Tags, exclude) {
				continue
			}
			if m.Category == memory.CategorySession {
				if seenSessions[m.Content] {
					continue
				}
				seenSessions[m.Content] = true
			}
			hit.Memory = m
			out = append(out, hit)
			if len(out) == limit {
				return out, nil
			}
		}
		if len(hits) < pageSize {
			return out, nil
		}
	}
}

type ScoredMemorySearcher interface {
	SearchMemoriesInCategory(string, int, []string, string) ([]SearchResult, error)
	SearchMemoriesWithScore(string, int, []string) ([]SearchResult, error)
}

// ClearMemories removes all memories from both stores.
func (c *CombinedStore) ClearMemories() (int, error) {
	c.memoryMu.Lock()
	defer c.memoryMu.Unlock()
	count, err := c.bolt.ClearMemories()
	if err != nil {
		return count, err
	}
	if err := c.search.Clear(); err != nil {
		log.Printf("store: search index clear failed: %v", err)
	}
	return count, nil
}

// TouchMemory increments AccessCount and updates LastAccessed for the given memory IDs.
func (c *CombinedStore) TouchMemory(ids []string) (int, error) {
	return c.bolt.TouchMemory(ids)
}

// SyncSearchIndex rebuilds the search index from bbolt (for recovery/migration).
func (c *CombinedStore) SyncSearchIndex() error {
	_, err := c.ReindexMemories(context.Background())
	return err
}

// ReindexMemories refreshes existing documents in place. Queries and writes
// can run between batches. A retry safely revisits any completed batches.
func (c *CombinedStore) ReindexMemories(ctx context.Context) (uint64, error) {
	opts := memory.SearchOptions{Limit: 128, IncludeAll: true}
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		c.memoryMu.Lock()
		page, err := c.bolt.ListMemories(opts)
		if err == nil && len(page) > 0 {
			err = c.search.Reindex(page)
		}
		c.memoryMu.Unlock()
		if err != nil {
			return 0, err
		}
		if len(page) < opts.Limit {
			break
		}
		opts.AfterID = page[len(page)-1].ID
	}
	c.memoryMu.Lock()
	defer c.memoryMu.Unlock()
	ids, err := c.orphanMemoryIDs(ctx)
	if err != nil {
		return 0, err
	}
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if err := c.search.DeleteMemory(id); err != nil {
			return 0, err
		}
	}
	return c.search.Count()
}

// CheckMemorySearch compares counts under the same lock as dual writes.
// Release the lock before the existing batched repair takes it per page.
func (c *CombinedStore) CheckMemorySearch(ctx context.Context) error {
	c.memoryMu.RLock()
	stored, err := c.bolt.memoryCount()
	if err != nil {
		c.memoryMu.RUnlock()
		return err
	}
	indexed, err := c.search.Count()
	c.memoryMu.RUnlock()
	if err != nil || indexed == uint64(stored) {
		return err
	}
	log.Printf("store: memory index drift (%d records, %d documents)", stored, indexed)
	_, err = c.ReindexMemories(ctx)
	return err
}

// SearchCount returns the number of documents in the search index.
func (c *CombinedStore) SearchCount() (uint64, error) {
	c.memoryMu.RLock()
	defer c.memoryMu.RUnlock()
	return c.search.Count()
}

// --- State Operations (delegated to BoltStore) ---

func (c *CombinedStore) InitState(st *memory.State) (*memory.State, bool, error) {
	return c.bolt.InitState(st)
}

func (c *CombinedStore) CompleteTool(tool, session, agent string) ([]*memory.State, error) {
	return c.bolt.CompleteTool(tool, session, agent)
}

func (c *CombinedStore) IncrementState(key, agent string) (*memory.State, error) {
	return c.bolt.IncrementState(key, agent)
}

func (c *CombinedStore) InitStateBounded(st *memory.State, maxAgentEntries int) (*memory.State, bool, error) {
	return c.bolt.InitStateBounded(st, maxAgentEntries)
}

func (c *CombinedStore) SetState(st *memory.State) error            { return c.bolt.SetState(st) }
func (c *CombinedStore) GetState(key string) (*memory.State, error) { return c.bolt.GetState(key) }
func (c *CombinedStore) DeleteState(key string) error               { return c.bolt.DeleteState(key) }
func (c *CombinedStore) ListState(agentFilter string) ([]*memory.State, error) {
	return c.bolt.ListState(agentFilter)
}
func (c *CombinedStore) ClearState(agentID string) (int, error) { return c.bolt.ClearState(agentID) }
func (c *CombinedStore) CleanupStaleState(maxAge time.Duration) (int, error) {
	return c.bolt.CleanupStaleState(maxAge)
}
func (c *CombinedStore) PruneCompletedTasks(maxAge time.Duration) (int, error) {
	return c.bolt.PruneCompletedTasks(maxAge)
}

// --- Decision Operations (delegated to BoltStore) ---

func (c *CombinedStore) SetDecision(d *memory.Decision) error { return c.bolt.SetDecision(d) }
func (c *CombinedStore) GetDecision(topic string) (*memory.Decision, error) {
	return c.bolt.GetDecision(topic)
}
func (c *CombinedStore) ListDecisions() ([]*memory.Decision, error) { return c.bolt.ListDecisions() }
func (c *CombinedStore) GetDecisionHistory(topic string) ([]*memory.Decision, error) {
	return c.bolt.GetDecisionHistory(topic)
}
func (c *CombinedStore) DeleteDecision(topic string) (int, error) {
	return c.bolt.DeleteDecision(topic)
}
func (c *CombinedStore) ClearDecisions() (int, error) { return c.bolt.ClearDecisions() }

// --- Tombstone Operations (delegated to BoltStore) ---

func (c *CombinedStore) AddTombstone(t *memory.Tombstone) error { return c.bolt.AddTombstone(t) }
func (c *CombinedStore) GetTombstone(kind, id string) (*memory.Tombstone, error) {
	return c.bolt.GetTombstone(kind, id)
}
func (c *CombinedStore) ListTombstones() ([]*memory.Tombstone, error) {
	return c.bolt.ListTombstones()
}
func (c *CombinedStore) DeleteTombstone(kind, id string) error {
	return c.bolt.DeleteTombstone(kind, id)
}

// --- Message Operations (delegated to BoltStore) ---

func (c *CombinedStore) AddMessage(m *memory.Message) error { return c.bolt.AddMessage(m) }
func (c *CombinedStore) GetMessages(agentID string) ([]*memory.Message, error) {
	return c.bolt.GetMessages(agentID)
}
func (c *CombinedStore) AckMessage(messageID uint64, agentID string) error {
	return c.bolt.AckMessage(messageID, agentID)
}
func (c *CombinedStore) PruneMessages() (int, error) { return c.bolt.PruneMessages() }

// --- Task Operations (delegated to BoltStore) ---

func (c *CombinedStore) CreateTask(t *memory.Task) error { return c.bolt.CreateTask(t) }
func (c *CombinedStore) GetTask(id string) (*memory.Task, error) {
	return c.bolt.GetTask(id)
}
func (c *CombinedStore) ListTasks(status memory.TaskStatus) ([]*memory.Task, error) {
	return c.bolt.ListTasks(status)
}
func (c *CombinedStore) HandoffTask(h memory.TaskHandoff) (*memory.Task, error) {
	return c.bolt.HandoffTask(h)
}

func (c *CombinedStore) ClaimTaskInWorktree(taskID, agentID, worktree string) (*memory.Task, error) {
	return c.bolt.ClaimTaskInWorktree(taskID, agentID, worktree)
}
func (c *CombinedStore) CompleteClaim(taskID, result, token string) error {
	return c.bolt.CompleteClaim(taskID, result, token)
}
func (c *CombinedStore) ClaimTask(taskID, agentID string) (*memory.Task, error) {
	return c.bolt.ClaimTask(taskID, agentID)
}
func (c *CombinedStore) CompleteTask(taskID, result string) error {
	return c.bolt.CompleteTask(taskID, result)
}
func (c *CombinedStore) UpdateTask(t *memory.Task) error { return c.bolt.UpdateTask(t) }
func (c *CombinedStore) DeleteTask(id string) error      { return c.bolt.DeleteTask(id) }
func (c *CombinedStore) ClearTasks(status memory.TaskStatus) (int, error) {
	return c.bolt.ClearTasks(status)
}

// --- Token Event Operations (read-only view, delegated to BoltStore) ---

func (c *CombinedStore) ListTokenEvents(sessionID string, limit int, since, until time.Time) ([]*memory.TokenEvent, error) {
	return c.bolt.ListTokenEvents(sessionID, limit, since, until)
}
func (c *CombinedStore) TokenStats(sessionID string, since, until time.Time) (*memory.TokenStats, error) {
	return c.bolt.TokenStats(sessionID, since, until)
}
func (c *CombinedStore) CleanupTokenEvents(maxAge time.Duration) (int, error) {
	return c.bolt.CleanupTokenEvents(maxAge)
}

func (c *CombinedStore) AcceptInstinctProposal(id, content string, supersedes []string) (*memory.Memory, error) {
	c.memoryMu.Lock()
	defer c.memoryMu.Unlock()
	m, err := c.bolt.AcceptInstinctProposal(id, content, supersedes)
	if err != nil {
		return nil, err
	}
	// Rebuild affected index entries on retry if the process stopped after commit.
	ids := []string{m.ID}
	for _, tag := range m.Tags {
		if list, ok := strings.CutPrefix(tag, "supersedes:"); ok {
			ids = append(ids, strings.Split(list, ",")...)
		}
	}
	for _, id := range ids {
		current, err := c.bolt.GetMemory(id)
		if err == ErrNotFound {
			continue
		}
		if err != nil {
			return nil, err
		}
		if err := c.search.IndexMemory(current); err != nil {
			return nil, err
		}
	}
	return m, nil
}
