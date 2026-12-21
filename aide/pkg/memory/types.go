// Package memory provides the core data types for aide.
package memory

import (
	"fmt"
	"strings"
	"time"
)

// Category represents the type of memory entry.
type Category string

const (
	CategoryLearning  Category = "learning"
	CategoryDecision  Category = "decision"
	CategoryIssue     Category = "issue"
	CategoryDiscovery Category = "discovery"
	CategoryBlocker   Category = "blocker"
	CategoryAbandoned Category = "abandoned"
	CategoryGotcha    Category = "gotcha"
	CategoryPattern   Category = "pattern"
	CategorySession   Category = "session"
	CategoryInstinct  Category = "instinct"
)

// CategoryInfo describes a category for help text and tool schemas.
type CategoryInfo struct {
	Category    Category
	Description string
	Reserved    bool // produced by aide itself, not chosen by a caller
}

// AllCategories is the canonical set, ordered by scorer importance.
// Enumerate this rather than hardcoding a list.
var AllCategories = []CategoryInfo{
	{Category: CategoryAbandoned, Description: "a failed or rejected approach, recorded so it is not retried"},
	{Category: CategoryInstinct, Description: "an earned heuristic promoted from a reflect proposal", Reserved: true},
	{Category: CategoryBlocker, Description: "something that stopped progress"},
	{Category: CategoryIssue, Description: "a known problem or its workaround"},
	{Category: CategoryGotcha, Description: "a trap or footgun that cost time"},
	{Category: CategoryDiscovery, Description: "a swarm finding worth sharing"},
	{Category: CategoryDecision, Description: "a choice made, with its rationale"},
	{Category: CategoryLearning, Description: "a technical discovery"},
	{Category: CategoryPattern, Description: "a recurring convention worth following"},
	{Category: CategorySession, Description: "a work log for one session; rarely durable"},
}

// IsValidCategory reports whether c is known.
func IsValidCategory(c Category) bool {
	_, ok := lookupCategory(c)
	return ok
}

// IsReservedCategory reports whether c is aide's to set rather than a caller's.
func IsReservedCategory(c Category) bool {
	info, ok := lookupCategory(c)
	return ok && info.Reserved
}

func lookupCategory(c Category) (CategoryInfo, bool) {
	for _, info := range AllCategories {
		if info.Category == c {
			return info, true
		}
	}
	return CategoryInfo{}, false
}

// CategoryHelp renders "name (what it is)" for each category.
func CategoryHelp(includeReserved bool) string {
	parts := make([]string, 0, len(AllCategories))
	for _, info := range AllCategories {
		if info.Reserved && !includeReserved {
			continue
		}
		parts = append(parts, fmt.Sprintf("%s (%s)", info.Category, info.Description))
	}
	return strings.Join(parts, ", ")
}

// Memory represents a single memory entry.
// Memories are short, transient user preferences or instructions.
type Memory struct {
	ID           string    `json:"id"`
	Category     Category  `json:"category"`
	Content      string    `json:"content"`
	Tags         []string  `json:"tags,omitempty"`
	Priority     float32   `json:"priority"`            // 0.0-1.0, decays over time
	Plan         string    `json:"plan,omitempty"`      // Plan context
	Agent        string    `json:"agent,omitempty"`     // Agent that created it
	Namespace    string    `json:"namespace,omitempty"` // Swarm scope (empty = global)
	AccessCount  uint32    `json:"accessCount"`         // Number of times this memory was retrieved
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
	LastAccessed time.Time `json:"lastAccessed,omitempty"` // Last time this memory was read/searched
}

// TaskStatus represents the state of a swarm task.
type TaskStatus string

const (
	TaskStatusPending TaskStatus = "pending"
	TaskStatusClaimed TaskStatus = "claimed"
	TaskStatusDone    TaskStatus = "done"
	TaskStatusBlocked TaskStatus = "blocked"
)

// TaskHandoff identifies a verified dispatch. Release queues it, claim consumes it.
type TaskHandoff struct {
	TaskID, AgentID, ParentSessionID, Attempt, Revision, Worktree string
	Release                                                       bool
}

// Task represents a swarm task that can be claimed by agents.
type Task struct {
	// ClaimToken is returned once to the winning caller. Board reads omit it.
	ClaimToken      string     `json:"-"`
	ID              string     `json:"id"`
	Title           string     `json:"title"`
	Description     string     `json:"description,omitempty"`
	Status          TaskStatus `json:"status"`
	ClaimedBy       string     `json:"claimedBy,omitempty"`
	ClaimedAt       time.Time  `json:"claimedAt,omitempty"`
	CompletedAt     time.Time  `json:"completedAt,omitempty"`
	Worktree        string     `json:"worktree,omitempty"`
	Attempt         string     `json:"attempt,omitempty"`
	Revision        string     `json:"revision,omitempty"`
	Target          string     `json:"target,omitempty"`
	Result          string     `json:"result,omitempty"`
	ParentSessionID string     `json:"parentSessionId,omitempty"` // Orchestrator session that owns the swarm; empty = solo/project-root
	CreatedAt       time.Time  `json:"createdAt"`
}

