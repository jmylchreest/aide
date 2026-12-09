/**
 * aide engine for OpenCode — host-neutral.
 *
 * Every aide behaviour for OpenCode lives here, once, behind AideEngine.
 * Host adapters translate their own shapes onto it:
 *   src/opencode/v1.ts  — V1 plugin hooks + events
 *   src/opencode/v2.ts  — V2 Plugin.define domains
 *
 * Inputs are neutral: session IDs, prompt text, tool calls normalised via
 * ./tools.ts, mutable system/context arrays. Host-specific operations
 * (logging, continuing a session) go through HostPort.
 *
 *   AideEngine method      V1 source                         V2 source
 *   ─────────────────────  ────────────────────────────────  ──────────────────────────────
 *   sessionStarted         event session.created             first session.prompt hook
 *   userPrompt             event message.part.updated        session.prompt hook
 *   persistenceReason      event session.idle                session.experimental.idle hook
 *   sessionStopped         event session.idle                event session.execution.*
 *   sessionEnded           event session.deleted             location shutdown (cleanup)
 *   compacted              event session.compacted           event session.compaction.ended
 *   toolBefore/After       tool.execute.before/after         tool.execute.before/after hooks
 *   compaction             experimental.session.compacting   session.compaction hook
 *   systemTransform        experimental.chat.system.transform session.context hook
 *   permission             permission.ask                    permission.evaluate hook
 *   shellEnv               shell.env                         shell.create.before hook
 *   skillCommands/Paths    config hook                       command.transform / skill.transform
 *   activateSkill          command.execute.before            command execute()
 */

import { execFileSync } from "child_process";
import which from "which";
import { join } from "path";
import { findAideBinary } from "../../core/aide-client.js";
import {
  ensureDirectories,
  getProjectName,
  loadConfig,
  initializeSession,
  cleanupStaleStateFiles,
  resetHudState,
  runSessionInit,
  buildWelcomeContext,
} from "../../core/session-init.js";
import { syncMcpServers } from "../../core/mcp-sync.js";
import {
  discoverSkills,
  matchSkills,
  formatSkillsContext,
} from "../../core/skill-matcher.js";
import { enqueueObservation } from "../../lib/background-observability.js";
import { evaluateToolUse, isToolDenied } from "../../core/tool-enforcement.js";
import { checkPersistence, getActiveMode } from "../../core/persistence-logic.js";
import { dependencyAdvisory } from "../../core/dependency-advisory.js";
import { checkWriteGuard } from "../../core/write-guard.js";
import {
  checkContextGuard,
  checkSmartReadHint,
} from "../../core/context-guard.js";
import {
  contextScope,
  contextWindow,
  updateContextWindow,
} from "../../core/context-window.js";
import { SessionPruningTrackers } from "../../core/context-pruning/sessions.js";
import { recoverablePrune } from "../../core/context-pruning/recovery.js";
import { transformationEvent } from "../../core/context-pruning/observation.js";
import { checkSearchEnrichment } from "../../core/search-enrichment.js";
import { recordToolEvent, toolFailureText } from "../../core/tool-observe.js";
import {
  recordObserveEvent,
  previewContent,
  injectionBatchEvent,
  recordObserveEventsBatch,
} from "../../core/read-tracking.js";
import {
  checkComments,
  getCheckableFilePath,
  getContentToCheck,
} from "../../core/comment-checker.js";
import { getState, setState } from "../../core/aide-client.js";
import {
  resolveAnchorViaBinary,
  setSessionContext,
  writeSessionAnchor,
} from "../../lib/anchor.js";
import { isFalsy, reflectEnabled } from "../../lib/hook-utils.js";
import { saveStateSnapshot } from "../../core/pre-compact-logic.js";
import {
  gatherPartials,
  buildSummaryFromPartials,
} from "../../core/partial-memory.js";
import type { MemoryInjection, SessionState } from "../../core/types.js";
import type { ObserveBatchEvent } from "../../core/read-tracking.js";
import type {
  OpenCodeToolResult,
} from "../types.js";
import type { HostPort } from "./host.js";
import { canonicalOpenCodeToolName, normaliseTool } from "./tools.js";
import { debug } from "../../lib/logger.js";

const SOURCE = "opencode-engine";

/** Per-session metadata for agent-like tracking */
interface SessionInfo {
  sessionId: string;
  createdAt: string;
  /** Agent role/name if assigned (e.g., via swarm orchestration) */
  agentName?: string;
  /** Worktree path if this session is assigned to one */
  worktreePath?: string;
  /** Worktree branch if applicable */
  worktreeBranch?: string;
}

interface AideState {
  dependencyAdvisories: Map<string, string[]>;
  initialized: boolean;
  binary: string | null;
  cwd: string;
  worktree: string;
  /** Root of the aide plugin package (for finding bundled skills) */
  pluginRoot: string | null;
  /** Skip initializing aide for non-project directories */
  skipInit: boolean;
  sessionState: SessionState | null;
  memories: MemoryInjection | null;
  welcomeContext: string | null;
  /** Track which sessions we've initialized, to avoid double-init */
  initializedSessions: Set<string>;
  /** Track seen message parts for dedup in skill matching */
  processedMessageParts: Set<string>;
  /** Matched skills pending injection via system transform */
  pendingSkillsContext: string | null;
  /** Last user prompt text, used for skill matching in system transform */
  lastUserPrompt: string | null;
  /** Per-session metadata for agent-like tracking */
  sessionInfoMap: Map<string, SessionInfo>;
  /** Host-specific operations (logging, session continuation) */
  host: HostPort;
  /** Context pruning tracker for dedup/supersede/purge of tool outputs */
  pruningTrackers: SessionPruningTrackers;
  contextSessions: Set<string>;
}

