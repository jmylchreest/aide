package main

import (
	"fmt"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/grpcapi"
	"github.com/jmylchreest/aide/aide/pkg/grpcapi/adapter"
	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/store"
	"google.golang.org/protobuf/proto"
)

// =============================================================================
// Memory Operations
// =============================================================================

func (b *Backend) AddMemory(content, category string, tags []string) (*memory.Memory, error) {
	ctx, cancel := b.rpcCtx()
	defer cancel()

	if b.useGRPC {
		resp, err := b.grpcClient.Memory.Add(ctx, &grpcapi.MemoryAddRequest{
			Content:  content,
			Category: category,
			Tags:     tags,
		})
		if err != nil {
			return nil, err
		}
		return adapter.ProtoToMemory(resp.Memory), nil
	}

	mem := &memory.Memory{
		Content:  content,
		Category: memory.Category(category),
		Tags:     tags,
	}
	if err := b.store.AddMemory(mem); err != nil {
		return nil, err
	}
	return mem, nil
}

func (b *Backend) SearchMemories(query string, limit int) ([]*memory.Memory, error) {
	ctx, cancel := b.rpcCtx()
	defer cancel()

	if b.useGRPC {
		resp, err := b.grpcClient.Memory.Search(ctx, &grpcapi.MemorySearchRequest{
			Query: query,
			Limit: int32(limit),
		})
		if err != nil {
			return nil, err
		}
		return adapter.ProtoToMemories(resp.Memories), nil
	}

	return b.store.SearchMemories(query, limit)
}

// SearchResult wraps a memory with its search score.
type SearchResult struct {
	Memory *memory.Memory
	Score  float64
}

// SearchMemoriesWithScore returns search results with relevance scores.
// The daemon returns the scores computed by its underlying store.
// When using direct DB, it uses CombinedStore's bleve-backed scored search.
// excludeTags filters out memories with any of the given tags (nil = DefaultExcludeTags).
func (b *Backend) SearchMemoriesWithScore(query string, limit int, minScore float64, excludeTags []string) ([]SearchResult, error) {
	return b.searchMemoriesWithScore(query, limit, minScore, excludeTags, "")
}

func (b *Backend) searchMemoriesWithScore(query string, limit int, minScore float64, excludeTags []string, category string) ([]SearchResult, error) {
	ctx, cancel := b.rpcCtx()
	defer cancel()

	var results []SearchResult
	if b.useGRPC {
		resp, err := b.grpcClient.Memory.Search(ctx, &grpcapi.MemorySearchRequest{Query: query, Category: category, Limit: int32(limit), ExcludeTags: excludeTags, IncludeAll: excludeTags != nil && len(excludeTags) == 0})
		if err != nil {
			return nil, err
		}
		if category != "" && !resp.SupportsCategoryFilter {
			return nil, fmt.Errorf("daemon does not support category-filtered search; restart it with the current aide binary")
		}
		if !resp.SupportsSearchOptions && (minScore > 0 || excludeTags != nil) {
			return nil, fmt.Errorf("daemon does not support scored or filtered search; restart it with the current aide binary")
		}
		for i, m := range resp.Memories {
			var score float64
			if i < len(resp.Scores) {
				score = resp.Scores[i]
			}
			if score >= minScore {
				results = append(results, SearchResult{Memory: adapter.ProtoToMemory(m), Score: score})
			}
		}
		return results, nil
	}
	searcher, ok := b.store.(store.ScoredMemorySearcher)
	if !ok {
		return nil, fmt.Errorf("backend does not support scored memory search")
	}
	hits, err := searcher.SearchMemoriesInCategory(query, limit, excludeTags, category)
	if err != nil {
		return nil, err
	}
	for _, hit := range hits {
		if hit.Score >= minScore {
			results = append(results, SearchResult{Memory: hit.Memory, Score: hit.Score})
		}
	}
	return results, nil
}

