package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"context"

	"github.com/jmylchreest/aide/aide/internal/loom"
	"github.com/jmylchreest/aide/aide/pkg/anchor"
	"github.com/jmylchreest/aide/aide/pkg/checkout"
	"github.com/jmylchreest/aide/aide/pkg/code"
	"github.com/jmylchreest/aide/aide/pkg/config"
	"github.com/jmylchreest/aide/aide/pkg/contextshare"
	"github.com/jmylchreest/aide/aide/pkg/grpcapi"
	"github.com/jmylchreest/aide/aide/pkg/grpcapi/adapter"
	"github.com/jmylchreest/aide/aide/pkg/memory"
	"github.com/jmylchreest/aide/aide/pkg/personalcontext"
	"github.com/jmylchreest/aide/aide/pkg/store"
	"github.com/jmylchreest/aide/aide/pkg/subscription"
	"github.com/jmylchreest/aide/aide/pkg/survey"
)

// SessionInitResult is the JSON output of `aide session init`.
type SessionInitResult struct {
	InjectionTokenBudget     int      `json:"injection_token_budget"`
	Brief                    bool     `json:"brief,omitempty"`
	DecisionsOnly            bool     `json:"decisions_only,omitempty"`
	DecisionsUnavailable     bool     `json:"decisions_unavailable,omitempty"`
	IncompleteDecisionLayers []string `json:"incomplete_decision_layers,omitempty"`
	// State cleanup results
	StateKeysDeleted   int `json:"state_keys_deleted"`
	StaleAgentsCleaned int `json:"stale_agents_cleaned"`

	// Share auto-import results
	SharedImported int `json:"shared_imported,omitempty"`

	// Retention sweep results (direct mode only), per-bucket pruned counts
	RetentionPruned map[string]int `json:"retention_pruned,omitempty"`

	// Memory injection data
	GlobalMemories             []SessionMemory          `json:"global_memories"`
	ProjectMemories            []SessionMemory          `json:"project_memories"`
	ProjectMemoryOverflow      bool                     `json:"project_memory_overflow,omitempty"`
	Decisions                  []SessionDecision        `json:"decisions"`
	RecentSessions             []*SessionGroup          `json:"recent_sessions"`
	PersonalContext            []personalcontext.Record `json:"personal_context,omitempty"`
	PersonalContextDiagnostics []string                 `json:"personal_context_diagnostics,omitempty"`
	LoomContextHash            string                   `json:"loom_context_hash,omitempty"`
	SuppressedGuidance         []suppressedGuidance     `json:"suppressed_guidance,omitempty"`

	// Codebase Map — module entries from the survey modules analyzer,
	// largest first, capped. Empty when the analyzer has never run.
	CodebaseMap     []SessionModule `json:"codebase_map,omitempty"`
	CodebaseMapNote string          `json:"codebase_map_note,omitempty"` // freshness, e.g. "as of a1b2c3d4 — 3 commits behind"

	// Estate — parent projects from the anchor chain (upward) and direct
	// child subprojects from survey (downward). Omitted for standalone
	// repos with no surveyed children.
	Estate *SessionEstate `json:"estate,omitempty"`
}

// SessionEstate is the estate picture for session injection.
type SessionEstate struct {
	Parents     []SessionEstateNode `json:"parents,omitempty"`
	Subprojects []SessionEstateNode `json:"subprojects,omitempty"`
}

// SessionEstateNode is one related project scope.
type SessionEstateNode struct {
	Name     string `json:"name,omitempty"`
	Path     string `json:"path"`
	Evidence string `json:"evidence,omitempty"`
	HasStore bool   `json:"has_store,omitempty"`
}

// SessionModule is one Codebase Map line for JSON output.
type SessionModule struct {
	Name string `json:"name"`
	Size int    `json:"size"`
	Hub  string `json:"hub"`
}

// sessionModuleLimit caps how many modules the Codebase Map carries — it is
// a session-start orientation aid, not the full survey.
const sessionModuleLimit = 12

// SessionMemory is a memory entry for JSON output.
type SessionMemory struct {
	LoomOrigin *loomOrigin `json:"loom_origin,omitempty"`
	Ranking    *memoryRank `json:"ranking,omitempty"`
	ID         string      `json:"id"`
	Category   string      `json:"category"`
	Content    string      `json:"content"`
	Tags       []string    `json:"tags"`
	CreatedAt  string      `json:"created_at"`
	Score      float64     `json:"score"`
}

// SessionDecision is a decision entry for JSON output. Origin fields
// identify estate decisions, or mark a row containing personal defaults only.
type SessionDecision struct {
	Expandable      bool   `json:"expandable,omitempty"`
	Revision        string `json:"revision,omitempty"`
	ProjectRevision string `json:"project_revision,omitempty"`
	memory.DecisionMetadata
	Details     string                     `json:"details,omitempty"`
	DecidedBy   string                     `json:"decided_by,omitempty"`
	References  []string                   `json:"references,omitempty"`
	Checkout    *memory.CheckoutProvenance `json:"checkout,omitempty"`
	LoomOrigins []loomOrigin               `json:"loom_origins,omitempty"`
	memory.DecisionContext
	Topic      string `json:"topic"`
	Value      string `json:"value"`
	Rationale  string `json:"rationale,omitempty"`
	Precedence int    `json:"precedence,omitempty"`
	CreatedAt  string `json:"created_at"`
	Origin     string `json:"origin,omitempty"`
	OriginName string `json:"origin_name,omitempty"`
	// OriginKind distinguishes non-local decisions: "parent" (anchor-chain
	// cascade), "peer" (subscription layer), or "personal". Empty means local.
	OriginKind string `json:"origin_kind,omitempty"`
	// Assessment carries one ready-to-render entry for a topic with personal defaults.
	Assessment string `json:"assessment,omitempty"`
}

func cmdSession(dbPath string, args []string) error {
	return dispatchSubcmd("session", args, printSessionUsage, []subcmd{
		{name: "init", handler: func(a []string) error { return sessionInit(dbPath, a) }},
		{name: "context", handler: func(a []string) error { return sessionContext(dbPath, a) }},
		{name: "end", handler: func(a []string) error { return sessionEnd(dbPath, a) }},
	})
}