type Handler<I, O> = (input: I, output: O) => Promise<void>;

export interface EngineOptions {
  cwd: string;
  worktree: string;
  host: HostPort;
  pluginRoot?: string;
  skipInit?: boolean;
}

export interface SkillCommand {
  /** Command name including the `aide:` prefix */
  name: string;
  description: string;
  /** Skill name (without prefix) */
  skill: string;
  /** SKILL.md path and body, for hosts that register skills natively */
  path: string;
  content: string;
}

export interface AideEngine {
  readonly cwd: string;
  readonly binary: string | null;
  readonly host: HostPort;
  /** Session became active (idempotent per session). */
  sessionStarted(sessionId: string): Promise<void>;
  /** User prompt text; dedupKey suppresses re-processing of the same part. */
  userPrompt(sessionId: string, text: string, dedupKey?: string): Promise<void>;
  /** Persistence/autopilot: text to continue with, or null to allow stop. */
  persistenceReason(sessionId: string): string | null;
  /** End of an agent turn: session summary + reflection (fire-and-forget). */
  sessionStopped(sessionId: string): void;
  /** Session torn down: `aide session end` + forget per-session state. */
  sessionEnded(sessionId: string): Promise<void>;
  /** Compaction completed. */
  compacted(sessionId: string): void;
  /** Record already-built observe events (e.g. model usage). */
  recordObserve(events: ObserveBatchEvent[]): void;
  toolBefore: Handler<
    { tool: string; sessionID: string; callID: string },
    { args: Record<string, unknown> }
  >;
  toolAfter: Handler<
    { tool: string; sessionID: string; callID: string; args?: Record<string, unknown> },
    OpenCodeToolResult
  >;
  compaction: Handler<{ sessionID: string }, { context: string[]; prompt?: string }>;
  systemTransform: Handler<{ sessionID?: string }, { system: string[] }>;
  permission: Handler<
    { permission?: string; tool?: unknown; patterns?: string[] },
    { status: "ask" | "deny" | "allow" }
  >;
  shellEnv: Handler<{ cwd?: string }, { env: Record<string, string> }>;
  /** aide skills exposed as `aide:<name>` slash commands on this host. */
  skillCommands(): SkillCommand[];
  /** Directories holding aide skills, for the host's native skill discovery. */
  skillPaths(): string[];
  /** Activate an `aide:<skill>` command; returns instruction text to inject. */
  activateSkill(sessionId: string, skillName: string, args: string): Promise<string | null>;
}

/**
 * Create the aide engine for one OpenCode project directory.
 */
export async function createEngine(opts: EngineOptions): Promise<AideEngine> {
  const state: AideState = {
    dependencyAdvisories: new Map(),
    initialized: false,
    binary: null,
    cwd: opts.cwd,
    worktree: opts.worktree,
    pluginRoot: opts.pluginRoot || null,
    skipInit: opts.skipInit ?? false,
    sessionState: null,
    memories: null,
    welcomeContext: null,
    initializedSessions: new Set(),
    processedMessageParts: new Set(),
    pendingSkillsContext: null,
    lastUserPrompt: null,
    sessionInfoMap: new Map(),
    host: opts.host,
    pruningTrackers: new SessionPruningTrackers(opts.cwd),
    contextSessions: new Set(),
  };

  // Run one-time initialization (directories, binary, config)
  initializeAide(state);

  await state.host.log(
    "info",
    `aide hooks init: cwd=${state.cwd} worktree=${state.worktree} pluginRoot=${state.pluginRoot ?? "unknown"} binary=${state.binary ?? "not-found"} skipInit=${state.skipInit}`,
  );

  return {
    cwd: state.cwd,
    get binary() {
      return state.binary;
    },
    host: state.host,
    sessionStarted: async (sessionId) => {
      establishContext(state, sessionId, "startup");
      await handleSessionCreated(state, sessionId);
    },
    userPrompt: (sessionId, text, dedupKey) =>
      handleUserPrompt(state, sessionId, text, dedupKey),
    persistenceReason: (sessionId) => persistenceReason(state, sessionId),
    sessionStopped: (sessionId) => handleSessionStopped(state, sessionId),
    sessionEnded: (sessionId) => handleSessionDeleted(state, sessionId),
    compacted: (sessionId) => handleCompacted(state, sessionId),
    recordObserve: (events) => {
      if (state.binary && events.length > 0)
        recordObserveEventsBatch(state.binary, state.cwd, events);
    },
    toolBefore: createToolBeforeHandler(state),
    toolAfter: createToolAfterHandler(state),
    compaction: createCompactionHandler(state),
    systemTransform: createSystemTransformHandler(state),
    permission: createPermissionHandler(state),
    shellEnv: createShellEnvHandler(state),
    skillCommands: () => skillCommands(state),
    skillPaths: () => skillPaths(state),
    activateSkill: (sessionId, skillName, args) =>
      activateSkill(state, sessionId, skillName, args),
  };
}

// =============================================================================
// Skill commands (aide:<skill> slash commands + skill directories)
// =============================================================================

