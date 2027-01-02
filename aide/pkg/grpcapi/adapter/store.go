package adapter

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jmylchreest/aide/aide/pkg/writeguard"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/jmylchreest/aide/aide/pkg/grpcapi"
	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/observe"
	"github.com/jmylchreest/aide/aide/pkg/store"
)

// RPCTimeout is the default timeout for gRPC calls from adapters.
const RPCTimeout = 10 * time.Second

// Default constants for adapter behavior.
const (
	DefaultMemoryListLimit   = 50
	DefaultMessageTTLSeconds = 3600
)

// StoreAdapter implements store.Store by delegating to a gRPC client.
// It allows secondary processes to operate without opening BoltDB directly.
type StoreAdapter struct {
	client *grpcapi.Client
}

// Compile-time check that StoreAdapter implements store.Store.
var _ store.Store = (*StoreAdapter)(nil)

// NewStoreAdapter creates a new gRPC-backed store adapter.
func NewStoreAdapter(client *grpcapi.Client) *StoreAdapter {
	return &StoreAdapter{client: client}
}

func (g *StoreAdapter) rpcCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), RPCTimeout)
}

func (g *StoreAdapter) Close() error {
	return g.client.Close()
}

// =============================================================================
// MemoryStore
// =============================================================================

func (g *StoreAdapter) AddMemory(m *memory.Memory) error {
	// Older daemons may lack the persistence guard.
	if err := writeguard.Prepare(g, writeguard.MemoryAdd, m, &m.Content); err != nil {
		return err
	}
	ctx, cancel := g.rpcCtx()
	defer cancel()
	req := &grpcapi.MemoryAddRequest{
		Content:  m.Content,
		Category: string(m.Category),
		Tags:     m.Tags,
		Id:       m.ID,
	}
	if !m.CreatedAt.IsZero() {
		req.CreatedAt = timestamppb.New(m.CreatedAt)
	}
	if !m.UpdatedAt.IsZero() {
		req.UpdatedAt = timestamppb.New(m.UpdatedAt)
	}
	resp, err := g.client.Memory.Add(ctx, req)
	if err != nil {
		return err
	}
	if resp.Memory == nil {
		return fmt.Errorf("server returned nil memory in add response")
	}
	m.ID = resp.Memory.Id
	m.CreatedAt = resp.Memory.CreatedAt.AsTime()
	if resp.Memory.UpdatedAt != nil {
		m.UpdatedAt = resp.Memory.UpdatedAt.AsTime()
	}
	return nil
}

func (g *StoreAdapter) GetMemory(id string) (*memory.Memory, error) {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	resp, err := g.client.Memory.Get(ctx, &grpcapi.MemoryGetRequest{Id: id})
	if err != nil {
		return nil, err
	}
	return ProtoToMemory(resp.Memory), nil
}

// UpdateMemory must leave the old record intact if validation fails.
func (g *StoreAdapter) UpdateMemory(m *memory.Memory) error {
	if err := writeguard.Prepare(g, writeguard.MemoryUpdate, m, &m.Content); err != nil {
		return err
	}
	ctx, cancel := g.rpcCtx()
	defer cancel()
	req := &grpcapi.MemoryAddRequest{
		Content:  m.Content,
		Category: string(m.Category),
		Tags:     m.Tags,
		Id:       m.ID,
	}
	if !m.CreatedAt.IsZero() {
		req.CreatedAt = timestamppb.New(m.CreatedAt)
	}
	if !m.UpdatedAt.IsZero() {
		req.UpdatedAt = timestamppb.New(m.UpdatedAt)
	}
	_, err := g.client.Memory.Update(ctx, req)
	return err
}

func (g *StoreAdapter) DeleteMemory(id string) error {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	_, err := g.client.Memory.Delete(ctx, &grpcapi.MemoryDeleteRequest{Id: id})
	return err
}

