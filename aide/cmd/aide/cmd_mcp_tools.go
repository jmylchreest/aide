package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/jmylchreest/aide/aide/internal/loom"
	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ============================================================================
// Input types for memory, state, decision, message, and usage tools
// ============================================================================

// categoryInputSchema rewrites the category description from AllCategories.
// Filters pass includeReserved; tools that write memories pass false.
func categoryInputSchema[In any](lead string, includeReserved bool) any {
	s, err := jsonschema.For[In](&jsonschema.ForOptions{})
	if err != nil {
		return nil
	}
	if p := s.Properties["category"]; p != nil {
		p.Description = lead + " " + memory.CategoryHelp(includeReserved) + "."
	}
	return s
}

type MemorySearchInput struct {
	Query    string `json:"query" jsonschema:"Search terms for past observations, e.g. 'survey graph failures'. Prefer a few distinct keywords."`
	Limit    int    `json:"limit,omitempty" jsonschema:"Maximum results to return (default 10). Increase for broader recall."`
	Category string `json:"category,omitempty" jsonschema:"Filter by category. Leave empty for all."`
	Compact  bool   `json:"compact,omitempty" jsonschema:"Return dated previews and IDs for memory_get without boosting access counts."`
}

type MemoryListInput struct {
	Category string `json:"category,omitempty" jsonschema:"Filter by category. Leave empty for all."`
	Limit    int    `json:"limit,omitempty" jsonschema:"Maximum results (default 50). Increase for comprehensive review."`
	Compact  bool   `json:"compact,omitempty" jsonschema:"Return dated previews and IDs for memory_get without boosting access counts."`
}

type MemoryGetInput struct {
	ID string `json:"id" jsonschema:"Exact ID from a compact memory_list or memory_search result."`
}

type MemoryAddInput struct {
	Content  string   `json:"content" jsonschema:"The memory content to store. Should be a short, self-contained, factual statement (e.g. 'The user prefers pytest over unittest', 'Auth middleware lives at src/auth.ts'). Concise, specific, and durable — avoid session-specific noise."`
	Category string   `json:"category,omitempty" jsonschema:"Category for this memory. Defaults to learning."`
	Tags     []string `json:"tags,omitempty" jsonschema:"Topic tags plus structured tags that control scoring and sharing — include at least one scope and one provenance tag. Scope (pick one): 'scope:global' for facts true everywhere (also gives learning memories top ranking), or 'project:<name>' for this project only. With neither, the memory won't share across repos. Provenance (pick one): 'source:user' if the user said it, 'source:discovered' if you found it while working. Optional: 'verified:true' when confirmed by running or reading code. Example: ['testing','vitest','project:myapp','source:discovered','verified:true']"`
}

type StateGetInput struct {
	Key     string `json:"key" jsonschema:"State key: 'mode', 'activeSkill', or custom keys"`
	AgentID string `json:"agent_id,omitempty" jsonschema:"Agent ID for per-agent state (e.g., 'abc123'). Omit for global state."`
}

type StateListInput struct {
	AgentID string `json:"agent_id,omitempty" jsonschema:"Filter to specific agent's state. Omit for all state (global + all agents)."`
}

type DecisionSearchInput struct {
	Query string `json:"query" jsonschema:"Keywords, decision topic or file path to look up in effective decisions."`
	Limit int    `json:"limit,omitempty" jsonschema:"Maximum matching topics (default 8, maximum 50)."`
}

type DecisionGetInput struct {
	Effective bool   `json:"effective,omitempty" jsonschema:"Expand a topic with details from project, inherited and admitted personal sources. Cannot be combined with local."`
	Local     bool   `json:"local,omitempty" jsonschema:"Read only the active project store."`
	Topic     string `json:"topic" jsonschema:"Topic key from decision_search or decision_list."`
}

type DecisionListInput struct {
	Compact   bool   `json:"compact,omitempty" jsonschema:"Short decision previews without rationale or details. Add effective=true for the effective index."`
	Effective bool   `json:"effective,omitempty" jsonschema:"Include ranked decisions and guidance from the configured context proxy."`
	Origin    string `json:"origin,omitempty" jsonschema:"Also list inherited rules from 'parent', 'peer' or 'all'. A nearer topic wins. Omit when using effective."`
}

type DecisionHistoryInput struct {
	Topic string `json:"topic" jsonschema:"Topic key from decision_search or decision_list."`
}