func printSessionUsage() {
	fmt.Println(`aide session - Session lifecycle commands

Usage:
  aide session <subcommand> [arguments]

Subcommands:
  init       Initialize a new session (reset state, cleanup, fetch context)
  context    Fetch session context without running startup cleanup or import
  end        End a session (record end message, clear transient state)

Options:
  init and context:
    --brief              Seed rules, memory previews and a short project overview
    --full               Return complete context even with progressive disclosure enabled
    --project=NAME       Project name for memory filtering
    --session-limit=N    Number of recent sessions to include (default: 3)
  init only:
    --cleanup-age=DUR    Max age for stale agent entries (default: 30m)
    --preserve-mode     Leave the shared project mode in place
    --share-import       Import shared data from .aide/shared/ on session start
    --format=json        Output as JSON (default)
  context:
    --decisions-only     Refresh progressive rules without loading project memories or surveys
    --refresh-decisions  Refresh progressive rules even when the supplied Loom hash matches
    --project=NAME       Project name for memory filtering
    --session-limit=N    Number of recent sessions to include (default: 3)
    --if-loom-unchanged=HASH  Return only an unchanged marker when Loom inputs match
    --harness-context-stdin  Read JSON containing already_injected absolute file paths
  end:
    --session=ID         Session ID to end (required)
    --duration=MS        Session duration in milliseconds (optional)

Environment:
  AIDE_SHARE_AUTO_IMPORT=1   Enable auto-import of shared data on session init
  AIDE_CONTEXT_DISCLOSURE_MODE  Override context.disclosure_mode (complete or progressive)

Examples:
  aide session init --project=myapp
  aide session init --project=myapp --share-import
  aide session init --project=myapp --cleanup-age=1h --session-limit=5
  aide session end --session=abc123 --duration=45000`)
}

// sessionStateKeys: counters are written session-scoped by hooks; `mode`
// stays GLOBAL by design (sessionless writers, shared swarm mode — see the
// note in src/core/aide-client.ts; promotion was tried and reverted).
// Session init deletes the global spellings as stale-value hygiene; session
// end deliberately does NOT — another session may still be live.
var sessionStateKeys = []string{
	"mode",
	"startedAt",
	"agentCount",
	"toolCalls",
	"lastToolUse",
	"lastTool",
}

// sessionEnd performs session teardown in a single invocation, mirroring the
// startup consolidation in sessionInit. It is spawned detached by the
// session-end hooks, so teardown is best-effort: every step runs and failures
// are reported together rather than aborting at the first error.
//  1. Broadcast a system message recording the session end
//  2. Clear session-scoped state (agent:<sessionID>:*) — this covers the
//     session's own mode/counters; global keys are left alone because other
//     sessions sharing the store may still be live
//  3. Record last-session metrics
func sessionEnd(dbPath string, args []string) error {
	sessionID := parseFlag(args, "--session=")
	if sessionID == "" {
		return fmt.Errorf("usage: aide session end --session=SESSION_ID [--duration=MS]")
	}
	// A bad duration must not abort teardown (the hook spawns this detached
	// and discards stderr — aborting here would silently skip cleanup).
	// Degrade to no-duration and report the error alongside the teardown.
	durationMS := 0
	var errs []error
	if s := parseFlag(args, "--duration="); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n >= 0 {
			durationMS = n
		} else {
			errs = append(errs, fmt.Errorf("invalid --duration= value %q: expected milliseconds (teardown ran without it)", s))
		}
	}

	backend, err := NewBackend(dbPath)
	if err != nil {
		return err
	}
	defer backend.Close()

	content := fmt.Sprintf("Session %s ended", sessionID)
	if durationMS > 0 {
		content = fmt.Sprintf("Session %s ended (%ds)", sessionID, (durationMS+500)/1000)
	}
	if _, err := backend.SendMessageWithOpts("system", "", content, "system", DefaultMessageTTLSeconds, MessageSendOpts{}); err != nil {
		errs = append(errs, fmt.Errorf("send session-end message: %w", err))
	}

	cleared, err := backend.ClearState(sessionID)
	if err != nil {
		errs = append(errs, fmt.Errorf("clear agent state: %w", err))
	}

	if durationMS > 0 {
		if err := backend.SetState("last_session_duration", strconv.Itoa(durationMS), ""); err != nil {
			errs = append(errs, fmt.Errorf("set last_session_duration: %w", err))
		}
	}
	if err := backend.SetState("last_session_end", time.Now().UTC().Format(time.RFC3339), ""); err != nil {
		errs = append(errs, fmt.Errorf("set last_session_end: %w", err))
	}

	deleteSessionAnchor(sessionID)

	if published := sessionEndPublish(backend, dbPath); published > 0 {
		fmt.Printf("Published decisions to %d subscription(s)\n", published)
	}

	fmt.Printf("Session %s ended: cleared %d session-scoped state entries\n", sessionID, cleared)
	return errors.Join(errs...)
}

// sessionEndPublish pushes publish-enabled subscriptions on teardown —
// the write-side twin of session-start's cache refresh. Sessions are
// where decisions get made, so the session ending IS the publish event;
// no external scheduler needed. Best-effort under one shared deadline:
// an offline remote never blocks teardown, and the next session's end
// retries implicitly (unpublished records are still new then). Shares
// the cascade's kill switch: AIDE_CASCADE_DISABLED stops decisions
// crossing project boundaries in BOTH directions. Returns how many
// subscriptions shipped something.
func sessionEndPublish(backend *Backend, dbPath string) int {
	if v := os.Getenv("AIDE_CASCADE_DISABLED"); v == "1" || strings.EqualFold(v, "true") {
		return 0
	}
	subs := config.Get().Subscriptions
	root := store.ProjectRootFromDB(dbPath)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	published := 0
	for _, sub := range subs {
		if !sub.Publish {
			continue
		}
		pushed, err := subscription.Publish(ctx, root, sub, publishWrite(backend))
		if err != nil {
			// One line per failure keeps chronic problems (dead remote,
			// bad auth) diagnosable without failing teardown.
			fmt.Fprintf(os.Stderr, "warning: publish failed: %v\n", err)
			continue
		}
		if pushed {
			published++
		}
	}
	return published
}