func (g *StoreAdapter) ListMemories(opts memory.SearchOptions) ([]*memory.Memory, error) {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	limit := opts.Limit
	if limit == 0 {
		limit = DefaultMemoryListLimit
	}
	resp, err := g.client.Memory.List(ctx, &grpcapi.MemoryListRequest{
		AfterId: opts.AfterID, Tags: opts.Tags,
		Category: string(opts.Category),
		Limit:    int32(limit),
	})
	if err != nil {
		return nil, err
	}
	return ProtoToMemories(resp.Memories), nil
}

func (g *StoreAdapter) SearchMemories(query string, limit int) ([]*memory.Memory, error) {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	resp, err := g.client.Memory.Search(ctx, &grpcapi.MemorySearchRequest{
		Query: query,
		Limit: int32(limit),
	})
	if err != nil {
		return nil, err
	}
	return ProtoToMemories(resp.Memories), nil
}

func (g *StoreAdapter) ClearMemories() (int, error) {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	resp, err := g.client.Memory.Clear(ctx, &grpcapi.MemoryClearRequest{})
	if err != nil {
		return 0, err
	}
	return int(resp.Count), nil
}

func (g *StoreAdapter) TouchMemory(ids []string) (int, error) {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	resp, err := g.client.Memory.Touch(ctx, &grpcapi.MemoryTouchRequest{Ids: ids})
	if err != nil {
		return 0, err
	}
	return int(resp.Touched), nil
}

// =============================================================================
// StateStore
// =============================================================================

func (g *StoreAdapter) SetState(st *memory.State) error {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	req := &grpcapi.StateSetRequest{
		Key:     st.Key,
		Value:   st.Value,
		AgentId: st.Agent,
	}
	if !st.UpdatedAt.IsZero() {
		req.UpdatedAt = timestamppb.New(st.UpdatedAt)
	}
	_, err := g.client.State.Set(ctx, req)
	return err
}

func (g *StoreAdapter) GetState(key string) (*memory.State, error) {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	resp, err := g.client.State.Get(ctx, &grpcapi.StateGetRequest{Key: key})
	if err != nil {
		return nil, err
	}
	if !resp.Found {
		return nil, store.ErrNotFound
	}
	return ProtoToState(resp.State), nil
}

func (g *StoreAdapter) InitState(st *memory.State) (*memory.State, bool, error) {
	if st == nil || st.Key == "" {
		return nil, false, fmt.Errorf("state key is required")
	}
	ctx, cancel := g.rpcCtx()
	defer cancel()
	// Store keys are already canonical; avoid applying the RPC agent prefix twice.
	key := st.Key
	if st.Agent != "" {
		prefix := fmt.Sprintf("agent:%s:", st.Agent)
		if !strings.HasPrefix(key, prefix) {
			return nil, false, fmt.Errorf("agent state key must start with %q", prefix)
		}
		key = strings.TrimPrefix(key, prefix)
	}
	req := &grpcapi.StateSetRequest{Key: key, Value: st.Value, AgentId: st.Agent}
	if !st.UpdatedAt.IsZero() {
		req.UpdatedAt = timestamppb.New(st.UpdatedAt)
	}
	resp, err := g.client.State.Init(ctx, req)
	if err != nil {
		return nil, false, err
	}
	if resp.State == nil {
		return nil, false, fmt.Errorf("atomic state initialization returned no state")
	}
	return ProtoToState(resp.State), resp.Created, nil
}

func (g *StoreAdapter) CompleteTool(tool, session, agent string) ([]*memory.State, error) {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	resp, err := g.client.State.CompleteTool(ctx, &grpcapi.ToolCompletionRequest{
		Tool: tool, SessionId: session, AgentId: agent,
	})
	if err != nil {
		return nil, err
	}
	return ProtoToStates(resp.States), nil
}