type MessageListInput struct {
	AgentID     string `json:"agent_id" jsonschema:"Your agent ID to receive messages for (required)"`
	IncludeRead bool   `json:"include_read,omitempty" jsonschema:"Include already-acknowledged messages (default false)"`
}

type MessageSendInput struct {
	From       string `json:"from" jsonschema:"Your agent ID (required)"`
	To         string `json:"to,omitempty" jsonschema:"Recipient agent ID. Omit to broadcast to all agents."`
	Content    string `json:"content" jsonschema:"Message content (max 2000 chars)"`
	Type       string `json:"type,omitempty" jsonschema:"Message type: status, request, response, blocker, completion, handoff"`
	TTLSeconds int    `json:"ttl_seconds,omitempty" jsonschema:"Time-to-live in seconds (default 3600)"`
}

type MessageAckInput struct {
	MessageID uint64 `json:"message_id" jsonschema:"The numeric ID of the message to acknowledge"`
	AgentID   string `json:"agent_id" jsonschema:"Your agent ID"`
}

// readOnlyToolAnnotations marks an MCP tool as side-effect-free on the user's
// project and workspace so hosts such as Google Antigravity can auto-approve
// read-only lookups in Auto mode without prompting.
func readOnlyToolAnnotations() *mcp.ToolAnnotations {
	destructive := false
	openWorld := false
	return &mcp.ToolAnnotations{
		ReadOnlyHint:    true,
		DestructiveHint: &destructive,
		IdempotentHint:  true,
		OpenWorldHint:   &openWorld,
	}
}

// ============================================================================
// Memory Tools (read-only)
// ============================================================================

func (s *MCPServer) registerMemoryTools() {
	mcp.AddTool(s.server, &mcp.Tool{
		Name:        "memory_search",
		Annotations: readOnlyToolAnnotations(),
		Description: `Search project memories for past observations, discoveries and blockers. Compare dates before relying on a past observation. Use decision_search for governing rules.`,
		InputSchema: categoryInputSchema[MemorySearchInput]("Filter by category:", true),
	}, s.handleMemorySearch)

	mcp.AddTool(s.server, &mcp.Tool{
		Name:        "memory_list",
		Annotations: readOnlyToolAnnotations(),
		InputSchema: categoryInputSchema[MemoryListInput]("Filter by category:", true),
		Description: `Browse project memories by category. Use memory_search for specific terms and decision_list for governing rules.`,
	}, s.handleMemoryList)

	mcp.AddTool(s.server, &mcp.Tool{
		Name:        "memory_get",
		Annotations: readOnlyToolAnnotations(),
		Description: "Read a project memory in full by its exact ID, including timestamps and tags. Forgotten records are excluded.",
	}, s.handleMemoryGet)

	mcp.AddTool(s.server, &mcp.Tool{
		Name:        "memory_add",
		InputSchema: categoryInputSchema[MemoryAddInput]("Category:", false),
		Description: `Store a new memory — a persistent, cross-session fact about the user or project.

Memories are short, durable, self-contained factual statements that future sessions
can recall via memory_search. Record user preferences, coding conventions, architectural
facts, known issues, and blockers as you discover them.

**Use memory_search first** to check whether this fact is already stored before adding —
avoid piling up duplicate memories.

**When to use:** When you learn a stable fact worth remembering for later sessions
(e.g. "user prefers X", "we decided on Y", "service Z is deployed at W").
Prefer memory_add for distilled, lasting facts; formal architectural decisions with
history should use the decision_* tools (decision_list / decision_get).

Params: content (required), optional category (default learning), optional tags.`,
	}, s.handleMemoryAdd)
}

func (s *MCPServer) handleMemorySearch(_ context.Context, _ *mcp.CallToolRequest, input MemorySearchInput) (*mcp.CallToolResult, any, error) {
	mcpLog.Printf("tool: memory_search query=%q limit=%d", input.Query, input.Limit)

	limit := input.Limit
	if limit == 0 {
		limit = DefaultMemorySearchLimit
	}

	// Filter before limiting, using the same store and daemon support checks as the CLI.
	current := s.backend.Load()
	var memories []*memory.Memory
	var err error
	if input.Category == "" {
		memories, err = current.store.SearchMemories(input.Query, limit)
	} else {
		b := Backend{store: current.store, grpcClient: current.grpcClient, useGRPC: current.grpcClient != nil}
		var hits []SearchResult
		hits, err = b.searchMemoriesWithScore(input.Query, limit, 0, nil, input.Category)
		memories = searchResultMemories(hits)
	}
	if err != nil {
		mcpLog.Printf("  error: %v", err)
		return errorResult(fmt.Sprintf("search failed: %v", err)), nil, nil
	}

	mcpLog.Printf("  found: %d memories", len(memories))

	return memoryResults(current.store, memories, input.Compact), nil, nil
}