// Message represents inter-agent communication.
type Message struct {
	ID              uint64    `json:"id"`
	From            string    `json:"from"`
	To              string    `json:"to,omitempty"` // Empty = broadcast
	Content         string    `json:"content"`
	Type            string    `json:"type,omitempty"`     // Optional: info, warning, error, halt, pause, resume
	Priority        string    `json:"priority,omitempty"` // "high" | "" (normal); high msgs are surfaced mid-flight by the signal hook
	ParentSessionID string    `json:"parentSessionId,omitempty"`
	ReadBy          []string  `json:"readBy,omitempty"`
	CreatedAt       time.Time `json:"createdAt"`
	ExpiresAt       time.Time `json:"expiresAt,omitempty"` // TTL - auto-prune after this time
}

// Decision precedence bands. Precedence is a plain sort key — higher is
// injected earlier — but one threshold carries meaning: at or above
// PrecedenceOverride a decision claims authority over the ordinary set and is
// rendered in its own block ahead of them. Below the threshold, precedence only
// orders decisions within the ordinary block; it makes no claim over anything.
const (
	// PrecedenceDefault is the weight of an ordinary decision.
	PrecedenceDefault = 0
	// PrecedenceOverride is the threshold at and above which a decision is
	// promoted into the overriding block.
	PrecedenceOverride = 100
)

// Decision represents a shared architectural decision with full context.
// Decisions are append-only (latest wins) and can contain rich details.
type Decision struct {
	DecisionContext
	DecisionMetadata
	Checkout   *CheckoutProvenance `json:"checkout,omitempty"`
	Topic      string              `json:"topic"`                // Unique key (e.g., "auth-strategy", "db-schema")
	Decision   string              `json:"decision"`             // Short summary of the decision
	Rationale  string              `json:"rationale,omitempty"`  // Why this decision was made
	Details    string              `json:"details,omitempty"`    // Full content: schemas, code examples, specs
	References []string            `json:"references,omitempty"` // External links, docs, related files
	DecidedBy  string              `json:"decidedBy,omitempty"`  // Who made the decision (agent/user)
	Precedence int                 `json:"precedence,omitempty"` // Injection weight; >= PrecedenceOverride overrides
	CreatedAt  time.Time           `json:"createdAt"`
}

// DecisionMetadata carries the intended audience and authored classification of a revision.
type DecisionMetadata struct {
	ScopeID string        `json:"scope_id,omitempty"`
	Scope   DecisionScope `json:"scope,omitempty"`
	Tags    []string      `json:"tags,omitempty"`
}

type DecisionScope string

const (
	DecisionScopePersonal DecisionScope = "personal"
	DecisionScopeProject  DecisionScope = "project"
	DecisionScopeTeam     DecisionScope = "team"
)

func (m DecisionMetadata) ValidateMetadata() error {
	if strings.Trim(string(m.Scope), "abcdefghijklmnopqrstuvwxyz0123456789-_") != "" ||
		strings.ContainsAny(m.ScopeID, "\r\n\t") || strings.TrimSpace(m.ScopeID) != m.ScopeID {
		return fmt.Errorf("invalid scope %q with ID %q", m.Scope, m.ScopeID)
	}
	for _, tag := range m.Tags {
		if tag == "" || strings.TrimSpace(tag) != tag || strings.ContainsAny(tag, "\r\n\t") {
			return fmt.Errorf("invalid decision tag %q", tag)
		}
	}
	return nil
}

// CheckoutProvenance records where a revision was made, not where it applies.
// It is immutable history and survives checkout cache cleanup.
type CheckoutProvenance struct {
	ID     string `json:"id"`
	Branch string `json:"branch,omitempty"`
	Commit string `json:"commit,omitempty"`
}

// Overrides reports whether the decision claims authority over ordinary
// decisions and should be injected in the overriding block.
func (d *Decision) Overrides() bool { return d.Precedence >= PrecedenceOverride }

// Tombstone kinds for deleted shareable records.
const (
	TombstoneKindMemory        = "memory"         // ID is a memory ULID
	TombstoneKindDecisionTopic = "decision-topic" // ID is a decision topic
)

// Tombstone records the deletion of a shareable record so the deletion
// propagates through share export/import instead of the record resurrecting.
type Tombstone struct {
	ID        string    `json:"id"`   // Memory ULID or decision topic
	Kind      string    `json:"kind"` // TombstoneKindMemory or TombstoneKindDecisionTopic
	DeletedAt time.Time `json:"deletedAt"`
}

// State represents session/agent state (mode, model, etc.)
type State struct {
	Key       string    `json:"key"`             // Unique key (e.g., "mode", "activeSkill", "agent:abc:mode")
	Value     string    `json:"value"`           // State value
	Agent     string    `json:"agent,omitempty"` // Agent ID if agent-specific
	UpdatedAt time.Time `json:"updatedAt"`
}