// sessionInit performs all session startup in a single DB open:
// 1. Delete global state keys (mode, startedAt, etc.)
// 2. Cleanup stale agent state entries
// 3. Fetch global memories (scope:global)
// 4. Fetch project memories (project:<name>)
// 5. Fetch decisions (latest per topic)
// 6. Fetch recent session memories
func sessionInit(dbPath string, args []string) error {
	cleanupAge := DefaultSessionCleanupAge

	if dur := parseFlag(args, "--cleanup-age="); dur != "" {
		if d, err := time.ParseDuration(dur); err == nil {
			cleanupAge = d
		}
	}
	sessionLimit, err := parseIntFlag(args, "--session-limit=", DefaultSessionLimit)
	if err != nil {
		return err
	}

	backend, err := NewBackend(dbPath)
	if err != nil {
		return err
	}
	defer backend.Close()

	result := SessionInitResult{}

	// A mode can start while another OpenCode location is initializing.
	preserveMode := hasFlag(args, "--preserve-mode")
	for _, key := range sessionStateKeys {
		if preserveMode && key == "mode" {
			continue
		}
		if err := backend.DeleteState(key); err == nil {
			result.StateKeysDeleted++
		}
	}

	// 2. Cleanup stale agent state
	cleaned, err := backend.CleanupState(cleanupAge)
	if err == nil {
		result.StaleAgentsCleaned = cleaned
	}

	// 2b. Retention sweep (direct mode only; the daemon runs its own loop).
	// Rate-limited to once per hour so swarm session starts stay cheap.
	if pruned := backend.RetentionSweep(); len(pruned) > 0 {
		result.RetentionPruned = pruned
	}

	// 3. Auto-import shared data if enabled. The per-record and legacy layouts
	// share .aide/shared/. Import is governed by the share.{decisions,memories}
	// .import policy and filters (decisions on, memories off by default), so the
	// documented behaviour change applies here too: teammate memories no longer
	// auto-import unless opted in. Share errors never fail session init.
	shareImport := hasFlag(args, "--share-import") || config.Get().Share.AutoImport
	if shareImport {
		sharedDir := filepath.Join(store.ProjectRootFromDB(dbPath), ".aide", "shared")
		if _, statErr := os.Stat(sharedDir); statErr == nil {
			result.SharedImported = autoImportShared(backend, sharedDir)
		}
	}

	return writeSessionContext(backend, args, sessionLimit, true, &result)
}

// Explicit flags only change this request, leaving the project's setting intact.
func sessionDisclosureEnabled(args []string) bool {
	return !hasFlag(args, "--full") &&
		(hasFlag(args, "--brief") || config.Get().Context.DisclosureMode == config.DisclosureProgressive)
}

func writeSessionContext(backend *Backend, args []string, sessionLimit int, refreshPeers bool, result *SessionInitResult) error {
	if validateProjectRoot(backend.dbPath) {
		sessionFetchContext(backend, parseFlag(args, "--project="), sessionLimit, refreshPeers, result)
		if sessionDisclosureEnabled(args) {
			*result = sessionBrief(*result)
		}
	}
	sessionInitDefaults(result)

	out, err := json.Marshal(result)
	if err != nil {
		return fmt.Errorf("failed to marshal result: %w", err)
	}
	fmt.Println(string(out))
	return nil
}

// sessionContext refreshes model context without resetting an active session or importing data.
func sessionContext(dbPath string, args []string) error {
	if hasFlag(args, "--decisions-only") {
		if !sessionDisclosureEnabled(args) {
			return skipSessionDecisions()
		}
		return sessionDecisionContext(dbPath, readSessionLoom())
	}
	project := parseFlag(args, "--project=")
	sessionLimit, err := parseIntFlag(args, "--session-limit=", DefaultSessionLimit)
	if err != nil {
		return err
	}

	loomInputs := readSessionLoom()
	if hasFlag(args, "--harness-context-stdin") {
		loomInputs, err = loomInputs.withHarnessContext(os.Stdin)
		if err != nil {
			return err
		}
	}
	if previous := parseFlag(args, "--if-loom-unchanged="); previous != "" && previous == loomInputs.Hash {
		// The Loom hash cannot detect changes to project or inherited rules.
		if hasFlag(args, "--refresh-decisions") && sessionDisclosureEnabled(args) {
			return sessionDecisionContext(dbPath, loomInputs)
		}
		return printJSON(struct {
			NotModified bool `json:"not_modified"`
		}{true})
	}
	var result SessionInitResult
	if validateProjectRoot(dbPath) {
		backend, err := NewBackend(dbPath)
		if err != nil {
			return err
		}
		defer backend.Close()
		fetchSessionContext(backend, project, sessionLimit, false, &result, loomInputs)
		if sessionDisclosureEnabled(args) {
			result = sessionBrief(result)
		}
	}
	sessionInitDefaults(&result)
	return printJSON(result)
}

// autoImportShared imports shared data from sharedDir at session init under the
// share.{decisions,memories}.import policy. It runs the per-record importer when
// that layout is present and the legacy importer when flat aggregate files
// remain. All errors are warnings on stderr — session init must never fail on a
// share error. Returns the number of records imported.
func autoImportShared(backend *Backend, sharedDir string) int {
	share := config.Get().Share
	importDecisions := share.DecisionImportEnabled()
	importMemories := share.MemoryImportEnabled()

	imported := 0
	if hasPerRecordLayout(sharedDir) {
		now := time.Now()
		stats, err := contextshare.Import(backend.Store(), backend.TombstoneStore(), sharedDir, contextshare.ImportOptions{
			Now:            now,
			LastImport:     lastImportAt(backend, sharedDir),
			Decisions:      importDecisions,
			Memories:       importMemories,
			DecisionFilter: toFilter(share.DecisionImportFilter()),
			MemoryFilter:   toFilter(share.MemoryImportFilter()),
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "warning: shared auto-import skipped: %v\n", err)
		} else {
			imported += stats.DecisionsImported + stats.MemoriesImported
			if err := recordImportAt(backend, sharedDir, now); err != nil {
				fmt.Fprintf(os.Stderr, "warning: could not record share import time: %v\n", err)
			}
		}
	}
	if hasLegacyRecords(sharedDir) {
		if importDecisions {
			n, _, err := shareImportDecisions(backend, sharedDir, false)
			if err != nil {
				fmt.Fprintf(os.Stderr, "warning: legacy decision auto-import skipped: %v\n", err)
			} else {
				imported += n
			}
		}
		if importMemories {
			n, _, err := shareImportMemories(backend, sharedDir, false)
			if err != nil {
				fmt.Fprintf(os.Stderr, "warning: legacy memory auto-import skipped: %v\n", err)
			} else {
				imported += n
			}
		}
	}
	return imported
}