func (s *MCPServer) handleMemoryList(_ context.Context, _ *mcp.CallToolRequest, input MemoryListInput) (*mcp.CallToolResult, any, error) {
	mcpLog.Printf("tool: memory_list category=%q limit=%d", input.Category, input.Limit)

	limit := input.Limit
	if limit == 0 {
		limit = DefaultMemoryListLimit
	}

	opts := memory.SearchOptions{
		Category: memory.Category(input.Category),
		Limit:    limit,
	}

	st := s.store()
	memories, err := st.ListMemories(opts)
	if err != nil {
		mcpLog.Printf("  error: %v", err)
		return errorResult(fmt.Sprintf("list failed: %v", err)), nil, nil
	}

	mcpLog.Printf("  found: %d memories", len(memories))

	return memoryResults(st, memories, input.Compact), nil, nil
}

func memoryResults(st store.Store, memories []*memory.Memory, compact bool) *mcp.CallToolResult {
	// Browsing a preview must not increase the rank of every candidate.
	if compact {
		return textResult(formatCompactMemories(memories))
	}
	touchRetrieved(st, memories)
	return textResult(formatMemoriesMarkdown(memories))
}

func touchRetrieved(st store.Store, memories []*memory.Memory) {
	if len(memories) == 0 {
		return
	}
	ids := make([]string, len(memories))
	for i, m := range memories {
		ids[i] = m.ID
	}
	go func() {
		if _, err := st.TouchMemory(ids); err != nil {
			mcpLog.Printf("  touch error: %v", err)
		}
	}()
}

func (s *MCPServer) handleMemoryGet(_ context.Context, _ *mcp.CallToolRequest, input MemoryGetInput) (*mcp.CallToolResult, any, error) {
	if strings.TrimSpace(input.ID) == "" {
		return errorResult("'id' is required"), nil, nil
	}
	st := s.store()
	m, err := st.GetMemory(input.ID)
	if err != nil {
		return errorResult(fmt.Sprintf("get memory: %v", err)), nil, nil
	}
	if m == nil || memory.HasAnyTag(m.Tags, memory.DefaultExcludeTags) {
		return errorResult("memory not found"), nil, nil
	}
	data, err := json.Marshal(m)
	if err != nil {
		return errorResult(fmt.Sprintf("encode memory: %v", err)), nil, nil
	}
	touchRetrieved(st, []*memory.Memory{m})
	return textResult(string(data)), nil, nil
}

func (s *MCPServer) handleMemoryAdd(_ context.Context, _ *mcp.CallToolRequest, input MemoryAddInput) (*mcp.CallToolResult, any, error) {
	mcpLog.Printf("tool: memory_add tag_count=%d", len(input.Tags))

	if strings.TrimSpace(input.Content) == "" {
		return errorResult("'content' is required"), nil, nil
	}

	cat := memory.Category(input.Category)
	if cat == "" {
		cat = memory.CategoryLearning
	}
	if !memory.IsValidCategory(cat) {
		return errorResult(fmt.Sprintf("unknown category %q; valid categories: %s",
			cat, memory.CategoryHelp(false))), nil, nil
	}
	if memory.IsReservedCategory(cat) {
		return errorResult(fmt.Sprintf("category %q is set by aide, not by callers", cat)), nil, nil
	}

	mem := &memory.Memory{
		Content:  input.Content,
		Category: cat,
		Tags:     input.Tags,
	}

	if err := s.store().AddMemory(mem); err != nil {
		mcpLog.Printf("  error: %v", err)
		return errorResult(fmt.Sprintf("add memory failed: %v", err)), nil, nil
	}

	mcpLog.Printf("  added: id=%s category=%s", mem.ID, mem.Category)

	result, _ := json.Marshal(map[string]any{
		"id":       mem.ID,
		"category": mem.Category,
		"content":  mem.Content,
		"tags":     mem.Tags,
		"status":   "stored",
	})
	return textResult(string(result)), nil, nil
}