func (g *StoreAdapter) IncrementState(key, agent string) (*memory.State, error) {
	if key == "" {
		return nil, fmt.Errorf("state key is required")
	}
	if agent != "" {
		prefix := fmt.Sprintf("agent:%s:", agent)
		if !strings.HasPrefix(key, prefix) {
			return nil, fmt.Errorf("agent state key must start with %q", prefix)
		}
		key = strings.TrimPrefix(key, prefix)
	}
	ctx, cancel := g.rpcCtx()
	defer cancel()
	resp, err := g.client.State.Increment(ctx, &grpcapi.StateGetRequest{Key: key, AgentId: agent})
	if err != nil {
		return nil, err
	}
	if resp.State == nil {
		return nil, fmt.Errorf("atomic state increment returned no state")
	}
	return ProtoToState(resp.State), nil
}

func (g *StoreAdapter) InitStateBounded(st *memory.State, limit int) (*memory.State, bool, error) {
	if st == nil || st.Key == "" {
		return nil, false, fmt.Errorf("state key is required")
	}
	if st.Agent == "" {
		return nil, false, fmt.Errorf("state agent is required")
	}
	if limit < 1 || limit > memory.MaxStateAgentEntries {
		return nil, false, fmt.Errorf("max agent entries must be between 1 and %d", memory.MaxStateAgentEntries)
	}
	ctx, cancel := g.rpcCtx()
	defer cancel()
	// Store keys are already canonical; avoid applying the RPC agent prefix twice.
	key := st.Key
	if st.Agent != "" {
		prefix := fmt.Sprintf("agent:%s:", st.Agent)
		if !strings.HasPrefix(key, prefix) {
			return nil, false, fmt.Errorf("agent state key must start with %q", prefix)
		}
		key = strings.TrimPrefix(key, prefix)
	}
	req := &grpcapi.StateSetRequest{Key: key, Value: st.Value, AgentId: st.Agent}
	if !st.UpdatedAt.IsZero() {
		req.UpdatedAt = timestamppb.New(st.UpdatedAt)
	}
	resp, err := g.client.State.InitBounded(ctx, &grpcapi.StateBoundedInitRequest{State: req, MaxAgentEntries: uint32(limit)})
	if err != nil {
		return nil, false, err
	}
	if resp.State == nil {
		return nil, false, fmt.Errorf("atomic state initialization returned no state")
	}
	return ProtoToState(resp.State), resp.Created, nil
}

func (g *StoreAdapter) DeleteState(key string) error {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	_, err := g.client.State.Delete(ctx, &grpcapi.StateDeleteRequest{Key: key})
	return err
}

func (g *StoreAdapter) ListState(agentFilter string) ([]*memory.State, error) {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	resp, err := g.client.State.List(ctx, &grpcapi.StateListRequest{AgentId: agentFilter})
	if err != nil {
		return nil, err
	}
	return ProtoToStates(resp.States), nil
}

func (g *StoreAdapter) ClearState(agentID string) (int, error) {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	resp, err := g.client.State.Clear(ctx, &grpcapi.StateClearRequest{AgentId: agentID})
	if err != nil {
		return 0, err
	}
	return int(resp.Count), nil
}

func (g *StoreAdapter) CleanupStaleState(maxAge time.Duration) (int, error) {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	resp, err := g.client.State.Cleanup(ctx, &grpcapi.StateCleanupRequest{MaxAge: maxAge.String()})
	if err != nil {
		return 0, err
	}
	return int(resp.Count), nil
}

// =============================================================================
// DecisionStore
// =============================================================================