type suppressedGuidance struct {
	SourceID string `json:"source_id"`
	Path     string `json:"path"`
}

type sessionLoom struct {
	Disabled   bool
	Read       personalcontext.ReadResult
	Teams      []string
	Hash       string
	Suppressed []suppressedGuidance
}

func readSessionLoom() sessionLoom {
	var snapshot sessionLoom
	// Direct session queries remain available when automatic injection is off.
	snapshot.Disabled = !config.Get().Context.InjectionEnabled
	if !snapshot.Disabled {
		snapshot.Read, snapshot.Teams = loom.Read()
	}
	// An empty collection hash means Loom is disabled. Clients can then skip
	// the per-request refresh until the next session starts.
	if snapshot.Read.Hash == "" {
		return snapshot
	}
	// The collection hash covers records. Admission, diagnostics and the
	// injection budget can change even when all those records stay identical.
	snapshot.Hash = personalcontext.HashJSON(struct {
		Collection  string
		Diagnostics []string
		Teams       []string
		Budget      int
		Scoring     memory.ScoringConfig
	}{snapshot.Read.Hash, snapshot.Read.Diagnostics, snapshot.Teams,
		config.Get().Context.InjectionTokenBudget, memoryScoringConfig()})
	return snapshot
}

// Harness evidence applies to this read only. It never changes Loom's shared
// inventory, watcher, or snapshot used by other sessions.
func (snapshot sessionLoom) withHarnessContext(input io.Reader) (sessionLoom, error) {
	data, err := io.ReadAll(io.LimitReader(input, personalcontext.MaxRequest+1))
	if err != nil {
		return snapshot, err
	}
	var report struct {
		AlreadyInjected []string `json:"already_injected"`
	}
	if len(data) > personalcontext.MaxRequest || json.Unmarshal(data, &report) != nil || len(report.AlreadyInjected) > 512 {
		return snapshot, errors.New("invalid harness context report")
	}
	reported := make(map[string]bool, len(report.AlreadyInjected))
	for _, path := range report.AlreadyInjected {
		if !filepath.IsAbs(path) {
			continue
		}
		resolved, err := filepath.EvalSymlinks(path)
		if err == nil {
			reported[personalcontext.SourceFileID(resolved)] = true
		}
	}
	var kept []personalcontext.Record
	var skipped []string
	for _, record := range snapshot.Read.Records {
		if (record.Kind == "guidance" || record.Kind == "reference") && reported[record.SourceFileID] {
			snapshot.Suppressed = append(snapshot.Suppressed, suppressedGuidance{record.SourceID, record.SourcePath})
			skipped = append(skipped, record.Hash)
			continue
		}
		kept = append(kept, record)
	}
	if len(skipped) > 0 {
		snapshot.Read.Records = kept
		snapshot.Hash = personalcontext.HashJSON(struct {
			Base    string
			Skipped []string
		}{snapshot.Hash, skipped})
	}
	return snapshot, nil
}

// sessionFetchContext gathers memories, decisions, and recent sessions.
// When memory scoring is enabled (default), memories are sorted by computed
// priority score (highest first). When scoring is disabled via
// AIDE_MEMORY_SCORING_DISABLED=1, chronological ULID order is preserved.
func sessionFetchContext(backend *Backend, project string, sessionLimit int, refreshPeers bool, result *SessionInitResult) {
	fetchSessionContext(backend, project, sessionLimit, refreshPeers, result, readSessionLoom())
}