// ============================================================================
// State Tools (read-only - mutations handled by hooks/skills)
// ============================================================================

func (s *MCPServer) registerStateReadTools() {
	mcp.AddTool(s.server, &mcp.Tool{
		Name:        "state_get",
		Annotations: readOnlyToolAnnotations(),
		Description: `Get a state value (global or per-agent).

**Common global state keys:**
- "mode" - Current operation mode (autopilot or swarm)
- "activeSkill" - Currently executing skill

**Per-agent / per-session state:**
Use agent_id parameter for agent- or session-scoped state. Session counters
(startedAt, toolCalls, lastTool, lastToolUse) are stored per session under
agent_id = the session ID; subagent tracking (status, type, currentTool)
under agent_id = the agent ID.

State is managed by orchestration hooks, not directly settable via tools.`,
	}, s.handleStateGet)

	mcp.AddTool(s.server, &mcp.Tool{
		Name:        "state_list",
		Annotations: readOnlyToolAnnotations(),
		Description: `List all state values (global and per-agent).

Returns JSON array of all current state entries including:
- Global state (mode, activeSkill, etc.)
- Per-agent state (prefixed with "agent:<id>:")

Use agent_id parameter to filter to a specific agent's state only.`,
	}, s.handleStateList)
}

func (s *MCPServer) handleStateGet(_ context.Context, _ *mcp.CallToolRequest, input StateGetInput) (*mcp.CallToolResult, any, error) {
	mcpLog.Printf("tool: state_get key=%s agent=%s", input.Key, input.AgentID)

	stateKey := input.Key
	if input.AgentID != "" {
		stateKey = fmt.Sprintf("agent:%s:%s", input.AgentID, input.Key)
	}

	st, err := s.store().GetState(stateKey)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			mcpLog.Printf("  not set")
			return textResult("(not set)"), nil, nil
		}
		mcpLog.Printf("  error: %v", err)
		return errorResult(fmt.Sprintf("get state failed: %v", err)), nil, nil
	}

	mcpLog.Printf("  value: %s", truncate(st.Value, 50))
	return textResult(st.Value), nil, nil
}

func (s *MCPServer) handleStateList(_ context.Context, _ *mcp.CallToolRequest, input StateListInput) (*mcp.CallToolResult, any, error) {
	mcpLog.Printf("tool: state_list agent=%s", input.AgentID)

	states, err := s.store().ListState(input.AgentID)
	if err != nil {
		mcpLog.Printf("  error: %v", err)
		return errorResult(fmt.Sprintf("list state failed: %v", err)), nil, nil
	}

	mcpLog.Printf("  found: %d states", len(states))
	result, _ := json.MarshalIndent(states, "", "  ")
	return textResult(string(result)), nil, nil
}

// ============================================================================
// Decision Tools (read-only)
// ============================================================================

func (s *MCPServer) registerDecisionTools() {
	mcp.AddTool(s.server, &mcp.Tool{
		Name:        "decision_search",
		Annotations: readOnlyToolAnnotations(),
		Description: "Find effective decisions by topic, keyword or path. Returns previews across project, inherited and admitted personal sources. Expand a topic with decision_get and effective=true. Matches suggest relevance and do not determine applicability.",
	}, s.handleDecisionSearch)

	mcp.AddTool(s.server, &mcp.Tool{
		Name:        "decision_get",
		Annotations: readOnlyToolAnnotations(),
		Description: "Get the current rule, rationale, details and references for a topic. Use effective=true after decision_search to inspect inherited and admitted personal rules together. Use local=true to read the active store alone.",
	}, s.handleDecisionGet)

	mcp.AddTool(s.server, &mcp.Tool{
		Name:        "decision_history",
		Annotations: readOnlyToolAnnotations(),
		Description: "Show all revisions of a decision topic in the active project store in chronological order.",
	}, s.handleDecisionHistory)

	mcp.AddTool(s.server, &mcp.Tool{
		Name:        "decision_list",
		Annotations: readOnlyToolAnnotations(),
		Description: "List the latest decisions by topic. Use compact=true for previews and add effective=true to include inherited and admitted personal rules. Use decision_search for targeted lookup.",
	}, s.handleDecisionList)
}