// ListMemories returns memories matching the given category.
// opts allows optional overrides (ExcludeTags, IncludeAll, etc.). If nil, defaults apply.
func (b *Backend) ListMemories(category string, limit int, opts *memory.SearchOptions) ([]*memory.Memory, error) {
	ctx, cancel := b.rpcCtx()
	defer cancel()

	if b.useGRPC {
		resp, err := b.grpcClient.Memory.List(ctx, &grpcapi.MemoryListRequest{
			Category: category,
			Limit:    int32(limit),
		})
		if err != nil {
			return nil, err
		}
		memories := adapter.ProtoToMemories(resp.Memories)
		// Apply exclude-tag filtering for gRPC results
		if opts != nil && opts.IncludeAll {
			return memories, nil
		}
		excludeTags := memory.DefaultExcludeTags
		if opts != nil && opts.ExcludeTags != nil {
			excludeTags = opts.ExcludeTags
		}
		return memory.FilterMemories(memories, excludeTags), nil
	}

	searchOpts := memory.SearchOptions{
		Category: memory.Category(category),
		Limit:    limit,
	}
	if opts != nil {
		searchOpts.ExcludeTags = opts.ExcludeTags
		searchOpts.IncludeAll = opts.IncludeAll
	}
	return b.store.ListMemories(searchOpts)
}

// UpdateMemoryTags adds and/or removes tags from a memory.
// Returns the updated memory.
func (b *Backend) UpdateMemoryTags(id string, addTags, removeTags []string) (*memory.Memory, error) {
	ctx, cancel := b.rpcCtx()
	defer cancel()

	// Get existing memory
	var m *memory.Memory
	if b.useGRPC {
		resp, err := b.grpcClient.Memory.Get(ctx, &grpcapi.MemoryGetRequest{Id: id})
		if err != nil {
			return nil, fmt.Errorf("memory not found: %w", err)
		}
		m = adapter.ProtoToMemory(resp.Memory)
		if m == nil {
			return nil, fmt.Errorf("memory not found: server returned nil for id %s", id)
		}
	} else {
		var err error
		m, err = b.store.GetMemory(id)
		if err != nil {
			return nil, fmt.Errorf("memory not found: %w", err)
		}
	}

	// Build new tag set
	tagSet := make(map[string]bool)
	for _, t := range m.Tags {
		tagSet[t] = true
	}
	for _, t := range removeTags {
		delete(tagSet, t)
	}
	for _, t := range addTags {
		tagSet[t] = true
	}

	// Convert back to slice
	newTags := make([]string, 0, len(tagSet))
	for t := range tagSet {
		newTags = append(newTags, t)
	}
	m.Tags = newTags
	m.UpdatedAt = time.Now()

	// Update via appropriate backend
	if b.useGRPC {
		// gRPC has no native update — delete and re-add (preserves content/category)
		if _, err := b.grpcClient.Memory.Delete(ctx, &grpcapi.MemoryDeleteRequest{Id: m.ID}); err != nil {
			return nil, fmt.Errorf("failed to delete old memory for tag update: %w", err)
		}
		resp, err := b.grpcClient.Memory.Add(ctx, &grpcapi.MemoryAddRequest{
			Content:  m.Content,
			Category: string(m.Category),
			Tags:     m.Tags,
		})
		if err != nil {
			return nil, fmt.Errorf("failed to re-add memory with updated tags: %w", err)
		}
		return adapter.ProtoToMemory(resp.Memory), nil
	}

	if err := b.store.UpdateMemory(m); err != nil {
		return nil, err
	}
	return m, nil
}

func (b *Backend) GetMemory(id string) (*memory.Memory, error) {
	if b.useGRPC {
		ctx, cancel := b.rpcCtx()
		defer cancel()
		resp, err := b.grpcClient.Memory.Get(ctx, &grpcapi.MemoryGetRequest{Id: id})
		if err != nil {
			return nil, err
		}
		return adapter.ProtoToMemory(resp.Memory), nil
	}
	return b.store.GetMemory(id)
}

func (b *Backend) DeleteMemory(id string) error {
	ctx, cancel := b.rpcCtx()
	defer cancel()

	if b.useGRPC {
		_, err := b.grpcClient.Memory.Delete(ctx, &grpcapi.MemoryDeleteRequest{Id: id})
		return err
	}

	return b.store.DeleteMemory(id)
}

func (b *Backend) ClearMemories() (int, error) {
	ctx, cancel := b.rpcCtx()
	defer cancel()

	if b.useGRPC {
		resp, err := b.grpcClient.Memory.Clear(ctx, &grpcapi.MemoryClearRequest{})
		if err != nil {
			return 0, err
		}
		return int(resp.Count), nil
	}

	return b.store.ClearMemories()
}

// =============================================================================
// State Operations
// =============================================================================