func (g *StoreAdapter) SetDecision(d *memory.Decision) error {
	// Older daemons may lack the persistence guard.
	if err := writeguard.Prepare(g, writeguard.DecisionSet, d, &d.Decision, &d.Rationale, &d.Details); err != nil {
		return err
	}
	ctx, cancel := g.rpcCtx()
	defer cancel()
	req := &grpcapi.DecisionSetRequest{
		Context:    grpcapi.DecisionContextToProto(d.DecisionContext),
		Scope:      string(d.Scope),
		Tags:       d.Tags,
		ScopeId:    d.ScopeID,
		Precedence: decisionPrecedence(d.Precedence),
		Checkout:   grpcapi.ProvenanceToProto(d.Checkout),
		Topic:      d.Topic,
		Decision:   d.Decision,
		Rationale:  d.Rationale,
		Details:    d.Details,
		References: d.References,
		DecidedBy:  d.DecidedBy,
	}
	if !d.CreatedAt.IsZero() {
		req.CreatedAt = timestamppb.New(d.CreatedAt)
	}
	resp, err := g.client.Decision.Set(ctx, req)
	if err != nil {
		return err
	}
	if resp.Decision == nil {
		return fmt.Errorf("server returned nil decision in set response")
	}
	d.CreatedAt = resp.Decision.CreatedAt.AsTime()
	d.Checkout = grpcapi.ProvenanceFromProto(resp.Decision.Checkout)
	return nil
}

func (g *StoreAdapter) GetDecision(topic string) (*memory.Decision, error) {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	resp, err := g.client.Decision.Get(ctx, &grpcapi.DecisionGetRequest{Topic: topic})
	if err != nil {
		return nil, err
	}
	if !resp.Found {
		return nil, store.ErrNotFound
	}
	return ProtoToDecision(resp.Decision), nil
}

func (g *StoreAdapter) ListDecisions() ([]*memory.Decision, error) {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	resp, err := g.client.Decision.List(ctx, &grpcapi.DecisionListRequest{})
	if err != nil {
		return nil, err
	}
	return ProtoToDecisions(resp.Decisions), nil
}

func (g *StoreAdapter) GetDecisionHistory(topic string) ([]*memory.Decision, error) {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	resp, err := g.client.Decision.History(ctx, &grpcapi.DecisionHistoryRequest{Topic: topic})
	if err != nil {
		return nil, err
	}
	return ProtoToDecisions(resp.Decisions), nil
}

func (g *StoreAdapter) DeleteDecision(topic string) (int, error) {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	resp, err := g.client.Decision.Delete(ctx, &grpcapi.DecisionDeleteRequest{Topic: topic})
	if err != nil {
		return 0, err
	}
	return int(resp.Count), nil
}

func (g *StoreAdapter) ClearDecisions() (int, error) {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	resp, err := g.client.Decision.Clear(ctx, &grpcapi.DecisionClearRequest{})
	if err != nil {
		return 0, err
	}
	return int(resp.Count), nil
}

// =============================================================================
// MessageStore
// =============================================================================

func (g *StoreAdapter) AddMessage(m *memory.Message) error {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	ttl := int32(DefaultMessageTTLSeconds)
	if !m.ExpiresAt.IsZero() && !m.CreatedAt.IsZero() {
		ttl = int32(m.ExpiresAt.Sub(m.CreatedAt).Seconds())
	}
	resp, err := g.client.Message.Send(ctx, &grpcapi.MessageSendRequest{
		From:       m.From,
		To:         m.To,
		Content:    m.Content,
		Type:       m.Type,
		TtlSeconds: ttl,
	})
	if err != nil {
		return err
	}
	if resp.Message == nil {
		return fmt.Errorf("server returned nil message in send response")
	}
	m.ID = resp.Message.Id
	m.CreatedAt = resp.Message.CreatedAt.AsTime()
	m.ExpiresAt = resp.Message.ExpiresAt.AsTime()
	return nil
}

func (g *StoreAdapter) GetMessages(agentID string) ([]*memory.Message, error) {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	resp, err := g.client.Message.List(ctx, &grpcapi.MessageListRequest{AgentId: agentID})
	if err != nil {
		return nil, err
	}
	return ProtoToMessages(resp.Messages), nil
}