function skillPaths(state: AideState): string[] {
  const paths = [join(state.cwd, ".aide", "skills"), join(state.cwd, "skills")];
  if (state.pluginRoot) paths.push(join(state.pluginRoot, "skills"));
  return paths;
}

function skillCommands(state: AideState): SkillCommand[] {
  const out: SkillCommand[] = [];
  try {
    for (const skill of discoverSkills(state.cwd, state.pluginRoot ?? undefined)) {
      // Skip skills restricted to other platforms
      if (
        skill.platforms &&
        skill.platforms.length > 0 &&
        !skill.platforms.includes("opencode")
      ) {
        continue;
      }
      // Skip skills requiring binaries not on PATH
      if (skill.requires_binary && skill.requires_binary.length > 0) {
        const allPresent = skill.requires_binary.every(
          (bin) => which.sync(bin, { nothrow: true }) !== null,
        );
        if (!allPresent) continue;
      }
      out.push({
        name: `aide:${skill.name}`,
        description: skill.description || `aide ${skill.name} skill`,
        skill: skill.name,
        path: skill.path,
        content: skill.content,
      });
    }
  } catch (err) {
    debug(SOURCE, `Skill command discovery failed (non-fatal): ${err}`);
  }
  return out;
}

async function activateSkill(
  state: AideState,
  sessionId: string,
  skillName: string,
  args: string,
): Promise<string | null> {
  try {
    const skills = discoverSkills(state.cwd, state.pluginRoot ?? undefined);
    const skill = skills.find((s) => s.name === skillName);
    if (!skill) {
      debug(SOURCE, `Command handler: unknown skill "${skillName}"`);
      return null;
    }
    // Format the skill content for injection
    const context = formatSkillsContext([skill]);

    // Store for system transform injection (into system prompt)
    state.pendingSkillsContext = context;

    // The caller also injects this into the user message so the model sees
    // the instructions directly, and doesn't call the native "skill" tool.
    const instruction = `<aide-instructions>\n${context}\n</aide-instructions>`;
    recordPreparedContext(state, "command", sessionId, [instruction]);

    // Also store the arguments as the user prompt for the transform
    if (args) {
      state.lastUserPrompt = args;
    }

    debug(SOURCE, `Command handler activated skill: ${skillName}`);
    await state.host.log(
      "info",
      `Activated skill: ${skillName}${args ? ` with args: ${args.slice(0, 50)}` : ""}`,
    );
    return instruction;
  } catch (err) {
    debug(SOURCE, `Command handler failed (non-fatal): ${err}`);
    return null;
  }
}

// =============================================================================
// Initialization
// =============================================================================

function initializeAide(state: AideState): void {
  try {
    if (state.skipInit) {
      debug(
        SOURCE,
        `Initialization skipped (no git root detected): ${state.cwd}`,
      );
      state.initialized = true;
      return;
    }

    ensureDirectories(state.cwd);

    // Sync MCP server configs across assistants (FS only, fast).
    // Opt-out via AIDE_MCP_SYNC=0 (defaults to enabled).
    if (isFalsy(process.env.AIDE_MCP_SYNC)) {
      debug(SOURCE, "MCP sync disabled (AIDE_MCP_SYNC falsy)");
    } else {
      try {
        syncMcpServers("opencode", state.cwd);
      } catch (err) {
        debug(SOURCE, `MCP sync failed (non-fatal): ${err}`);
      }
    }

    const config = loadConfig(state.cwd);
    cleanupStaleStateFiles(state.cwd);
    resetHudState(state.cwd);

    state.binary = findAideBinary({
      cwd: state.cwd,
      pluginRoot: state.pluginRoot || undefined,
    });

    if (state.binary) {
      const projectName = getProjectName(state.cwd);
      state.memories = runSessionInit(
        state.binary,
        state.cwd,
        projectName,
        2,
        config,
      );
    }

    state.initialized = true;
  } catch (err) {
    debug(SOURCE, `Initialization failed (best-effort): ${err}`);
    // Mark initialized to prevent retry loops, but note that state may be partial.
    // Downstream hooks check state.binary/state.memories individually.
    state.initialized = true;
  }
}

// =============================================================================
// Event handler (session lifecycle + message events)
// =============================================================================

function establishContext(
  state: AideState,
  session: string,
  reason: "startup" | "unknown",
): void {
  if (
    !state.binary ||
    !session ||
    session === "unknown" ||
    state.contextSessions.has(session)
  )
    return;
  if (
    updateContextWindow(
      state.binary,
      state.cwd,
      { host: "opencode", sessionId: session, actorId: session },
      reason,
    )
  )
    state.contextSessions.add(session);
}

function handleCompacted(state: AideState, session: string): void {
  establishContext(state, session, "unknown");
  state.pruningTrackers.complete(session);
  if (state.binary)
    updateContextWindow(
      state.binary,
      state.cwd,
      { host: "opencode", sessionId: session, actorId: session },
      "compact",
    );
}