func (b *Backend) GetState(key, agentID string) (*memory.State, error) {
	ctx, cancel := b.rpcCtx()
	defer cancel()

	if b.useGRPC {
		resp, err := b.grpcClient.State.Get(ctx, &grpcapi.StateGetRequest{
			Key:     key,
			AgentId: agentID,
		})
		if err != nil {
			return nil, err
		}
		if !resp.Found {
			return nil, store.ErrNotFound
		}
		return adapter.ProtoToState(resp.State), nil
	}

	fullKey := key
	if agentID != "" {
		fullKey = fmt.Sprintf("agent:%s:%s", agentID, key)
	}
	return b.store.GetState(fullKey)
}

func (b *Backend) SetState(key, value, agentID string) error {
	ctx, cancel := b.rpcCtx()
	defer cancel()

	if b.useGRPC {
		_, err := b.grpcClient.State.Set(ctx, &grpcapi.StateSetRequest{
			Key:     key,
			Value:   value,
			AgentId: agentID,
		})
		return err
	}

	fullKey := key
	if agentID != "" {
		fullKey = fmt.Sprintf("agent:%s:%s", agentID, key)
	}
	st := &memory.State{
		Key:   fullKey,
		Value: value,
		Agent: agentID,
	}
	return b.store.SetState(st)
}

func (b *Backend) ListState(agentID string) ([]*memory.State, error) {
	ctx, cancel := b.rpcCtx()
	defer cancel()

	if b.useGRPC {
		resp, err := b.grpcClient.State.List(ctx, &grpcapi.StateListRequest{
			AgentId: agentID,
		})
		if err != nil {
			return nil, err
		}
		return adapter.ProtoToStates(resp.States), nil
	}

	return b.store.ListState(agentID)
}

func (b *Backend) InitState(key, value, agentID string) (*memory.State, error) {
	if key == "" {
		return nil, fmt.Errorf("state key is required")
	}
	if b.useGRPC {
		ctx, cancel := b.rpcCtx()
		defer cancel()
		resp, err := b.grpcClient.State.Init(ctx, &grpcapi.StateSetRequest{Key: key, Value: value, AgentId: agentID})
		if err != nil {
			return nil, err
		}
		if resp.State == nil {
			return nil, fmt.Errorf("atomic state initialization returned no state")
		}
		return adapter.ProtoToState(resp.State), nil
	}
	initializer, ok := b.store.(memory.StateInitializer)
	if !ok {
		return nil, fmt.Errorf("atomic state initialization is unavailable")
	}
	fullKey := key
	if agentID != "" {
		fullKey = fmt.Sprintf("agent:%s:%s", agentID, key)
	}
	st, _, err := initializer.InitState(&memory.State{Key: fullKey, Value: value, Agent: agentID})
	return st, err
}

func (b *Backend) IncrementState(key, agentID string) (*memory.State, error) {
	if key == "" {
		return nil, fmt.Errorf("state key is required")
	}
	incrementer, ok := b.store.(memory.StateIncrementer)
	if !ok {
		return nil, fmt.Errorf("atomic state increment is unavailable")
	}
	if agentID != "" {
		key = fmt.Sprintf("agent:%s:%s", agentID, key)
	}
	return incrementer.IncrementState(key, agentID)
}

// InitStateBounded never falls back to an unbounded operation on older daemons.
func (b *Backend) InitStateBounded(key, value, agentID string, limit int) (*memory.State, error) {
	if key == "" {
		return nil, fmt.Errorf("state key is required")
	}
	if agentID == "" {
		return nil, fmt.Errorf("state agent is required")
	}
	if limit < 1 || limit > memory.MaxStateAgentEntries {
		return nil, fmt.Errorf("max agent entries must be between 1 and %d", memory.MaxStateAgentEntries)
	}
	if b.useGRPC {
		ctx, cancel := b.rpcCtx()
		defer cancel()
		resp, err := b.grpcClient.State.InitBounded(ctx, &grpcapi.StateBoundedInitRequest{
			State: &grpcapi.StateSetRequest{Key: key, Value: value, AgentId: agentID}, MaxAgentEntries: uint32(limit),
		})
		if err != nil {
			return nil, err
		}
		if resp.State == nil {
			return nil, fmt.Errorf("bounded state initialization returned no state")
		}
		return adapter.ProtoToState(resp.State), nil
	}
	initializer, ok := b.store.(memory.BoundedStateInitializer)
	if !ok {
		return nil, fmt.Errorf("bounded state initialization is unavailable")
	}
	st, _, err := initializer.InitStateBounded(&memory.State{Key: fmt.Sprintf("agent:%s:%s", agentID, key), Value: value, Agent: agentID}, limit)
	return st, err
}