func fetchSessionContext(backend *Backend, project string, sessionLimit int, refreshPeers bool, result *SessionInitResult, loomInputs sessionLoom) {
	result.LoomContextHash = loomInputs.Hash
	result.SuppressedGuidance = loomInputs.Suppressed
	now := time.Now()
	cfg := memoryScoringConfig()

	if project == "" {
		project, _ = anchor.ProjectIdentity(store.ProjectRootFromDB(backend.dbPath))
	}

	// Shared token budget across global + project injected memories. Highest-
	// scored first; once the budget is exhausted, remaining (lower-ranked)
	// memories are dropped whole. 0 disables the budget. Global goes first
	// because user preferences carry the top category weight. budgetState
	// carries the running remaining-tokens and whether anything has been kept
	// yet (the single top-scored memory is always kept — see takeWithinBudget).
	bs := &budgetState{budget: config.Get().Context.InjectionTokenBudget}
	bs.remaining = bs.budget

	// Retrieve eligible records in pages so the daemon response and ranking pool
	// stay bounded even when a project has years of memories.
	seen := make(map[string]bool)
	sessions := make(recentSessionCollector)
	selectRanked := func(category memory.Category, tag string, maximum int) ([]memory.ScoredMemory, bool) {
		var best []memory.ScoredMemory
		overflow := false
		err := visitSessionMemories(backend, category, tag, func(page []*memory.Memory) {
			var eligible []*memory.Memory
			for _, m := range page {
				if !personalcontext.AppliesToProject(m.Tags, project) {
					continue
				}
				if category == "" && sessionLimit > 0 {
					sessions.add(m)
				}
				if !seen[m.ID] && !memory.HasAnyTag(m.Tags, []string{"partial", "session-summary"}) {
					eligible = append(eligible, m)
				}
			}
			best = append(best, scoreAndSort(eligible, now, cfg)...)
			if cfg.ScoringEnabled {
				sort.SliceStable(best, func(i, j int) bool { return best[i].Score > best[j].Score })
			}
			if len(best) > maximum {
				overflow = true
				best = best[:maximum]
			}
		})
		if err != nil {
			return nil, false
		}
		return best, overflow
	}
	globals, _ := selectRanked("global", "scope:global", 100)
	for _, sm := range globals {
		if !bs.take(sm.Memory.Content) {
			break
		}
		seen[sm.Memory.ID] = true
		result.GlobalMemories = append(result.GlobalMemories, memoryToSession(sm.Memory, sm.Score))
	}

	rows, err := collectProjectDecisionRows(backend.dbPath, backend.ListDecisions, refreshPeers, result)
	result.Decisions = rows
	result.DecisionsUnavailable = err != nil
	var contextRecords []personalcontext.Record
	if !loomInputs.Disabled {
		assessed, records := rankProjectContext(backend.dbPath, "", result.Decisions, loomInputs.Read, loomInputs.Teams)
		result.Decisions = assessed.Decisions
		result.PersonalContextDiagnostics = assessed.Diagnostics
		contextRecords = records
	}

	var projectMems []*memory.Memory
	if project != "" {
		selected, overflow := selectRanked("", "", DefaultProjectMemoryLimit)
		result.ProjectMemoryOverflow = overflow
		for _, item := range selected {
			projectMems = append(projectMems, item.Memory)
		}
	}
	ranked := sessionProjectMemories(projectMems, result.GlobalMemories, contextRecords, now, cfg)
	if len(ranked) > DefaultProjectMemoryLimit {
		ranked = ranked[:DefaultProjectMemoryLimit]
		result.ProjectMemoryOverflow = true
	}
	for _, item := range ranked {
		if !bs.take(item.Content) {
			result.ProjectMemoryOverflow = true
			break
		}
		seen[item.ID] = true
		result.ProjectMemories = append(result.ProjectMemories, item)
	}
	// Keep the reader's per-source file order after applying the existing budget.
	for _, record := range contextRecords {
		if record.Kind != "memory" {
			if !bs.take(record.Content) {
				break
			}
			result.PersonalContext = append(result.PersonalContext, record)
		}
	}
	// Keep optional history within its own allowance. Decisions are independent.
	remaining := bs.budget
	var history []*SessionGroup
	for _, g := range sessions.latest(sessionLimit) {
		kept := g.Memories[:0]
		for _, m := range g.Memories {
			if seen[m.ID] {
				continue
			}
			cost := code.EstimateTokensForText(m.Content)
			if bs.budget > 0 && cost > remaining {
				continue
			}
			remaining -= cost
			kept = append(kept, m)
		}
		g.Memories = kept
		if len(kept) > 0 {
			history = append(history, g)
		}
	}
	result.RecentSessions = history

	if config.Get().Context.IncludeCodebaseMap {
		sessionFetchCodebaseMap(backend, result)
	}
	sessionFetchEstate(backend, result)
}

type memoryRank struct {
	BaseScore      float64 `json:"base_score"`
	ScopeBias      int     `json:"scope_bias"`
	WeightModifier int     `json:"weight_modifier"`
	EffectiveScore float64 `json:"effective_score"`
	ScoringEnabled bool    `json:"scoring_enabled"`
	RecencyPoints  float64 `json:"recency_points"`
	ManualPriority bool    `json:"manual_priority"`
}

func rankMemory(m *memory.Memory, now time.Time, cfg memory.ScoringConfig, bias, modifier int) memoryRank {
	score := memory.ScoreMemoryDetailed(m, now, cfg)
	return memoryRank{
		BaseScore: 100 * score.Total, ScopeBias: bias, WeightModifier: modifier,
		EffectiveScore: 100*score.Total + float64(bias+modifier), ScoringEnabled: cfg.ScoringEnabled,
		RecencyPoints: 100 * score.RecencyWeighted, ManualPriority: score.ManualOverride,
	}
}

func memoryScopeBias(scope memory.DecisionScope) int {
	switch scope {
	case memory.DecisionScopeProject:
		return 10
	case memory.DecisionScopeTeam:
		return 5
	default:
		return 0
	}
}

type loomOrigin struct {
	StoreID        string               `json:"store_id,omitempty"`
	ProjectTags    []string             `json:"project_tags,omitempty"`
	SourceID       string               `json:"source_id"`
	Hash           string               `json:"hash"`
	Scope          memory.DecisionScope `json:"scope"`
	ScopeID        string               `json:"scope_id,omitempty"`
	CreatedAt      string               `json:"created_at,omitempty"`
	WeightModifier int                  `json:"weight_modifier"`
	Precedence     *int                 `json:"precedence,omitempty"`
}

func recordOrigin(record personalcontext.Record) loomOrigin {
	var projectTags []string
	if record.Scope == memory.DecisionScopePersonal {
		for _, tag := range record.Tags {
			if strings.HasPrefix(tag, "project:") {
				projectTags = append(projectTags, tag)
			}
		}
	}
	return loomOrigin{
		StoreID: record.StoreID, ProjectTags: projectTags,
		SourceID: record.SourceID, Hash: record.Hash, Scope: record.Scope, ScopeID: record.ScopeID,
		CreatedAt: record.CreatedAt, WeightModifier: record.WeightModifier, Precedence: record.Precedence,
	}
}

func sessionProjectMemories(native []*memory.Memory, global []SessionMemory, records []personalcontext.Record, now time.Time, cfg memory.ScoringConfig) []SessionMemory {
	seen := make(map[string]bool)
	for _, entry := range global {
		seen[entry.ID] = true
	}
	for _, entry := range native {
		seen[entry.ID] = true
	}
	var candidates []personalcontext.Record
	for _, record := range records {
		if record.Memory == nil || seen[record.Memory.ID] ||
			memory.HasAnyTag(record.Memory.Tags, []string{"partial", "forget"}) {
			continue
		}
		seen[record.Memory.ID] = true
		candidates = append(candidates, record)
	}
	result := make([]SessionMemory, 0, len(native)+len(candidates))
	if len(candidates) == 0 {
		for _, scored := range scoreAndSort(native, now, cfg) {
			result = append(result, memoryToSession(scored.Memory, scored.Score))
		}
		return result
	}
	for _, m := range native {
		ranking := rankMemory(m, now, cfg, memoryScopeBias(memory.DecisionScopeProject), 0)
		item := memoryToSession(m, ranking.BaseScore/100)
		item.Ranking = &ranking
		result = append(result, item)
	}
	for _, record := range candidates {
		m := record.Memory
		ranking := rankMemory(m, now, cfg, memoryScopeBias(record.Scope), record.WeightModifier)
		item := memoryToSession(m, ranking.BaseScore/100)
		origin := recordOrigin(record)
		item.LoomOrigin, item.Ranking = &origin, &ranking
		result = append(result, item)
	}
	if cfg.ScoringEnabled {
		slices.SortStableFunc(result, func(a, b SessionMemory) int {
			return cmp.Compare(b.Ranking.EffectiveScore, a.Ranking.EffectiveScore)
		})
	}
	return result
}