async function handleSessionCreated(
  state: AideState,
  sessionId: string,
): Promise<void> {
  setSessionContext(sessionId);

  if (state.initializedSessions.has(sessionId)) return;
  state.initializedSessions.add(sessionId);

  // Defensive cap: if sessions leak without cleanup, evict oldest entries.
  // Normal operation has only 1-2 concurrent sessions.
  if (state.initializedSessions.size > 100) {
    const entries = Array.from(state.initializedSessions);
    const keepFrom = Math.floor(entries.length / 2);
    state.initializedSessions.clear();
    for (let i = keepFrom; i < entries.length; i++) {
      state.initializedSessions.add(entries[i]);
    }
    debug(SOURCE, `Evicted ${keepFrom} stale entries from initializedSessions`);
  }

  state.sessionState = initializeSession(sessionId, state.cwd);

  // Track this session for per-session context injection
  state.sessionInfoMap.set(sessionId, {
    sessionId,
    createdAt: new Date().toISOString(),
  });

  // Defensive cap for sessionInfoMap (mirrors initializedSessions cap)
  if (state.sessionInfoMap.size > 100) {
    const entries = Array.from(state.sessionInfoMap.keys());
    const keepFrom = Math.floor(entries.length / 2);
    for (let i = 0; i < keepFrom; i++) {
      state.sessionInfoMap.delete(entries[i]);
    }
    debug(SOURCE, `Evicted ${keepFrom} stale entries from sessionInfoMap`);
  }

  // Register session as an "agent" in aide state for visibility
  if (state.binary) {
    try {
      setState(state.binary, state.cwd, "status", "running", sessionId);
      setState(state.binary, state.cwd, "type", "opencode-session", sessionId);
      setState(
        state.binary,
        state.cwd,
        "startedAt",
        new Date().toISOString(),
        sessionId,
      );
    } catch (err) {
      debug(SOURCE, `Failed to register session state (non-fatal): ${err}`);
    }

    // Persist the session anchor for parity with Claude Code's
    // session-start: launchCwd must be state.cwd, the value any future
    // hooks.ts reader would pass.
    try {
      const anchor = resolveAnchorViaBinary(state.binary, state.cwd);
      if (anchor) writeSessionAnchor(sessionId, state.cwd, anchor);
    } catch (err) {
      debug(SOURCE, `anchor persist failed (non-fatal): ${err}`);
    }
  }

  if (state.memories) {
    state.welcomeContext = buildWelcomeContext(
      state.sessionState,
      state.memories,
    );
  }

  // Log startup info
  await state.host.log(
    "info",
    `aide initialized for session ${sessionId.slice(0, 8)}`,
  );
}

function persistenceReason(
  state: AideState,
  sessionId: string,
): string | null {
  if (!state.binary) return null;
  try {
    const persistResult = checkPersistence(
      state.binary,
      state.cwd,
      sessionId,
      sessionId,
    );
    if (!persistResult) return null;
    const activeMode = getActiveMode(state.binary, state.cwd);
    debug(
      SOURCE,
      `Persistence active on idle (${activeMode}), continuing session ${sessionId.slice(0, 8)}`,
    );
    return persistResult.reason;
  } catch (err) {
    debug(SOURCE, `Persistence check failed (non-fatal): ${err}`);
    return null;
  }
}

function handleSessionStopped(state: AideState, sessionId: string): void {
  // Summary and reflection are observational and must not delay the host.
  if (!state.binary) return;
  enqueueObservation({ kind: "session-summary", binary: state.binary,
    cwd: state.cwd, session: sessionId, startedAt: state.sessionState?.startedAt });
  enqueueObservation({ kind: "command", binary: state.binary, cwd: state.cwd,
    args: ["reflect", "run", `--session=${sessionId}`] });
}

async function handleSessionDeleted(
  state: AideState,
  sessionId: string,
): Promise<void> {
  state.dependencyAdvisories.delete(sessionId);

  // Same teardown as the Claude Code SessionEnd hook — one implementation
  // in Go (`aide session end`) instead of a hand-synchronized TS copy.
  if (state.binary) {
    try {
      execFileSync(state.binary, ["session", "end", `--session=${sessionId}`], {
        cwd: state.cwd,
        timeout: 10000,
        stdio: ["pipe", "pipe", "pipe"],
      });
      debug(SOURCE, `session end ${sessionId.slice(0, 8)} ok`);
    } catch (err) {
      // Surface through OpenCode's log, not just debug: a stale binary
      // without the subcommand fails on every session end, and this
      // failure class was invisible for months as debug-only.
      debug(SOURCE, `session end failed (non-fatal): ${err}`);
      await state.host.log(
        "warn",
        `session teardown failed (stale aide binary without 'session end'?): ${err}`,
      );
    }
  }

  state.initializedSessions.delete(sessionId);
  state.contextSessions.delete(sessionId);
  state.pruningTrackers.complete(sessionId);
  state.sessionInfoMap.delete(sessionId);
  state.processedMessageParts.clear();
}