func (s *MCPServer) handleDecisionSearch(ctx context.Context, _ *mcp.CallToolRequest, input DecisionSearchInput) (*mcp.CallToolResult, any, error) {
	rows, err := searchDecisionTopics(ctx, s.dbPath, s.store().ListDecisions, input.Query, input.Limit)
	if err != nil {
		return errorResult(err.Error()), nil, nil
	}
	return textResult(formatDecisionPreviews(rows)), nil, nil
}

func (s *MCPServer) handleDecisionGet(ctx context.Context, _ *mcp.CallToolRequest, input DecisionGetInput) (*mcp.CallToolResult, any, error) {
	mcpLog.Printf("tool: decision_get topic=%s", input.Topic)

	if input.Effective {
		if input.Local || strings.TrimSpace(input.Topic) == "" {
			return errorResult("effective lookup requires a topic and cannot be combined with local"), nil, nil
		}
		result, err := lookupDecisions(ctx, s.dbPath, s.store().ListDecisions, input.Topic)
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		return textResult(formatDecisionDetails(decisionDetails(result, input.Topic), input.Topic)), nil, nil
	}
	if loom.Enabled() && !input.Local {
		rows, err := projectDecisionRows(s.dbPath, s.store().ListDecisions, true)
		if err != nil {
			return errorResult(fmt.Sprintf("get decision failed: %v", err)), nil, nil
		}
		result, _ := loadEffectiveContext(ctx, s.dbPath, input.Topic, rows)
		if len(result.Decisions) == 0 {
			return textResult("No decision found for topic: " + input.Topic + "\n" + result.text()), nil, nil
		}
		return textResult(result.text()), nil, nil
	}

	dec, err := s.store().GetDecision(input.Topic)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			mcpLog.Printf("  not found")
			return textResult(fmt.Sprintf("No decision found for topic: %s", input.Topic)), nil, nil
		}
		mcpLog.Printf("  error: %v", err)
		return errorResult(fmt.Sprintf("get decision failed: %v", err)), nil, nil
	}

	mcpLog.Printf("  found: %s", truncate(dec.Decision, 50))
	return textResult(formatDecisionMarkdown(dec)), nil, nil
}

func (s *MCPServer) handleDecisionHistory(_ context.Context, _ *mcp.CallToolRequest, input DecisionHistoryInput) (*mcp.CallToolResult, any, error) {
	mcpLog.Printf("tool: decision_history topic=%s", input.Topic)

	history, err := s.store().GetDecisionHistory(input.Topic)
	if err != nil {
		mcpLog.Printf("  error: %v", err)
		return errorResult(fmt.Sprintf("get history failed: %v", err)), nil, nil
	}

	mcpLog.Printf("  found: %d entries", len(history))
	return textResult(formatDecisionHistoryMarkdown(input.Topic, history)), nil, nil
}

func (s *MCPServer) handleDecisionList(ctx context.Context, _ *mcp.CallToolRequest, input DecisionListInput) (*mcp.CallToolResult, any, error) {
	if input.Compact {
		if _, err := parseOriginFlag([]string{"--origin=" + input.Origin}); err != nil {
			return errorResult(err.Error()), nil, nil
		}
		previews, err := compactDecisionList(ctx, s.dbPath, s.store().ListDecisions, input.Effective, input.Origin)
		if err != nil {
			return errorResult(err.Error()), nil, nil
		}
		return textResult(formatDecisionPreviews(previews)), nil, nil
	}
	if input.Effective {
		rows, err := projectDecisionRows(s.dbPath, s.store().ListDecisions, true)
		if err != nil {
			return errorResult(fmt.Sprintf("list decisions failed: %v", err)), nil, nil
		}
		result, _ := loadEffectiveContext(ctx, s.dbPath, "", rows)
		return textResult(result.text()), nil, nil
	}
	mcpLog.Printf("tool: decision_list origin=%s", input.Origin)

	decisions, err := s.store().ListDecisions()
	if err != nil {
		mcpLog.Printf("  error: %v", err)
		return errorResult(fmt.Sprintf("list decisions failed: %v", err)), nil, nil
	}

	switch input.Origin {
	case "", "parent", "peer", "all":
	default:
		return errorResult(fmt.Sprintf("invalid origin %q: want parent, peer, or all", input.Origin)), nil, nil
	}

	// Local rings first so a topic decided nearer wins, matching session
	// init and `aide decision list --origin`.
	seenTopics := make(map[string]bool, len(decisions))
	for _, d := range decisions {
		seenTopics[d.Topic] = true
	}
	var estate []SessionDecision
	if input.Origin == "parent" || input.Origin == "all" {
		estate = append(estate, cascadeDecisions(s.dbPath, seenTopics, nil)...)
	}
	if input.Origin == "peer" || input.Origin == "all" {
		estate = append(estate, peerDecisions(s.dbPath, seenTopics, nil)...)
	}

	mcpLog.Printf("  found: %d decisions (+%d estate)", len(decisions), len(estate))
	return textResult(formatDecisionsMarkdown(decisions) + formatEstateDecisionsMarkdown(estate)), nil, nil
}