func sessionProjectDecisions(backend *Backend) ([]SessionDecision, error) {
	return projectDecisionRows(backend.dbPath, backend.ListDecisions, true)
}

func projectDecisionRows(dbPath string, list func() ([]*memory.Decision, error), refreshPeers bool) ([]SessionDecision, error) {
	// Effective lookups have no previous snapshot to reconcile. A missing
	// higher-priority layer could make an inherited or personal fallback
	// appear authoritative, so report the incomplete lookup before ranking.
	var status SessionInitResult
	rows, err := collectProjectDecisionRows(dbPath, list, refreshPeers, &status)
	if err != nil {
		return nil, err
	}
	if len(status.IncompleteDecisionLayers) > 0 {
		return nil, fmt.Errorf("incomplete decision lookup (%s unavailable); retry or inspect local decisions only", strings.Join(status.IncompleteDecisionLayers, ", "))
	}
	return rows, nil
}

// A failed optional layer cannot revoke previous decisions from that layer.
func (r *SessionInitResult) incompleteDecisionLayer(layer string) {
	if r != nil && !slices.Contains(r.IncompleteDecisionLayers, layer) {
		r.IncompleteDecisionLayers = append(r.IncompleteDecisionLayers, layer)
	}
}

func collectProjectDecisionRows(dbPath string, list func() ([]*memory.Decision, error), refreshPeers bool, result *SessionInitResult) ([]SessionDecision, error) {
	var rows []SessionDecision
	// Own decisions first (latest per topic), then the estate cascade.
	seenTopics := make(map[string]bool)
	decisions, err := list()
	if err == nil {
		latest := latestDecisionsByTopic(decisions)
		// Ranging a map made this block reorder on every session, which is
		// noise in agent context and defeats prompt caching on the prefix.
		// Same fix as `aide decision list`.
		topics := make([]string, 0, len(latest))
		for t := range latest {
			topics = append(topics, t)
		}
		sort.Strings(topics)
		for _, t := range topics {
			d := latest[t]
			seenTopics[d.Topic] = true
			rows = append(rows, sessionDecision(d))
		}
	}
	rows = append(rows, cascadeDecisions(dbPath, seenTopics, result)...)
	if refreshPeers {
		rows = append(rows, peerDecisions(dbPath, seenTopics, result)...)
	} else {
		rows = append(rows, collectPeerDecisions(dbPath, seenTopics, subscription.CachedRoot, result)...)
	}

	// Highest precedence first so guardrails lead the injected block; the
	// ring order (local > parent > peer) is preserved within a weight, and
	// each ring is already topic-sorted, so the result is fully deterministic.
	sort.SliceStable(rows, func(i, j int) bool {
		return rows[i].Precedence > rows[j].Precedence
	})

	return rows, err
}

func sessionDecision(d *memory.Decision) SessionDecision {
	return SessionDecision{
		DecisionContext: d.DecisionContext, DecisionMetadata: d.DecisionMetadata,
		Topic: d.Topic, Value: d.Decision, Rationale: d.Rationale, Details: d.Details,
		DecidedBy: d.DecidedBy, References: d.References, Checkout: d.Checkout,
		Precedence: d.Precedence, CreatedAt: d.CreatedAt.Format(time.RFC3339Nano),
	}
}

// latestDecisionsByTopic reduces an append-only decision list to the
// newest entry per topic.
func latestDecisionsByTopic(decisions []*memory.Decision) map[string]*memory.Decision {
	latest := make(map[string]*memory.Decision)
	for _, d := range decisions {
		if existing, ok := latest[d.Topic]; !ok || d.CreatedAt.After(existing.CreatedAt) {
			latest[d.Topic] = d
		}
	}
	return latest
}

// cascadeDecisions returns ancestors' decisions, nearest-first, for topics
// not already decided nearer. Cascaded entries carry origin provenance.
// Kill switch: AIDE_CASCADE_DISABLED=1. Solo repos are unaffected — no
// parents, no cascade, no cost.
//
// seenTopics is read and updated so callers can layer rings in precedence
// order (local > ancestors > peers); shared by session init and
// `aide decision list --origin`.
func cascadeDecisions(dbPath string, seenTopics map[string]bool, result *SessionInitResult) []SessionDecision {
	if v := os.Getenv("AIDE_CASCADE_DISABLED"); v == "1" || strings.EqualFold(v, "true") {
		return nil
	}
	var out []SessionDecision
	a := resolveAnchor(store.ProjectRootFromDB(dbPath))
	for _, link := range a.Chain[1:] {
		parentDecisions, err := readStoreDecisions(computeDBPath(link.Root))
		// A VCS ancestor need not have an AIDE store.
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			result.incompleteDecisionLayer("parent")
		}
		if len(parentDecisions) == 0 {
			continue
		}
		name, _ := anchor.ProjectIdentity(link.Root)
		// Topic-sorted: injection order must be deterministic across runs.
		latest := latestDecisionsByTopic(parentDecisions)
		topics := make([]string, 0, len(latest))
		for t := range latest {
			topics = append(topics, t)
		}
		sort.Strings(topics)
		for _, topic := range topics {
			if seenTopics[topic] {
				continue
			}
			seenTopics[topic] = true
			d := latest[topic]
			row := sessionDecision(d)
			row.Origin, row.OriginName, row.OriginKind = link.Root, name, "parent"
			out = append(out, row)
		}
	}
	return out
}