async function handleUserPrompt(
  state: AideState,
  sessionId: string,
  textContent: string,
  partId?: string,
): Promise<void> {
  if (!textContent) return;

  // Dedup: don't re-process the same part
  if (partId && state.processedMessageParts.has(partId)) return;
  if (partId) state.processedMessageParts.add(partId);

  // Cap dedup set size — evict oldest half to avoid cliff-edge re-processing
  if (state.processedMessageParts.size > 1000) {
    const entries = Array.from(state.processedMessageParts);
    const keepFrom = Math.floor(entries.length / 2);
    state.processedMessageParts.clear();
    for (let i = keepFrom; i < entries.length; i++) {
      state.processedMessageParts.add(entries[i]);
    }
    debug(
      SOURCE,
      `Evicted ${keepFrom} entries from processedMessageParts dedup set`,
    );
  }

  const prompt = textContent;

  // Store latest user prompt so system transform can match skills even if
  // this event fires after the transform (defensive against ordering).
  state.lastUserPrompt = prompt;

  // Emit a user-prompt observe event so the convergence detector can find
  // corrective markers near edit sequences. Gated behind AIDE_REFLECT,
  // mirroring src/hooks/skill-injector.ts for cross-harness parity.
  if (state.binary && reflectEnabled(state.cwd)) {
    try {
      recordObserveEvent(state.binary, state.cwd, {
        kind: "hook",
        name: "user_prompt",
        category: "input",
        tokens: Math.round(prompt.length / 3.0),
        session: sessionId,
        attrs: { text: previewContent(prompt, 2000) },
      });
    } catch {
      // Non-fatal
    }
  }

  const skills = discoverSkills(state.cwd, state.pluginRoot ?? undefined);
  const matched = matchSkills(prompt, skills, 3, "opencode");

  if (matched.length > 0) {
    try {
      const context = formatSkillsContext(matched);
      await state.host.log(
        "info",
        `Matched ${matched.length} skills: ${matched.map((s) => s.name).join(", ")}`,
      );
      // Store matched skills for injection in system transform
      state.pendingSkillsContext = context;
    } catch (err) {
      debug(
        SOURCE,
        `Failed to log/inject matched skills (non-critical): ${err}`,
      );
    }
  }
}

// =============================================================================
// Tool hooks
// =============================================================================

function createToolBeforeHandler(
  state: AideState,
): (
  input: { tool: string; sessionID: string; callID: string },
  output: { args: Record<string, unknown> },
) => Promise<void> {
  return async (input, _output) => {
    establishContext(state, input.sessionID, "unknown");
    // Read-only view in aide's tool vocabulary; never mutate _output.args.
    const tool = normaliseTool(input.tool, _output.args);
    // Write guard: block Write tool on existing files
    try {
      const guardResult = checkWriteGuard(tool.name, tool.args, state.cwd);
      if (!guardResult.allowed) {
        debug(SOURCE, `Write guard blocked: ${guardResult.message}`);
        throw new Error(guardResult.message);
      }
    } catch (err) {
      // Re-throw write guard errors (they're intentional blocks)
      if (
        err instanceof Error &&
        err.message?.includes("already exists. Use the Edit tool")
      ) {
        throw err;
      }
      debug(SOURCE, `Write guard check failed (non-fatal): ${err}`);
    }

    // Tool enforcement: check agent restrictions
    // OpenCode doesn't have named agent types like Claude Code, but
    // we still evaluate in case agent_name is passed via tool args or state
    try {
      const agentName = _output.args?.agent_name as string | undefined;
      if (agentName) {
        const toolMode = state.binary
          ? getState(state.binary, state.cwd, "mode")
          : null;
        const enforcement = evaluateToolUse(tool.name, agentName, toolMode);
        if (!enforcement.allowed) {
          debug(
            SOURCE,
            `Tool ${tool.name} denied for agent ${agentName}: ${enforcement.denyMessage}`,
          );
        }
      }
    } catch (err) {
      debug(SOURCE, `Tool enforcement check failed (non-fatal): ${err}`);
    }

    const advisory = dependencyAdvisory(input.tool, _output.args, state.cwd, input.sessionID, state.binary);
    if (advisory) {
      const pending = state.dependencyAdvisories.get(input.sessionID) ?? [];
      pending.push(advisory);
      state.dependencyAdvisories.set(input.sessionID, pending);
    }

    // Track tool use
    if (!state.binary) return;

    enqueueObservation({ kind: "tool-start", binary: state.binary, cwd: state.cwd, info: {
      toolName: tool.name,
      agentId: input.sessionID,
      toolInput: {
        command: tool.command,
        file_path: tool.filePath,
        description: tool.description,
      },
    } });
  };
}