func (b *Backend) DeleteState(key string) error {
	ctx, cancel := b.rpcCtx()
	defer cancel()

	if b.useGRPC {
		_, err := b.grpcClient.State.Delete(ctx, &grpcapi.StateDeleteRequest{Key: key})
		return err
	}

	return b.store.DeleteState(key)
}

func (b *Backend) ClearState(agentID string) (int, error) {
	ctx, cancel := b.rpcCtx()
	defer cancel()

	if b.useGRPC {
		resp, err := b.grpcClient.State.Clear(ctx, &grpcapi.StateClearRequest{AgentId: agentID})
		if err != nil {
			return 0, err
		}
		return int(resp.Count), nil
	}

	return b.store.ClearState(agentID)
}

func (b *Backend) CleanupState(maxAge time.Duration) (int, error) {
	ctx, cancel := b.rpcCtx()
	defer cancel()

	if b.useGRPC {
		resp, err := b.grpcClient.State.Cleanup(ctx, &grpcapi.StateCleanupRequest{
			MaxAge: maxAge.String(),
		})
		if err != nil {
			return 0, err
		}
		return int(resp.Count), nil
	}

	return b.store.CleanupStaleState(maxAge)
}

// =============================================================================
// Decision Operations
// =============================================================================

// SetDecision writes a new revision of a topic. A nil precedence carries the
// current revision's weight forward; see store.ResolvePrecedence.
func (b *Backend) SetDecision(topic, decision, rationale, details, decidedBy string, references []string, precedence *int, contexts ...*memory.DecisionContext) (*memory.Decision, error) {
	var requested *memory.DecisionContext
	if len(contexts) > 0 {
		requested = contexts[0]
	}
	if requested != nil {
		if err := requested.Validate(topic); err != nil {
			return nil, err
		}
	}

	ctx, cancel := b.rpcCtx()
	defer cancel()

	if b.useGRPC {
		req := &grpcapi.DecisionSetRequest{
			Topic:      topic,
			Decision:   decision,
			Rationale:  rationale,
			Details:    details,
			References: references,
			DecidedBy:  decidedBy,
		}
		if requested != nil {
			req.Context = grpcapi.DecisionContextToProto(*requested)
		}
		if precedence != nil {
			req.Precedence = proto.Int32(int32(*precedence))
		}
		resp, err := b.grpcClient.Decision.Set(ctx, req)
		if err != nil {
			return nil, err
		}
		return adapter.ProtoToDecision(resp.Decision), nil
	}

	dec := &memory.Decision{
		DecisionContext: store.ResolveDecisionContext(b.store, topic, requested),
		Topic:           topic,
		Decision:        decision,
		Rationale:       rationale,
		Details:         details,
		References:      references,
		DecidedBy:       decidedBy,
		Precedence:      store.ResolvePrecedence(b.store, topic, precedence),
		CreatedAt:       time.Now(),
	}
	if c, err := store.CheckoutInfo(b.dbPath, store.CheckoutRoot(b.dbPath)); err == nil {
		dec.Checkout = &memory.CheckoutProvenance{ID: c.ID, Branch: c.Branch, Commit: c.Commit}
	}
	if err := b.store.SetDecision(dec); err != nil {
		return nil, err
	}
	return dec, nil
}

func (b *Backend) GetDecision(topic string) (*memory.Decision, error) {
	ctx, cancel := b.rpcCtx()
	defer cancel()

	if b.useGRPC {
		resp, err := b.grpcClient.Decision.Get(ctx, &grpcapi.DecisionGetRequest{Topic: topic})
		if err != nil {
			return nil, err
		}
		if !resp.Found {
			return nil, store.ErrNotFound
		}
		return adapter.ProtoToDecision(resp.Decision), nil
	}

	return b.store.GetDecision(topic)
}

func (b *Backend) ListDecisions() ([]*memory.Decision, error) {
	ctx, cancel := b.rpcCtx()
	defer cancel()

	if b.useGRPC {
		resp, err := b.grpcClient.Decision.List(ctx, &grpcapi.DecisionListRequest{})
		if err != nil {
			return nil, err
		}
		return adapter.ProtoToDecisions(resp.Decisions), nil
	}

	return b.store.ListDecisions()
}