func (g *StoreAdapter) AckMessage(messageID uint64, agentID string) error {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	_, err := g.client.Message.Ack(ctx, &grpcapi.MessageAckRequest{
		MessageId: messageID,
		AgentId:   agentID,
	})
	return err
}

func (g *StoreAdapter) PruneMessages() (int, error) {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	resp, err := g.client.Message.Prune(ctx, &grpcapi.MessagePruneRequest{})
	if err != nil {
		return 0, err
	}
	return int(resp.Count), nil
}

// =============================================================================
// TaskStore
// =============================================================================

func (g *StoreAdapter) CreateTask(t *memory.Task) error {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	resp, err := g.client.Task.Create(ctx, &grpcapi.TaskCreateRequest{
		Title:           t.Title,
		Description:     t.Description,
		ParentSessionId: t.ParentSessionID,
	})
	if err != nil {
		return err
	}
	if resp.Task == nil {
		return fmt.Errorf("server returned nil task in create response")
	}
	t.ID = resp.Task.Id
	t.CreatedAt = resp.Task.CreatedAt.AsTime()
	return nil
}

func (g *StoreAdapter) GetTask(id string) (*memory.Task, error) {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	resp, err := g.client.Task.Get(ctx, &grpcapi.TaskGetRequest{Id: id})
	if err != nil {
		return nil, err
	}
	if !resp.Found {
		return nil, store.ErrNotFound
	}
	return ProtoToTask(resp.Task), nil
}

func (g *StoreAdapter) ListTasks(status memory.TaskStatus) ([]*memory.Task, error) {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	resp, err := g.client.Task.List(ctx, &grpcapi.TaskListRequest{Status: string(status)})
	if err != nil {
		return nil, err
	}
	return ProtoToTasks(resp.Tasks), nil
}

func (g *StoreAdapter) HandoffTask(h memory.TaskHandoff) (*memory.Task, error) {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	resp, err := g.client.Task.Handoff(ctx, &grpcapi.TaskHandoffRequest{
		TaskId:          h.TaskID,
		AgentId:         h.AgentID,
		ParentSessionId: h.ParentSessionID,
		Attempt:         h.Attempt,
		Revision:        h.Revision,
		Worktree:        h.Worktree,
		Release:         h.Release,
	})
	if err != nil {
		return nil, taskProtocolError(err)
	}
	if !resp.Success {
		return nil, fmt.Errorf("%s", resp.Error)
	}
	return claimedTask(resp)
}

func claimedTask(resp *grpcapi.TaskClaimResponse) (*memory.Task, error) {
	task := ProtoToTask(resp.Task)
	if task == nil || (task.Status == memory.TaskStatusClaimed && resp.ClaimToken == "") {
		return nil, fmt.Errorf("missing claim receipt, check the AIDE daemon version and task status")
	}
	task.ClaimToken = resp.ClaimToken
	return task, nil
}

func (g *StoreAdapter) ClaimTask(taskID, agentID string) (*memory.Task, error) {
	return g.ClaimTaskInWorktree(taskID, agentID, "")
}

func (g *StoreAdapter) ClaimTaskInWorktree(taskID, agentID, worktree string) (*memory.Task, error) {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	resp, err := g.client.Task.ClaimWithToken(ctx, &grpcapi.TaskClaimRequest{
		TaskId:   taskID,
		AgentId:  agentID,
		Worktree: worktree,
	})
	if err != nil {
		return nil, taskProtocolError(err)
	}
	if !resp.Success {
		return nil, fmt.Errorf("%s", resp.Error)
	}
	return claimedTask(resp)
}

func (g *StoreAdapter) CompleteTask(taskID, result string) error {
	return g.CompleteClaim(taskID, result, "")
}

func (g *StoreAdapter) CompleteClaim(taskID, result, token string) error {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	_, err := g.client.Task.CompleteClaim(ctx, &grpcapi.TaskCompleteRequest{
		TaskId:     taskID,
		Result:     result,
		ClaimToken: token,
	})
	return taskProtocolError(err)
}