// peerSyncMaxAge is how stale a subscription cache may be before session
// init attempts a refresh fetch.
const peerSyncMaxAge = time.Hour

// peerDecisions returns subscribed peers' decisions, the outermost
// precedence ring (local > ancestors > peers, subscription order among
// peers). Cache-first and offline-silent: one short deadline is shared
// across any refresh fetches, and a failed fetch serves the stale cache.
// Shares the cascade's kill switch.
//
// seenTopics is read and updated so callers can layer rings in precedence
// order; shared by session init and `aide decision list --origin`.
func peerDecisions(dbPath string, seenTopics map[string]bool, result *SessionInitResult) []SessionDecision {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return collectPeerDecisions(dbPath, seenTopics, func(root string, sub config.SubscriptionConfig) (string, error) {
		return subscription.EnsureFresh(ctx, root, sub, peerSyncMaxAge)
	}, result)
}

func collectPeerDecisions(dbPath string, seenTopics map[string]bool, shareRootFor func(string, config.SubscriptionConfig) (string, error), result *SessionInitResult) []SessionDecision {
	if v := os.Getenv("AIDE_CASCADE_DISABLED"); v == "1" || strings.EqualFold(v, "true") {
		return nil
	}
	subs := config.Get().Subscriptions
	if len(subs) == 0 {
		return nil
	}
	var out []SessionDecision
	root := store.ProjectRootFromDB(dbPath)
	for _, sub := range subs {
		shareRoot, err := shareRootFor(root, sub)
		if err != nil {
			result.incompleteDecisionLayer("peer")
			continue
		}
		latest, err := subscription.ReadDecisions(shareRoot)
		if err != nil {
			result.incompleteDecisionLayer("peer")
			continue
		}
		topics := make([]string, 0, len(latest))
		for t := range latest {
			topics = append(topics, t)
		}
		sort.Strings(topics)
		for _, topic := range topics {
			if seenTopics[topic] {
				continue
			}
			seenTopics[topic] = true
			d := latest[topic]
			row := sessionDecision(d)
			row.Origin, row.OriginName, row.OriginKind = "peer:"+sub.Name, sub.Name, "peer"
			out = append(out, row)
		}
	}
	return out
}

// Keep prompt-time reads off the writable database and search index. The
// caller decides whether a failed read can be treated as an absent source.
func readStoreDecisions(dbPath string) ([]*memory.Decision, error) {
	if grpcapi.SocketExistsForDB(dbPath) {
		client, err := grpcapi.NewClientForDB(dbPath)
		if err != nil {
			return nil, err
		}
		defer client.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		resp, err := client.Decision.List(ctx, &grpcapi.DecisionListRequest{})
		if err != nil {
			return nil, err
		}
		return adapter.ProtoToDecisions(resp.Decisions), nil
	}

	st, err := store.NewReadOnlyBoltStore(dbPath)
	if err != nil {
		return nil, err
	}
	defer st.Close()
	return st.ListDecisions()
}

// sessionFetchEstate assembles the estate picture: parents from the anchor
// chain (re-resolved, cheap), direct children from the survey subproject
// entries when the topology analyzer has run.
func sessionFetchEstate(backend *Backend, result *SessionInitResult) {
	estate := &SessionEstate{}

	a := resolveAnchor(store.ProjectRootFromDB(backend.dbPath))
	for _, link := range a.Chain[1:] {
		name, _ := anchor.ProjectIdentity(link.Root)
		estate.Parents = append(estate.Parents, SessionEstateNode{
			Name:     name,
			Path:     link.Root,
			Evidence: link.Evidence,
			HasStore: anchor.HasAideStore(link.Root),
		})
	}

	if entries, err := backend.ListSurvey(survey.SearchOptions{Kind: survey.KindSubproject, Limit: 100}); err == nil {
		for _, e := range entries {
			estate.Subprojects = append(estate.Subprojects, SessionEstateNode{
				Name:     e.Name,
				Path:     e.FilePath,
				Evidence: e.Metadata["evidence"],
				HasStore: e.Metadata["has_aide_store"] == "true",
			})
		}
	}

	if len(estate.Parents) > 0 || len(estate.Subprojects) > 0 {
		result.Estate = estate
	}
}

// sessionFetchCodebaseMap loads the module map produced by the survey
// modules analyzer: largest modules first, capped, with a freshness note so
// a stale map says so instead of being silently trusted. Absent entries
// (analyzer never ran) leave the section empty — no nagging.
func sessionFetchCodebaseMap(backend *Backend, result *SessionInitResult) {
	entries, err := backend.ListSurvey(survey.SearchOptions{Analyzer: survey.AnalyzerModules, Limit: 1000})
	if err != nil || len(entries) == 0 {
		return
	}

	sort.Slice(entries, func(i, j int) bool {
		si, _ := strconv.Atoi(entries[i].Metadata["size"])
		sj, _ := strconv.Atoi(entries[j].Metadata["size"])
		if si != sj {
			return si > sj
		}
		return entries[i].Name < entries[j].Name
	})

	for _, e := range entries {
		if len(result.CodebaseMap) >= sessionModuleLimit {
			break
		}
		size, _ := strconv.Atoi(e.Metadata["size"])
		result.CodebaseMap = append(result.CodebaseMap, SessionModule{
			Name: e.Name,
			Size: size,
			Hub:  e.Metadata["hub"],
		})
	}

	if runCommit := survey.RunCommitForEntries(entries); runCommit != "" {
		note := fmt.Sprintf("as of %.8s", runCommit)
		if f, ferr := survey.ComputeFreshness(store.CheckoutRoot(backend.dbPath), runCommit); ferr == nil && f != nil && (f.Behind > 0 || !f.Found) {
			note += fmt.Sprintf(" — %s; run survey_run to refresh", f)
		}
		result.CodebaseMapNote = note
	}
}

// memoryScoringConfig builds a ScoringConfig from defaults and env vars.
func memoryScoringConfig() memory.ScoringConfig {
	cfg := memory.DefaultScoringConfig()
	mc := config.Get().Memory
	cfg.ScoringEnabled = mc.ScoringEnabled
	cfg.DecayEnabled = mc.DecayEnabled
	return cfg
}