// formatEstateDecisionsMarkdown renders non-local decisions as a separate
// section so their provenance stays visible — an agent must be able to tell
// which store a rule came from before editing or superseding it.
func formatEstateDecisionsMarkdown(estate []SessionDecision) string {
	if len(estate) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n## In force from the estate\n\n")
	b.WriteString("Not stored in this project — decided upstream and inherited.\n\n")
	for _, d := range estate {
		fmt.Fprintf(&b, "- %s**%s** (%s): %s\n", d.Applicability.Prefix(), d.Topic, originLabel(d), d.Value)
		if len(d.Supersedes) > 0 {
			fmt.Fprintf(&b, "  Supersedes within this applicability: %s\n", strings.Join(d.Supersedes, ", "))
		}
		if d.Rationale != "" {
			fmt.Fprintf(&b, "  - Rationale: %s\n", d.Rationale)
		}
	}
	return b.String()
}

// ============================================================================
// Message Tools
// ============================================================================

func (s *MCPServer) registerMessageTools() {
	mcp.AddTool(s.server, &mcp.Tool{
		Name:        "message_list",
		Annotations: readOnlyToolAnnotations(),
		Description: `For multi-agent (swarm mode) coordination. List messages for an agent (auto-prunes expired).

**What are messages?**
Inter-agent communication in swarm mode. Messages can be:
- Broadcasts (to all agents)
- Directed (to specific agent_id)
- Typed (info, warning, error, etc.)

**Parameters:**
- agent_id (required): Your agent ID to receive messages for
- include_read: Set true to see already-acknowledged messages

Expired messages (past TTL) are automatically pruned.`,
	}, s.handleMessageList)

	mcp.AddTool(s.server, &mcp.Tool{
		Name: "message_send",
		Description: `For multi-agent (swarm mode) coordination. Send a message to another agent or broadcast to all.

**Message types:**
- "status" — Progress update (e.g., stage transitions)
- "request" — Ask another agent for information or action
- "response" — Reply to a request
- "blocker" — Report something blocking your progress
- "completion" — Signal that your work is done
- "handoff" — Transfer responsibility for a task

**Addressing:**
- Set "to" to a specific agent_id for direct messages
- Omit "to" to broadcast to all agents

**Protocol conventions:**
- Send "status" at each SDLC stage transition
- Send "blocker" when stuck and need help
- Send "completion" when your story/task is done
- Check messages at the start of each stage`,
	}, s.handleMessageSend)

	mcp.AddTool(s.server, &mcp.Tool{
		Name: "message_ack",
		Description: `For multi-agent (swarm mode) coordination. Acknowledge a message you've read.

Acknowledging marks the message as read for your agent_id so it won't
appear in future message_list calls (unless include_read is true).
Acknowledge messages after you've processed them to keep your inbox clean.`,
	}, s.handleMessageAck)
}

func (s *MCPServer) handleMessageList(_ context.Context, _ *mcp.CallToolRequest, input MessageListInput) (*mcp.CallToolResult, any, error) {
	mcpLog.Printf("tool: message_list agent=%s", input.AgentID)

	messages, err := s.store().GetMessages(input.AgentID)
	if err != nil {
		mcpLog.Printf("  error: %v", err)
		return errorResult(fmt.Sprintf("list messages failed: %v", err)), nil, nil
	}

	mcpLog.Printf("  found: %d messages", len(messages))
	result, _ := json.MarshalIndent(messages, "", "  ")
	return textResult(string(result)), nil, nil
}