func (g *StoreAdapter) UpdateTask(t *memory.Task) error {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	_, err := g.client.Task.Update(ctx, &grpcapi.TaskUpdateRequest{
		TaskId: t.ID,
		Status: string(t.Status),
		Result: t.Result,
	})
	return err
}

func (g *StoreAdapter) DeleteTask(id string) error {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	_, err := g.client.Task.Delete(ctx, &grpcapi.TaskDeleteRequest{Id: id})
	return err
}

func (g *StoreAdapter) ClearTasks(status memory.TaskStatus) (int, error) {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	resp, err := g.client.Task.Clear(ctx, &grpcapi.TaskClearRequest{Status: string(status)})
	if err != nil {
		return 0, err
	}
	return int(resp.Count), nil
}

// --- Token Event Operations (via gRPC TokenService, read-only view) ---

func (g *StoreAdapter) ListTokenEvents(sessionID string, limit int, since, until time.Time) ([]*memory.TokenEvent, error) {
	if limit > grpcapi.MaxTokenEventListLimit {
		return nil, fmt.Errorf("token event limit must not exceed %d", grpcapi.MaxTokenEventListLimit)
	}
	if limit < 0 {
		limit = 0
	}
	ctx, cancel := g.rpcCtx()
	defer cancel()
	// Filtering must happen before the daemon limits the returned projection.
	// Over-fetching a full session here can exceed gRPC's receive limit even
	// when the dashboard only asks for a small recent page.
	req := &grpcapi.TokenEventListRequest{
		SessionId: sessionID,
		Limit:     int32(limit),
	}
	if !since.IsZero() {
		req.Since = timestamppb.New(since)
	}
	if !until.IsZero() {
		req.Until = timestamppb.New(until)
	}
	resp, err := g.client.Token.ListTokenEvents(ctx, req)
	if err != nil {
		return nil, err
	}
	if (!since.IsZero() || !until.IsZero()) && !resp.TimeRangeApplied {
		return nil, fmt.Errorf("aide daemon does not support time-filtered token event queries; rebuild and restart the daemon")
	}
	events := make([]*memory.TokenEvent, 0, len(resp.Events))
	for _, e := range resp.Events {
		ts := e.Timestamp.AsTime()
		events = append(events, &memory.TokenEvent{
			Attrs: e.Attrs, StartLine: int(e.StartLine), EndLine: int(e.EndLine),
			ID:          e.Id,
			SessionID:   e.SessionId,
			Timestamp:   ts,
			EventType:   e.EventType,
			Tool:        e.Tool,
			FilePath:    e.FilePath,
			Tokens:      int(e.Tokens),
			TokensSaved: int(e.TokensSaved),
		})
		if limit > 0 && len(events) >= limit {
			break
		}
	}
	return events, nil
}