// budgetState tracks a shared token budget consumed across the injected
// memory buckets (global first, then project), in score order.
type budgetState struct {
	budget    int  // configured ceiling; <= 0 disables the budget
	remaining int  // tokens left
	anyTaken  bool // whether any memory has been kept yet
}

// take reports whether a memory of the given content fits the remaining
// budget and accounts for it. When the budget is disabled (<= 0) it always
// returns true. The single highest-scored memory across the whole injection
// is always kept even if it alone exceeds the budget — an over-budget top hit
// is still more useful than injecting nothing.
func (b *budgetState) take(content string) bool {
	if b.budget <= 0 {
		return true
	}
	cost := code.EstimateTokensForText(content)
	if cost > b.remaining && b.anyTaken {
		return false
	}
	b.remaining -= cost
	if b.remaining < 0 {
		b.remaining = 0
	}
	b.anyTaken = true
	return true
}

// scoreAndSort scores a slice of memories and returns them sorted by score
// (highest first). When scoring is disabled, memories retain their original
// ULID chronological order. Uses sort.SliceStable so that ULID order is the
// tiebreaker when scores are equal.
func scoreAndSort(mems []*memory.Memory, now time.Time, cfg memory.ScoringConfig) []memory.ScoredMemory {
	scored := make([]memory.ScoredMemory, len(mems))
	for i, m := range mems {
		scored[i] = memory.ScoredMemory{
			Memory: m,
			Score:  memory.ScoreMemory(m, now, cfg),
		}
	}
	if cfg.ScoringEnabled {
		sort.SliceStable(scored, func(i, j int) bool {
			return scored[i].Score > scored[j].Score
		})
	}
	return scored
}

// validateProjectRoot permits injection inside the shared project root or a
// linked worktree registered by that project, including a sibling checkout.
func validateProjectRoot(dbPath string) bool {
	root := store.ProjectRootFromDB(dbPath)
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "warning: cannot validate cwd: %v — skipping memory injection\n", err)
		return false
	}
	if !anchor.Contains(root, cwd) && !checkout.InLinkedWorktree(root, cwd) {
		fmt.Fprintf(os.Stderr, "warning: cwd %q is not inside project root %q — skipping memory injection\n", cwd, root)
		return false
	}
	return true
}

func visitSessionMemories(backend *Backend, category memory.Category, tag string, visit func([]*memory.Memory)) error {
	const pageSize = 128
	opts := memory.SearchOptions{Category: category, Limit: pageSize}
	if tag != "" {
		opts.Tags = []string{tag}
	}
	for {
		page, err := backend.Store().ListMemories(opts)
		if err != nil {
			return err
		}
		if len(page) == 0 {
			return nil
		}
		last := page[len(page)-1].ID
		if last <= opts.AfterID {
			// Older daemons ignore cursors. Keep their first page and stop.
			return nil
		}
		// Defensively filter results from daemons predating scoped list requests.
		filtered := make([]*memory.Memory, 0, len(page))
		for _, m := range page {
			if hasAllTags(m.Tags, opts.Tags) {
				filtered = append(filtered, m)
			}
		}
		visit(filtered)
		if len(page) < pageSize {
			return nil
		}
		opts.AfterID = last
	}
}

// Session IDs and creation times may be imported, so ULID ordering alone
// cannot determine which group was active most recently.
type recentSession struct {
	last    time.Time
	summary *memory.Memory
	others  []*memory.Memory
}
type recentSessionCollector map[string]*recentSession

func (c recentSessionCollector) add(m *memory.Memory) {
	var id string
	for _, tag := range m.Tags {
		if strings.HasPrefix(tag, "session:") {
			id = strings.TrimPrefix(tag, "session:")
			break
		}
	}
	if id == "" {
		return
	}
	g := c[id]
	if g == nil {
		g = &recentSession{}
		c[id] = g
	}
	if m.CreatedAt.After(g.last) {
		g.last = m.CreatedAt
	}
	if memory.HasAnyTag(m.Tags, []string{"partial"}) {
		return
	}
	if memory.HasAnyTag(m.Tags, []string{"session-summary"}) {
		if g.summary == nil || !m.CreatedAt.Before(g.summary.CreatedAt) {
			g.summary = m
			g.others = nil
		}
	} else if g.summary == nil {
		g.others = append(g.others, m)
	}
}

func (c recentSessionCollector) latest(limit int) []*SessionGroup {
	if limit <= 0 {
		return nil
	}
	groups := make([]*SessionGroup, 0, len(c))
	for id, g := range c {
		records := g.others
		if g.summary != nil {
			records = []*memory.Memory{g.summary}
		}
		if len(records) > 0 {
			groups = append(groups, &SessionGroup{SessionID: id, LastAt: g.last.Format(time.RFC3339), Memories: records})
		}
	}
	sort.Slice(groups, func(i, j int) bool {
		a, b := groups[i].SessionID, groups[j].SessionID
		if c[a].last.Equal(c[b].last) {
			return a > b
		}
		return c[a].last.After(c[b].last)
	})
	if len(groups) > limit {
		groups = groups[:limit]
	}
	return groups
}

// All snapshot paths, including narrow prompt refreshes, need the resolved
// budget. A zero value explicitly disables AIDE's cap and must survive JSON.
func sessionInitDefaults(result *SessionInitResult) {
	result.InjectionTokenBudget = config.Get().Context.InjectionTokenBudget
	if result.GlobalMemories == nil {
		result.GlobalMemories = []SessionMemory{}
	}
	if result.ProjectMemories == nil {
		result.ProjectMemories = []SessionMemory{}
	}
	if result.Decisions == nil {
		result.Decisions = []SessionDecision{}
	}
	if result.RecentSessions == nil {
		result.RecentSessions = []*SessionGroup{}
	}
}

func memoryToSession(m *memory.Memory, score float64) SessionMemory {
	tags := m.Tags
	if tags == nil {
		tags = []string{}
	}
	return SessionMemory{
		ID:        m.ID,
		Category:  string(m.Category),
		Content:   m.Content,
		Tags:      tags,
		CreatedAt: m.CreatedAt.Format(time.RFC3339),
		Score:     score,
	}
}