function createToolAfterHandler(state: AideState): (
  input: {
    tool: string;
    sessionID: string;
    callID: string;
    args?: Record<string, unknown>;
  },
  output: OpenCodeToolResult,
) => Promise<void> {
  return async (input, _output) => {
    if (!state.binary) return;
    establishContext(state, input.sessionID, "unknown");
    const identity = {
      host: "opencode",
      sessionId: input.sessionID,
      actorId: input.sessionID,
    };
    const window = contextWindow(state.binary, state.cwd, identity);
    let recoveryPath: string | undefined;
    const tool = normaliseTool(
      input.tool,
      (input.args || _output.metadata?.args) as
        | Record<string, unknown>
        | undefined,
    );
    const toolArgs = tool.args;
    let retrievalHint: string | undefined;
    // OpenCode's before hook can change arguments, but cannot add model
    // context. Prepare advice here, before recording this read as earlier
    // evidence, and append it with the result after pruning below.
    if (
      typeof _output.output === "string" &&
      !toolFailureText(undefined, _output)
    ) {
      try {
        const smartRead = checkSmartReadHint(
          tool.name,
          toolArgs,
          state.cwd,
          state.binary,
          identity,
        );
        if (smartRead.shouldHint && smartRead.hint) {
          retrievalHint = smartRead.hint;
        } else {
          const guard = checkContextGuard(
            tool.name,
            toolArgs,
            state.cwd,
            input.sessionID,
          );
          if (guard.shouldAdvise) retrievalHint = guard.advisory;
        }
        const search = checkSearchEnrichment(
          tool.name,
          toolArgs,
          state.cwd,
          state.binary,
        );
        if (search.shouldEnrich && search.enrichment) {
          retrievalHint = search.enrichment;
        }
      } catch (err) {
        debug(SOURCE, `Retrieval hint check failed (non-fatal): ${err}`);
      }
    }

    // sessionID doubles as the agentId here: tool.execute.before registers
    // currentTool under agentId=input.sessionID, so the same scope must be
    // passed for the clear or the tool shows as forever-running.
    enqueueObservation({
      kind: "tool-stats", binary: state.binary, cwd: state.cwd,
      tool: tool.name, session: input.sessionID, agent: input.sessionID,
    });

    // Write a partial memory for significant tool uses
    try {
      enqueueObservation({ kind: "partial-memory", binary: state.binary, cwd: state.cwd, info: {
        toolName: tool.name,
        sessionId: input.sessionID,
        success: !toolFailureText(undefined, _output),
        filePath: tool.filePath,
        command: tool.command,
        description: tool.description,
      } });
    } catch (err) {
      debug(SOURCE, `Partial memory write failed (non-fatal): ${err}`);
    }

    // Record supported calls at the host hook boundary, separately from the
    // MCP middleware's server observations. Also handles
    // smart-read-hint state via recordFileRead inside the core module.
    try {
      recordToolEvent(state.binary, state.cwd, {
        toolName: tool.name,
        rawToolName: tool.raw,
        toolInput: toolArgs as {
          file_path?: string;
          offset?: number;
          limit?: number;
          command?: string;
          pattern?: string;
        },
        // Preserve MCP content and receipt metadata when present. The host
        // can still format/truncate these after this hook returns.
        toolResponse: _output,
        // The existing OpenCode bash hook puts status in metadata.exit. Keep
        // raw values for validation; never read a same-named MCP metadata key.
        exitCode: tool.name === "Bash" ? _output.metadata?.exit : undefined,
        sessionId: input.sessionID,
        host: "opencode",
        invocationId: input.callID,
      });
    } catch (err) {
      debug(SOURCE, `Tool observe recording failed (non-fatal): ${err}`);
    }

    // Existing mutations apply only to the rendered-string contract. Never
    // invent an output property on a protocol result or count that as a change.
    if (typeof _output.output !== "string") return;
    const originalOutput = _output.output;

    // Context pruning: dedup/supersede/purge tool outputs
    try {
      const pruneResult = state.pruningTrackers.process(
        input.sessionID,
        input.callID,
        tool.name,
        toolArgs,
        _output.output,
        (candidate) =>
          window?.status === "active"
            ? recoverablePrune(
                state.cwd,
                `${contextScope(identity)}:${window.id}`,
                input.callID,
                originalOutput,
              )(candidate)
            : { output: originalOutput, modified: false, bytesSaved: 0 },
      );
      if (pruneResult.modified) {
        _output.output = pruneResult.output;
        recoveryPath = pruneResult.recoveryPath;
        debug(
          SOURCE,
          `Context pruning [${pruneResult.strategy}]: adapter text delta ${pruneResult.bytesSaved} bytes for ${tool.name}`,
        );
      }
    } catch (err) {
      debug(SOURCE, `Context pruning failed (non-fatal): ${err}`);
    }

    // Comment checker: detect excessive comments in Write/Edit output
    try {
      const filePath = getCheckableFilePath(tool.name, toolArgs);
      if (filePath) {
        const contentResult = getContentToCheck(tool.name, toolArgs);
        if (contentResult) {
          const [content, isNewContent] = contentResult;
          const result = checkComments(filePath, content, isNewContent);
          if (result.hasExcessiveComments) {
            debug(
              SOURCE,
              `Comment checker: ${result.suspiciousCount} suspicious comments in ${filePath}`,
            );
            _output.output += "\n\n" + result.warning;
          }
        }
      }
    } catch (err) {
      debug(SOURCE, `Comment checker failed (non-fatal): ${err}`);
    }
    if (retrievalHint) {
      const appended = "\n\n" + retrievalHint;
      _output.output += appended;
      recordObserveEventsBatch(state.binary, state.cwd, [
        injectionBatchEvent({
          source: "opencode-retrieval-hint",
          subtype: "context",
          sessionId: input.sessionID,
          content: appended,
          contentBoundary: "appended_text",
          attrs: {
            host: "opencode",
            actor_id: input.sessionID,
            invocation_id: input.callID,
            raw_tool: input.tool,
          },
        }),
      ]);
    }
    // Include all changes made by this adapter, including annotations. Later
    // plugins and provider rendering remain outside this measured boundary.
    const event = transformationEvent(
      identity,
      window,
      input.callID,
      tool.name,
      originalOutput,
      _output.output,
      "adapter_change",
      recoveryPath,
    );
    if (event) recordObserveEvent(state.binary, state.cwd, event);
  };
}

// =============================================================================
// Compaction hook
// =============================================================================