func (g *StoreAdapter) TokenStats(sessionID string, since, until time.Time) (*memory.TokenStats, error) {
	// Server-side aggregation with optional time bounds — bounded entirely
	// by the time window, no overfetch/cap dance. Previously this method
	// fell back to ListTokenEvents+client-aggregate when a time range was
	// set; the proto now carries since/until natively.
	ctx, cancel := g.rpcCtx()
	defer cancel()
	req := &grpcapi.TokenStatsRequest{SessionId: sessionID}
	if !since.IsZero() {
		req.Since = timestamppb.New(since)
	}
	if !until.IsZero() {
		req.Until = timestamppb.New(until)
	}
	resp, err := g.client.Token.GetTokenStats(ctx, req)
	if err != nil {
		return nil, err
	}
	byTool := make(map[string]int, len(resp.ByTool))
	for k, v := range resp.ByTool {
		byTool[k] = int(v)
	}
	bySaving := make(map[string]int, len(resp.BySavingType))
	for k, v := range resp.BySavingType {
		bySaving[k] = int(v)
	}
	byDelivery := make(map[string]int, len(resp.ByDelivery))
	for k, v := range resp.ByDelivery {
		byDelivery[k] = int(v)
	}
	callsByTool := make(map[string]int, len(resp.CallsByTool))
	for k, v := range resp.CallsByTool {
		callsByTool[k] = int(v)
	}
	savedByTool := make(map[string]int, len(resp.SavedByTool))
	for k, v := range resp.SavedByTool {
		savedByTool[k] = int(v)
	}
	return &memory.TokenStats{
		Accounting:     grpcapi.TokenAccountingFromProto(resp.Accounting),
		TotalRead:      int(resp.TotalRead),
		TotalSaved:     int(resp.TotalSaved),
		TotalWritten:   int(resp.TotalWritten),
		EventCount:     int(resp.EventCount),
		ByTool:         byTool,
		CallsByTool:    callsByTool,
		SavedByTool:    savedByTool,
		BySavingType:   bySaving,
		ByDelivery:     byDelivery,
		Sessions:       int(resp.Sessions),
		ReadCount:      int(resp.ReadCount),
		CodeToolCount:  int(resp.CodeToolCount),
		TotalDelivered: int(resp.TotalDelivered),
	}, nil
}

func (g *StoreAdapter) CleanupTokenEvents(maxAge time.Duration) (int, error) {
	// Cleanup is handled locally by the MCP server, not via gRPC
	return 0, fmt.Errorf("token event cleanup not supported via gRPC")
}

// --- Observe Event Operations ---

func (g *StoreAdapter) AddObserveEvent(e *observe.Event) error {
	if e == nil {
		return fmt.Errorf("observation is required")
	}
	ctx, cancel := g.rpcCtx()
	defer cancel()
	resp, err := g.client.Observe.RecordEvent(ctx, observeRecordRequest(e))
	if err != nil {
		return err
	}
	if resp == nil || resp.Id == "" {
		return fmt.Errorf("observation write returned no identity")
	}
	e.ID = resp.Id
	return nil
}

func observeRecordRequest(e *observe.Event) *grpcapi.ObserveRecordRequest {
	attrs := e.Attrs
	if attrs == nil {
		attrs = map[string]string{}
	}
	req := &grpcapi.ObserveRecordRequest{
		Kind:        string(e.Kind),
		Name:        e.Name,
		Category:    e.Category,
		Subtype:     e.Subtype,
		DurationMs:  e.DurationMs,
		Tokens:      int32(e.Tokens),
		TokensSaved: int32(e.TokensSaved),
		FilePath:    e.FilePath,
		Parent:      e.Parent,
		SessionId:   e.SessionID,
		Error:       e.Error,
		Attrs:       attrs,
	}
	if !e.Timestamp.IsZero() {
		req.Timestamp = timestamppb.New(e.Timestamp)
	}
	return req
}