func (b *Backend) GetDecisionHistory(topic string) ([]*memory.Decision, error) {
	ctx, cancel := b.rpcCtx()
	defer cancel()

	if b.useGRPC {
		resp, err := b.grpcClient.Decision.History(ctx, &grpcapi.DecisionHistoryRequest{Topic: topic})
		if err != nil {
			return nil, err
		}
		return adapter.ProtoToDecisions(resp.Decisions), nil
	}

	return b.store.GetDecisionHistory(topic)
}

func (b *Backend) DeleteDecision(topic string) (int, error) {
	ctx, cancel := b.rpcCtx()
	defer cancel()

	if b.useGRPC {
		resp, err := b.grpcClient.Decision.Delete(ctx, &grpcapi.DecisionDeleteRequest{Topic: topic})
		if err != nil {
			return 0, err
		}
		return int(resp.Count), nil
	}

	return b.store.DeleteDecision(topic)
}

func (b *Backend) ClearDecisions() (int, error) {
	ctx, cancel := b.rpcCtx()
	defer cancel()

	if b.useGRPC {
		resp, err := b.grpcClient.Decision.Clear(ctx, &grpcapi.DecisionClearRequest{})
		if err != nil {
			return 0, err
		}
		return int(resp.Count), nil
	}

	return b.store.ClearDecisions()
}

// =============================================================================
// Message Operations
// =============================================================================

// MessageSendOpts carries the new optional fields without churning every call site.
type MessageSendOpts struct {
	Priority        string
	ParentSessionID string
}

func (b *Backend) SendMessage(from, to, content, msgType string, ttlSeconds int) (*memory.Message, error) {
	return b.SendMessageWithOpts(from, to, content, msgType, ttlSeconds, MessageSendOpts{})
}

func (b *Backend) SendMessageWithOpts(from, to, content, msgType string, ttlSeconds int, opts MessageSendOpts) (*memory.Message, error) {
	ctx, cancel := b.rpcCtx()
	defer cancel()

	if b.useGRPC {
		resp, err := b.grpcClient.Message.Send(ctx, &grpcapi.MessageSendRequest{
			From:            from,
			To:              to,
			Content:         content,
			Type:            msgType,
			TtlSeconds:      int32(ttlSeconds),
			Priority:        opts.Priority,
			ParentSessionId: opts.ParentSessionID,
		})
		if err != nil {
			return nil, err
		}
		return adapter.ProtoToMessage(resp.Message), nil
	}

	if ttlSeconds == 0 {
		ttlSeconds = DefaultMessageTTLSeconds
	}
	msg := &memory.Message{
		From:            from,
		To:              to,
		Content:         content,
		Type:            msgType,
		Priority:        opts.Priority,
		ParentSessionID: opts.ParentSessionID,
		CreatedAt:       time.Now(),
		ExpiresAt:       time.Now().Add(time.Duration(ttlSeconds) * time.Second),
	}
	if err := b.store.AddMessage(msg); err != nil {
		return nil, err
	}
	return msg, nil
}

func (b *Backend) ListMessages(agentID string) ([]*memory.Message, error) {
	return b.ListMessagesFiltered(agentID, "")
}

func (b *Backend) ListMessagesFiltered(agentID, parentSessionID string) ([]*memory.Message, error) {
	ctx, cancel := b.rpcCtx()
	defer cancel()

	if b.useGRPC {
		resp, err := b.grpcClient.Message.List(ctx, &grpcapi.MessageListRequest{
			AgentId:         agentID,
			ParentSessionId: parentSessionID,
		})
		if err != nil {
			return nil, err
		}
		return adapter.ProtoToMessages(resp.Messages), nil
	}

	msgs, err := b.store.GetMessages(agentID)
	if err != nil {
		return nil, err
	}
	if parentSessionID == "" {
		return msgs, nil
	}
	filtered := msgs[:0]
	for _, m := range msgs {
		if m.ParentSessionID == parentSessionID {
			filtered = append(filtered, m)
		}
	}
	return filtered, nil
}

func (b *Backend) AckMessage(messageID uint64, agentID string) error {
	ctx, cancel := b.rpcCtx()
	defer cancel()

	if b.useGRPC {
		_, err := b.grpcClient.Message.Ack(ctx, &grpcapi.MessageAckRequest{
			MessageId: messageID,
			AgentId:   agentID,
		})
		return err
	}

	return b.store.AckMessage(messageID, agentID)
}

func (b *Backend) PruneMessages() (int, error) {
	ctx, cancel := b.rpcCtx()
	defer cancel()

	if b.useGRPC {
		resp, err := b.grpcClient.Message.Prune(ctx, &grpcapi.MessagePruneRequest{})
		if err != nil {
			return 0, err
		}
		return int(resp.Count), nil
	}

	return b.store.PruneMessages()
}