function createCompactionHandler(
  state: AideState,
): (
  input: { sessionID: string },
  output: { context: string[]; prompt?: string },
) => Promise<void> {
  return async (input, output) => {
    // A request is not confirmation that compaction succeeded. Suspend reuse
    // until session.compacted; absent that event, keep continuity unknown.
    establishContext(state, input.sessionID, "unknown");
    state.pruningTrackers.pending(input.sessionID);
    if (state.binary)
      updateContextWindow(
        state.binary,
        state.cwd,
        {
          host: "opencode",
          sessionId: input.sessionID,
          actorId: input.sessionID,
        },
        "compact_pending",
      );

    // Save state snapshot before compaction
    if (state.binary) {
      saveStateSnapshot(state.binary, state.cwd, input.sessionID);

      // Persist a session summary as a memory before context is compacted.
      // This ensures the work-so-far is recoverable after compaction.
      // Use only the evidence captured for this session.
      try {
        const partials = gatherPartials(
          state.binary,
          state.cwd,
          input.sessionID,
        );
        const summary = buildSummaryFromPartials(partials);

        if (summary) {
          // Tag as partial so the session-end summary supersedes it
          const tags = `partial,session-summary,session:${input.sessionID}`;
          execFileSync(
            state.binary,
            ["memory", "add", "--category=session", `--tags=${tags}`, summary],
            { cwd: state.cwd, stdio: "pipe", timeout: 5000 },
          );
          debug(
            SOURCE,
            `Saved pre-compaction partial session summary for ${input.sessionID.slice(0, 8)}`,
          );
        }
      } catch (err) {
        debug(
          SOURCE,
          `Failed to save pre-compaction summary (non-fatal): ${err}`,
        );
      }
    }

    // Refresh welcomeContext so the just-saved session summary is included.
    // Without this, post-compaction context would use the stale welcome built
    // at session start — missing the current session's work-so-far summary.
    if (state.binary && state.sessionState) {
      try {
        const projectName = getProjectName(state.cwd);
        const freshMemories = runSessionInit(
          state.binary,
          state.cwd,
          projectName,
          2,
        );
        state.memories = freshMemories;
        state.welcomeContext = buildWelcomeContext(
          state.sessionState,
          freshMemories,
        );
        debug(
          SOURCE,
          "Refreshed welcomeContext after pre-compaction summary save",
        );
      } catch (err) {
        debug(
          SOURCE,
          `Failed to refresh welcomeContext (non-fatal, using stale): ${err}`,
        );
      }
    }

    // Inject preserved context into compaction
    if (state.welcomeContext) {
      output.context.push(state.welcomeContext);
      recordPreparedContext(state, "compaction", input.sessionID, [
        state.welcomeContext,
      ]);
    }
  };
}

// =============================================================================
// System prompt transform (memory + skill injection)
// =============================================================================

// Count the exact strings this adapter adds. These observations can recur on
// each transform; they are neither unique source counts nor provider usage.
function recordPreparedContext(
  state: AideState,
  source: string,
  sessionId: string | undefined,
  contents: string[],
): void {
  if (!state.binary || contents.length === 0) return;
  recordObserveEventsBatch(
    state.binary,
    state.cwd,
    contents.map((content) => injectionBatchEvent({
      source: `opencode-${source}`,
      subtype: "context",
      sessionId,
      content,
      contentBoundary: "appended_text",
      attrs: { host: "opencode" },
    })),
  );
}

function createSystemTransformHandler(
  state: AideState,
): (
  input: { sessionID?: string },
  output: { system: string[] },
) => Promise<void> {
  return async (_input, output) => {
    if (_input.sessionID) {
      output.system.push(...(state.dependencyAdvisories.get(_input.sessionID) ?? []));
      state.dependencyAdvisories.delete(_input.sessionID);
    }
    const previousLength = output.system.length;
    // Inject welcome context (memories, decisions, etc.) into system prompt
    if (state.welcomeContext) {
      output.system.push(state.welcomeContext);
    }

    // Inject context pruning notes only after the first prune fires.
    // Avoids adding ~280 bytes to every session that never triggers pruning.
    if (state.pruningTrackers.hasPruned(_input.sessionID)) {
      output.system.push(`<aide-context-pruning>
Tool outputs may contain these tags from aide's context optimization:
- [aide:dedup] — This output is identical to a previous call. Refer to the earlier result.
- [aide:supersede] — A prior Read of this file is now stale after a Write/Edit.
- [aide:purge] — Large error output was trimmed; use its retained-original path to recover details.
</aide-context-pruning>`);
    }

    // Inject per-session context only when swarm mode is active and session
    // has been assigned a worktree/role (e.g., by swarm orchestration).
    // Without this guard, every normal session would incorrectly be told
    // it's in a worktree.
    // Use raw mode (not getActiveMode which filters to persistence modes only)
    const rawMode = state.binary
      ? getState(state.binary, state.cwd, "mode")
      : null;
    if (rawMode === "swarm") {
      const sessionId = _input.sessionID;
      if (sessionId) {
        const sessionInfo = state.sessionInfoMap.get(sessionId);
        if (
          sessionInfo &&
          (sessionInfo.worktreePath || sessionInfo.agentName)
        ) {
          const lines: string[] = ["<aide-session-context>"];
          lines.push("");
          lines.push("## Swarm Session Context");
          lines.push("");
          lines.push(`- **Session ID**: ${sessionId.slice(0, 8)}`);
          if (sessionInfo.agentName) {
            lines.push(`- **Role**: ${sessionInfo.agentName}`);
          }
          if (sessionInfo.worktreePath) {
            lines.push(`- **Worktree**: ${sessionInfo.worktreePath}`);
            lines.push(
              `- **Branch**: ${sessionInfo.worktreeBranch || "unknown"}`,
            );
            lines.push("");
            lines.push(
              `**IMPORTANT**: All file operations should be in: ${sessionInfo.worktreePath}`,
            );
          }
          lines.push("");
          lines.push("</aide-session-context>");
          output.system.push(lines.join("\n"));
        }
      }
    }

    // Inject matched skills. If message.part.updated already matched skills,
    // use the pre-computed context. Otherwise, match inline from the last user
    // prompt as a fallback (guards against event ordering issues).
    if (state.pendingSkillsContext) {
      output.system.push(state.pendingSkillsContext);
      state.pendingSkillsContext = null;
    } else if (state.lastUserPrompt) {
      try {
        const skills = discoverSkills(state.cwd, state.pluginRoot ?? undefined);
        const matched = matchSkills(
          state.lastUserPrompt,
          skills,
          3,
          "opencode",
        );
        if (matched.length > 0) {
          output.system.push(formatSkillsContext(matched));
          debug(
            SOURCE,
            `System transform fallback matched ${matched.length} skills`,
          );
        }
      } catch (err) {
        debug(SOURCE, `Fallback skill matching failed (non-critical): ${err}`);
      }
    }

    // Inject messaging protocol only in swarm mode (saves ~450 bytes per turn otherwise)
    if (rawMode === "swarm") {
      output.system.push(`<aide-messaging>

## Agent Messaging

Use aide MCP tools to coordinate with other agents or sessions:

**Send:** \`message_send\` — from (your ID), to (recipient or omit for broadcast), content, type
**Check:** \`message_list\` — agent_id (your ID)
**Ack:** \`message_ack\` — message_id, agent_id

**Message types:** status, request, response, blocker, completion, handoff

**Protocol:**
- Send \`status\` at each stage transition
- Send \`blocker\` when stuck
- Send \`completion\` when done
- Check messages periodically for requests from other agents

</aide-messaging>`);
    }
    recordPreparedContext(
      state,
      "system",
      _input.sessionID,
      output.system.slice(previousLength),
    );
  };
}