// AddObserveEvents sends a bounded batch. Only an explicit unsupported-method
// response permits the legacy path: retrying ambiguous failures can duplicate
// ordinary observations without a host-supplied identity.
func (g *StoreAdapter) AddObserveEvents(events []*observe.Event) ([]bool, error) {
	if len(events) > store.MaxObserveBatchEvents {
		return nil, fmt.Errorf("observation batch exceeds %d events", store.MaxObserveBatchEvents)
	}
	requests := make([]*grpcapi.ObserveRecordRequest, len(events))
	for i, event := range events {
		if event == nil {
			return nil, fmt.Errorf("observation is required")
		}
		requests[i] = observeRecordRequest(event)
		if requests[i].Timestamp != nil {
			if err := requests[i].Timestamp.CheckValid(); err != nil {
				return nil, fmt.Errorf("invalid observation timestamp: %w", err)
			}
		}
	}
	if len(events) == 0 {
		return []bool{}, nil
	}
	ctx, cancel := g.rpcCtx()
	defer cancel()
	response, err := g.client.Observe.RecordBatch(ctx, &grpcapi.ObserveBatchRecordRequest{Events: requests})
	if status.Code(err) == codes.Unimplemented {
		// Older servers cannot report mutation outcomes. Conservatively mark
		// successful fallback writes as changed; never promise silence there.
		changed := make([]bool, len(events))
		ids := make([]string, len(events))
		for i, request := range requests {
			result, writeErr := g.client.Observe.RecordEvent(ctx, request)
			if writeErr != nil {
				return nil, writeErr
			}
			if result == nil || result.Id == "" {
				return nil, fmt.Errorf("observation write returned no identity")
			}
			ids[i], changed[i] = result.Id, true
		}
		for i, event := range events {
			event.ID = ids[i]
		}
		return changed, nil
	}
	if err != nil {
		return nil, err
	}
	if response == nil || len(response.Results) != len(events) {
		return nil, fmt.Errorf("observation batch acknowledgement count mismatch")
	}
	changed := make([]bool, len(events))
	for i, result := range response.Results {
		if result == nil || result.Id == "" {
			return nil, fmt.Errorf("observation batch returned no identity")
		}
		changed[i] = result.Changed
	}
	for i, event := range events {
		event.ID = response.Results[i].Id
	}
	return changed, nil
}

func (g *StoreAdapter) ListObserveEvents(f store.ObserveFilter) ([]*observe.Event, error) {
	ctx, cancel := g.rpcCtx()
	defer cancel()
	req := &grpcapi.ObserveListRequest{
		Kind:      string(f.Kind),
		Name:      f.Name,
		Category:  f.Category,
		SessionId: f.SessionID,
		Limit:     int32(f.Limit),
	}
	if !f.Since.IsZero() {
		req.SinceUnixMs = f.Since.UnixMilli()
	}
	if !f.Until.IsZero() {
		req.UntilUnixMs = f.Until.UnixMilli()
	}
	resp, err := g.client.Observe.ListEvents(ctx, req)
	if err != nil {
		return nil, err
	}
	out := make([]*observe.Event, 0, len(resp.Events))
	for _, pe := range resp.Events {
		e := &observe.Event{
			ID:          pe.Id,
			Kind:        observe.Kind(pe.Kind),
			Name:        pe.Name,
			Category:    pe.Category,
			Subtype:     pe.Subtype,
			DurationMs:  pe.DurationMs,
			Tokens:      int(pe.Tokens),
			TokensSaved: int(pe.TokensSaved),
			FilePath:    pe.FilePath,
			Parent:      pe.Parent,
			SessionID:   pe.SessionId,
			Error:       pe.Error,
			Attrs:       pe.Attrs,
		}
		if pe.Timestamp != nil {
			e.Timestamp = pe.Timestamp.AsTime()
		}
		out = append(out, e)
	}
	return out, nil
}

func (g *StoreAdapter) CleanupObserveEvents(maxAge time.Duration) (int, error) {
	return 0, fmt.Errorf("observe event cleanup not supported via gRPC")
}

func (g *StoreAdapter) PruneCompletedTasks(maxAge time.Duration) (int, error) {
	return 0, fmt.Errorf("task prune not supported via gRPC (daemon runs it directly)")
}

// Emit forwards MCP observations in client mode. Telemetry never fails a tool.
func (g *StoreAdapter) Emit(e *observe.Event) { _ = g.AddObserveEvent(e) }

func decisionPrecedence(n int) *int32 { p := int32(n); return &p }

// Never retry a token-aware operation using a legacy mutating RPC.
func taskProtocolError(err error) error {
	if status.Code(err) == codes.Unimplemented {
		return fmt.Errorf("upgrade and restart the AIDE daemon for claim token support: %w", err)
	}
	return err
}