func (s *MCPServer) handleMessageSend(_ context.Context, _ *mcp.CallToolRequest, input MessageSendInput) (*mcp.CallToolResult, any, error) {
	mcpLog.Printf("tool: message_send from=%s to=%s type=%s", input.From, input.To, input.Type)

	if input.From == "" {
		return errorResult("'from' is required"), nil, nil
	}
	if input.Content == "" {
		return errorResult("'content' is required"), nil, nil
	}

	// Cap content length
	content := input.Content
	if len(content) > 2000 {
		content = content[:2000]
	}

	msg := &memory.Message{
		From:    input.From,
		To:      input.To,
		Content: content,
		Type:    input.Type,
	}

	// Apply custom TTL if specified
	if input.TTLSeconds > 0 {
		msg.CreatedAt = time.Now()
		msg.ExpiresAt = msg.CreatedAt.Add(time.Duration(input.TTLSeconds) * time.Second)
	}

	if err := s.store().AddMessage(msg); err != nil {
		mcpLog.Printf("  error: %v", err)
		return errorResult(fmt.Sprintf("send message failed: %v", err)), nil, nil
	}

	mcpLog.Printf("  sent: id=%d", msg.ID)
	result, _ := json.Marshal(map[string]any{
		"id":      msg.ID,
		"status":  "sent",
		"to":      input.To,
		"type":    input.Type,
		"expires": msg.ExpiresAt.Format(time.RFC3339),
	})
	return textResult(string(result)), nil, nil
}

func (s *MCPServer) handleMessageAck(_ context.Context, _ *mcp.CallToolRequest, input MessageAckInput) (*mcp.CallToolResult, any, error) {
	mcpLog.Printf("tool: message_ack id=%d agent=%s", input.MessageID, input.AgentID)

	if input.AgentID == "" {
		return errorResult("'agent_id' is required"), nil, nil
	}

	if err := s.store().AckMessage(input.MessageID, input.AgentID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return errorResult(fmt.Sprintf("message %d not found", input.MessageID)), nil, nil
		}
		mcpLog.Printf("  error: %v", err)
		return errorResult(fmt.Sprintf("ack message failed: %v", err)), nil, nil
	}

	mcpLog.Printf("  acked")
	return textResult(fmt.Sprintf("Message %d acknowledged by %s", input.MessageID, input.AgentID)), nil, nil
}

// ============================================================================
// Token Intelligence Tools
// ============================================================================

type TokenStatsInput struct {
	SessionID string `json:"session_id,omitempty" jsonschema:"Filter by session ID. Leave empty for all-time stats."`
}

func (s *MCPServer) registerTokenTools() {
	mcp.AddTool(s.server, &mcp.Tool{
		Name:        "token_stats",
		Annotations: readOnlyToolAnnotations(),
		Description: `Get estimated token usage statistics.

Returns observed text accounting and historical estimates, not provider billing.

- accounting: versioned UTF-8 text bytes, estimated tokens with estimator identity,
  separate host/server observations and generated arguments, and missing-evidence counts.
  Host/server stages may overlap and must not be summed. Missing accounting means an older server.
- total_read / total_written / total_delivered / by_tool: compatibility estimates,
  mixing historical measurement methods; not provider usage.
- total_saved / saved_by_tool / by_saving_type: legacy comparison estimates,
  not verified avoided calls or measured causal savings.
- event_count / sessions / calls_by_tool: recorded observations and known sessions;
  missing telemetry is not proof that no call occurred.

Use session_id to see stats for a specific session, or leave empty for all-time.`,
	}, s.handleTokenStats)
}

func (s *MCPServer) handleTokenStats(_ context.Context, _ *mcp.CallToolRequest, input TokenStatsInput) (*mcp.CallToolResult, any, error) {
	mcpLog.Printf("tool: token_stats session=%s", input.SessionID)

	stats, err := s.store().TokenStats(input.SessionID, time.Time{}, time.Time{})
	if err != nil {
		mcpLog.Printf("  error: %v", err)
		return errorResult(fmt.Sprintf("failed to get token stats: %v", err)), nil, nil
	}

	data, err := json.MarshalIndent(stats, "", "  ")
	if err != nil {
		return errorResult(fmt.Sprintf("failed to marshal stats: %v", err)), nil, nil
	}

	return textResult(string(data)), nil, nil
}

// ============================================================================
// Usage Tools (Claude Code token usage statistics)
// ============================================================================