// =============================================================================
// Permission handler (tool access control)
// =============================================================================

function createPermissionHandler(
  state: AideState,
): (
  // V1 1.18.x sends the tool category in `permission` ("bash", "edit", ...)
  // and `tool` as {messageID, callID}. Note: on 1.18.35 this hook was not
  // observed to fire at all (only the permission.asked event does); kept for
  // hosts that still call it, and as the logic V2's permission.evaluate reuses.
  input: { permission?: string; tool?: unknown; patterns?: string[] },
  output: { status: "ask" | "deny" | "allow" },
) => Promise<void> {
  return async (input, output) => {
    try {
      const raw =
        input.permission ??
        (typeof input.tool === "string" ? input.tool : undefined);
      if (!raw) return;
      const toolName = canonicalOpenCodeToolName(raw);
      const activeMode = state.binary
        ? getState(state.binary, state.cwd, "mode")
        : null;

      // Enforce agent role restrictions in swarm mode where sessions
      // are assigned specific roles (architect, reviewer, etc.)
      if (activeMode === "swarm") {
        for (const [_sessionId, info] of state.sessionInfoMap) {
          if (info.agentName && isToolDenied(info.agentName, toolName)) {
            debug(
              SOURCE,
              `permission.ask: denying ${toolName} for agent role ${info.agentName}`,
            );
            output.status = "deny";
            return;
          }
        }
      }

      // For write tools in eco mode, add advisory logging
      if (
        activeMode === "eco" &&
        ["Edit", "Write", "Bash"].includes(toolName)
      ) {
        debug(
          SOURCE,
          `permission.ask: eco mode active, allowing ${toolName} (advisory only)`,
        );
      }
    } catch (err) {
      debug(SOURCE, `permission.ask handler failed (non-fatal): ${err}`);
    }
    // Default: don't change output.status (let OpenCode handle normally)
  };
}

// =============================================================================
// Shell environment injection
// =============================================================================

function createShellEnvHandler(
  state: AideState,
): (
  input: { cwd?: string },
  output: { env: Record<string, string> },
) => Promise<void> {
  return async (_input, output) => {
    try {
      // Inject aide-specific environment variables into shell commands
      // This allows scripts and tools to detect the aide environment

      // Session ID (most recent)
      if (state.sessionState?.sessionId) {
        output.env.AIDE_SESSION_ID = state.sessionState.sessionId;
      }

      // Active mode
      const activeMode = state.binary
        ? getState(state.binary, state.cwd, "mode")
        : null;
      if (activeMode) {
        output.env.AIDE_MODE = activeMode;
      }

      // Per-session worktree and agent info (only in swarm mode)
      if (activeMode === "swarm") {
        for (const [_sessionId, info] of state.sessionInfoMap) {
          if (info.worktreePath) {
            output.env.AIDE_WORKTREE = info.worktreePath;
            if (info.worktreeBranch) {
              output.env.AIDE_WORKTREE_BRANCH = info.worktreeBranch;
            }
            break; // Use the first session with a worktree
          }
          if (info.agentName) {
            output.env.AIDE_AGENT_NAME = info.agentName;
          }
        }
      }

      // Always set platform identifier
      output.env.AIDE_PLATFORM = "opencode";
    } catch (err) {
      debug(SOURCE, `shell.env handler failed (non-fatal): ${err}`);
    }
  };
}