// Token event type constants.
const (
	TokenEventRead            = "read"             // File was read (tokens = estimated file tokens)
	TokenEventOutlineUsed     = "outline_used"     // code_outline used (saved = full - outline tokens)
	TokenEventReadAvoided     = "read_avoided"     // Smart-read hint heeded (saved = file tokens)
	TokenEventSymbolRead      = "symbol_read"      // code_read_symbol used (saved = full - symbol tokens)
	TokenEventContextInjected = "context_injected" // Proactive context delivery (memories, decisions, skills, enrichment)
)

// TokenEvent projects an observed event for reporting. Token counts are estimates;
// Attrs preserves versioned text measurements and their observation boundary.
type TokenEvent struct {
	Attrs       map[string]string `json:"attrs,omitempty"`
	ID          string            `json:"id"`      // ULID
	SessionID   string            `json:"session"` // Session identifier
	Timestamp   time.Time         `json:"ts"`
	EventType   string            `json:"type"`   // read, outline_used, read_avoided, write, edit
	Tool        string            `json:"tool"`   // Read, code_outline, code_symbols, Edit, Write
	FilePath    string            `json:"file"`   // Relative file path
	Tokens      int               `json:"tokens"` // Estimated tokens for this event
	TokensSaved int               `json:"saved"`  // Estimated tokens saved (for outline/avoided events)
	// StartLine/EndLine optionally identify a span within FilePath. Used by
	// the dashboard's clickable file viewer to scroll/highlight the range.
	// Source events (where FilePath is a label like "session-start") leave
	// these zero.
	StartLine int `json:"start_line,omitempty"`
	EndLine   int `json:"end_line,omitempty"`
}

// TokenStats retains compatibility estimates alongside versioned text accounting.
// Saved fields are legacy comparisons, not verified causal savings.
type TokenStats struct {
	Accounting     *TokenAccounting `json:"accounting,omitempty"`
	TotalRead      int              `json:"total_read"`      // Estimated tokens consumed by reads
	TotalSaved     int              `json:"total_saved"`     // Estimated tokens saved
	TotalWritten   int              `json:"total_written"`   // Estimated tokens output
	TotalDelivered int              `json:"total_delivered"` // Tokens proactively delivered (injections, enrichment)
	EventCount     int              `json:"event_count"`     // Total events
	ByTool         map[string]int   `json:"by_tool"`         // Estimated tokens per tool (spent)
	CallsByTool    map[string]int   `json:"calls_by_tool"`   // Call counts per tool — used by per-tool efficiency chart
	SavedByTool    map[string]int   `json:"saved_by_tool"`   // Estimated saved tokens per tool
	BySavingType   map[string]int   `json:"by_saving_type"`  // Estimated saved tokens by category
	ByDelivery     map[string]int   `json:"by_delivery"`     // Tokens delivered by source (memory, decision, skill, enrichment)
	Sessions       int              `json:"sessions"`        // Unique session count
	ReadCount      int              `json:"read_count"`      // Number of raw Read events
	CodeToolCount  int              `json:"code_tool_count"` // Number of code tool events (outline, symbol_read)
}

// DefaultExcludeTags are tags excluded from all memory queries by default.
// Use --all (CLI) or IncludeAll (programmatic) to bypass this filter.
var DefaultExcludeTags = []string{"forget"}

// SearchOptions configures memory search behavior.
type SearchOptions struct {
	AfterID     string // Exclusive cursor for paged reads in key order.
	Category    Category
	Plan        string
	Tags        []string
	ExcludeTags []string // Exclude memories with any of these tags (default: DefaultExcludeTags)
	Namespace   string   // Filter by namespace (swarm scope)
	Limit       int
	Semantic    bool // Use vector search
	IncludeAll  bool // Bypass ExcludeTags filtering (show everything)
}

// ApplyDefaults sets default ExcludeTags if none are specified and IncludeAll is false.
func (o *SearchOptions) ApplyDefaults() {
	if !o.IncludeAll && o.ExcludeTags == nil {
		o.ExcludeTags = DefaultExcludeTags
	}
	if o.IncludeAll {
		o.ExcludeTags = nil
	}
}

// FilterMemories applies ExcludeTags filtering to a slice of memories.
// This is useful for post-search filtering where the store method doesn't
// natively support ExcludeTags (e.g., SearchMemories).
func FilterMemories(memories []*Memory, excludeTags []string) []*Memory {
	if len(excludeTags) == 0 {
		return memories
	}
	excludeSet := make(map[string]bool, len(excludeTags))
	for _, t := range excludeTags {
		excludeSet[t] = true
	}
	filtered := make([]*Memory, 0, len(memories))
	for _, m := range memories {
		excluded := false
		for _, tag := range m.Tags {
			if excludeSet[tag] {
				excluded = true
				break
			}
		}
		if !excluded {
			filtered = append(filtered, m)
		}
	}
	return filtered
}