// =============================================================================
// Task Operations
// =============================================================================

func (b *Backend) CreateTask(title, description string) (*memory.Task, error) {
	return b.CreateTaskWithParent(title, description, "")
}

func (b *Backend) CreateTaskWithParent(title, description, parentSessionID string) (*memory.Task, error) {
	ctx, cancel := b.rpcCtx()
	defer cancel()

	if b.useGRPC {
		resp, err := b.grpcClient.Task.Create(ctx, &grpcapi.TaskCreateRequest{
			Title:           title,
			Description:     description,
			ParentSessionId: parentSessionID,
		})
		if err != nil {
			return nil, err
		}
		return adapter.ProtoToTask(resp.Task), nil
	}

	task := &memory.Task{
		Title:           title,
		Description:     description,
		ParentSessionID: parentSessionID,
		Status:          memory.TaskStatusPending,
	}
	if err := b.store.CreateTask(task); err != nil {
		return nil, err
	}
	return task, nil
}

func (b *Backend) GetTask(id string) (*memory.Task, error) {
	ctx, cancel := b.rpcCtx()
	defer cancel()

	if b.useGRPC {
		resp, err := b.grpcClient.Task.Get(ctx, &grpcapi.TaskGetRequest{Id: id})
		if err != nil {
			return nil, err
		}
		if !resp.Found {
			return nil, store.ErrNotFound
		}
		return adapter.ProtoToTask(resp.Task), nil
	}

	return b.store.GetTask(id)
}

func (b *Backend) ListTasksFiltered(status, parentSessionID string) ([]*memory.Task, error) {
	tasks, err := b.ListTasks(status)
	if err != nil {
		return nil, err
	}
	return tasksForParent(tasks, parentSessionID), nil
}

func tasksForParent(tasks []*memory.Task, parentSessionID string) []*memory.Task {
	if parentSessionID == "" {
		return tasks
	}
	filtered := tasks[:0]
	for _, t := range tasks {
		if t.ParentSessionID == parentSessionID {
			filtered = append(filtered, t)
		}
	}
	return filtered
}

func (b *Backend) ListTasks(status string) ([]*memory.Task, error) {
	ctx, cancel := b.rpcCtx()
	defer cancel()

	if b.useGRPC {
		resp, err := b.grpcClient.Task.List(ctx, &grpcapi.TaskListRequest{Status: status})
		if err != nil {
			return nil, err
		}
		return adapter.ProtoToTasks(resp.Tasks), nil
	}

	return b.store.ListTasks(memory.TaskStatus(status))
}

func (b *Backend) ClaimTask(taskID, agentID string) (*memory.Task, error) {
	ctx, cancel := b.rpcCtx()
	defer cancel()

	if b.useGRPC {
		resp, err := b.grpcClient.Task.Claim(ctx, &grpcapi.TaskClaimRequest{
			TaskId:  taskID,
			AgentId: agentID,
		})
		if err != nil {
			return nil, err
		}
		if !resp.Success {
			return nil, fmt.Errorf("%s", resp.Error)
		}
		return adapter.ProtoToTask(resp.Task), nil
	}

	return b.store.ClaimTask(taskID, agentID)
}

func (b *Backend) CompleteTask(taskID, result string) error {
	ctx, cancel := b.rpcCtx()
	defer cancel()

	if b.useGRPC {
		_, err := b.grpcClient.Task.Complete(ctx, &grpcapi.TaskCompleteRequest{
			TaskId: taskID,
			Result: result,
		})
		return err
	}

	return b.store.CompleteTask(taskID, result)
}

func (b *Backend) DeleteTask(taskID string) error {
	ctx, cancel := b.rpcCtx()
	defer cancel()

	if b.useGRPC {
		_, err := b.grpcClient.Task.Delete(ctx, &grpcapi.TaskDeleteRequest{
			Id: taskID,
		})
		return err
	}

	return b.store.DeleteTask(taskID)
}

func (b *Backend) ClearTasks(status string) (int, error) {
	ctx, cancel := b.rpcCtx()
	defer cancel()

	if b.useGRPC {
		resp, err := b.grpcClient.Task.Clear(ctx, &grpcapi.TaskClearRequest{
			Status: status,
		})
		if err != nil {
			return 0, err
		}
		return int(resp.Count), nil
	}

	return b.store.ClearTasks(memory.TaskStatus(status))
}
