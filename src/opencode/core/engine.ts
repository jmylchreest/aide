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
 *   userPrompt             chat.message hook                 session.prompt hook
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
  runSessionInit,
  readSessionContext,
  buildWelcomeContext,
  PROJECT_BRIEF_GUIDE,
} from "../../core/session-init.js";
import { syncMcpServers } from "../../core/mcp-sync.js";
import {
  discoverSkills,
  formatSkillsContext,
} from "../../core/skill-matcher.js";
import { enqueueObservation } from "../../lib/background-observability.js";
import { isToolDenied } from "../../core/tool-enforcement.js";
import { checkPersistence, getActiveMode } from "../../core/persistence-logic.js";
import { ContextDelivery, startupSnapshot } from "../../core/context-delivery.js";
import { bytes, contextByteLimit, remainingBytes } from "../../core/context-budget.js";
import { disclosedLookup } from "../../core/disclosure-lookup.js";
import { prepareDependencyAdvisory } from "../../core/dependency-advisory.js";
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
  loomPreviewPrivate,
  loomProvenance,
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
import { isTruthy, reflectEnabled } from "../../lib/hook-utils.js";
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

import { inMemoryClaims, planSkillInjection, type SkillClaim } from "../../core/skill-injection.js";
import { PrefixMonitor, type Delivery, type InjectionChannel } from "../../core/injection.js";
import { reportContextFailure } from "../../core/context-fetch.js";

const SOURCE = "opencode-engine";

interface OpenCodeSessionState {
  prefix?: PrefixMonitor;
  startup?: SessionState;
  memories?: MemoryInjection;
  delivery?: ContextDelivery;
  restorePending?: boolean;
  welcome?: string;
  skillClaim?: SkillClaim;
  swarm?: boolean;
  pruningExplained?: boolean;
  welcomeSources?: MemoryInjection["sources"];
  agent?: string;
  processedPrompts: Set<string>;
  dependencyAdvisories?: Map<string, () => string | undefined>;
}

interface AideState {
  binary: string | null;
  /** Aide store root; tool paths are relative to the host location instead. */
  cwd: string;
  toolCwd: string;
  worktree: string;
  /** Root of the aide plugin package (for finding bundled skills) */
  pluginRoot: string | null;
  /** Skip initializing aide for non-project directories */
  skipInit: boolean;
  attachToProject: boolean;
  memories: MemoryInjection | null;
  sessions: Map<string, OpenCodeSessionState>;
  /** Host-specific operations (logging, session continuation) */
  host: HostPort;
  /** Context pruning tracker for dedup/supersede/purge of tool outputs */
  pruningTrackers: SessionPruningTrackers;
  contextSessions: Set<string>;
}

type Handler<I, O> = (input: I, output: O) => Promise<void>;

export interface EngineOptions {
  cwd: string;
  toolCwd?: string;
  worktree: string;
  host: HostPort;
  pluginRoot?: string;
  skipInit?: boolean;
  attachToProject?: boolean;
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
  /** Commit the context snapshot only after the adapter appends it. */
  userPrompt(sessionId: string, text: string, dedupKey: string, command: boolean, append: (text: string) => void): Promise<void>;
  /** Record the active agent from a trusted host event. */
  sessionAgent(sessionId: string, agent: string): void;
  /** Persistence/autopilot: text to continue with, or null to allow stop. */
  persistenceReason(sessionId: string): string | null;
  /** End of an agent turn: session summary + reflection (fire-and-forget). */
  sessionStopped(sessionId: string): void;
  /** Session torn down: `aide session end` + forget per-session state. */
  sessionEnded(sessionId: string): Promise<void>;
  /** Compaction completed. */
  compacted(sessionId: string): void;
  /** V2 can run a model step from a checkpoint before admitting another prompt. */
  restoreCheckpoint(sessionId: string, messageId: string, append: (text: string) => boolean): void;
  /** Record already-built observe events (e.g. model usage). */
  recordObserve(events: ObserveBatchEvent[]): void;
  toolBefore: Handler<
    { tool: string; sessionID: string; callID: string; agent?: string },
    { args: Record<string, unknown> }
  >;
  toolAfter: Handler<
    { tool: string; sessionID: string; callID: string; turnId?: string; args?: Record<string, unknown> },
    OpenCodeToolResult
  >;
  compaction: Handler<{ sessionID: string }, { context: string[]; prompt?: string }>;
  systemTransform: Handler<{ sessionID?: string; turnId?: string }, { system: string[] }>;
  permission: Handler<
    { sessionID?: string; agent?: string; permission?: string; tool?: unknown },
    { status: "ask" | "deny" | "allow" }
  >;
  shellEnv: Handler<{ sessionID?: string }, { env: Record<string, string | undefined> }>;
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
    binary: null,
    cwd: opts.cwd,
    toolCwd: opts.toolCwd && opts.toolCwd !== "/" ? opts.toolCwd : opts.cwd,
    worktree: opts.worktree,
    pluginRoot: opts.pluginRoot || null,
    skipInit: opts.skipInit ?? false,
    attachToProject: opts.attachToProject ?? false,
    memories: null,
    sessions: new Map(),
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
      if (!sessionId || sessionId === "unknown") return;
      establishContext(state, sessionId, "startup");
      await handleSessionCreated(state, sessionId);
    },
    userPrompt: (sessionId, text, dedupKey, command, append) =>
      handleUserPrompt(state, sessionId, text, dedupKey, command, append),
    sessionAgent: (sessionId, agent) => {
      sessionState(state, sessionId).agent = agent;
    },
    persistenceReason: (sessionId) => persistenceReason(state, sessionId),
    sessionStopped: (sessionId) => handleSessionStopped(state, sessionId),
    sessionEnded: (sessionId) => handleSessionDeleted(state, sessionId),
    compacted: (sessionId) => handleCompacted(state, sessionId),
    restoreCheckpoint: (sessionId, messageId, append) =>
      restoreCheckpoint(state, sessionId, messageId, append),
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

    const instruction = `<aide-instructions>\n${context}\n</aide-instructions>`;
    recordPreparedContext(state, "command", sessionId, [instruction]);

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
      return;
    }

    ensureDirectories(state.cwd);

    // Sync MCP server configs across assistants (FS only, fast).
    // Opt-in via AIDE_MCP_SYNC=1 (defaults to disabled).
    if (isTruthy(process.env.AIDE_MCP_SYNC)) {
      try {
        syncMcpServers("opencode", state.cwd);
      } catch (err) {
        debug(SOURCE, `MCP sync failed (non-fatal): ${err}`);
      }
    } else {
      debug(SOURCE, "MCP sync disabled (set AIDE_MCP_SYNC=1 to enable)");
    }

    state.binary = findAideBinary({
      cwd: state.cwd,
      pluginRoot: state.pluginRoot || undefined,
    });

    // A new location can attach to the same store while another is in a mode.
    if (state.attachToProject && state.binary && getState(state.binary, state.cwd, "mode")) {
      state.memories = readSessionContext(state.binary, state.toolCwd, getProjectName(state.cwd), 2, {
        onFailure: reportContextFailure(state.binary, state.cwd, undefined, "startup"),
      });
      return;
    }

    cleanupStaleStateFiles(state.cwd);

    if (state.binary) {
      state.memories = runSessionInit(
        state.binary,
        state.toolCwd,
        getProjectName(state.cwd),
        2,
        loadConfig(state.cwd),
        state.attachToProject,
      );
    }

  } catch (err) {
    debug(SOURCE, `Initialization failed (best-effort): ${err}`);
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
  const active = state.sessions.get(session);
  if (active) {
    active.delivery = undefined;
    active.restorePending = true;
    active.skillClaim = undefined;
  }
  if (state.binary)
    updateContextWindow(
      state.binary,
      state.cwd,
      { host: "opencode", sessionId: session, actorId: session },
      "compact",
    );
}

function restoreCheckpoint(
  state: AideState,
  sessionId: string,
  messageId: string,
  append: (text: string) => boolean,
): void {
  const session = state.sessions.get(sessionId);
  if (!session?.restorePending || !session.memories || session.processedPrompts.has(messageId)) return;
  // Compaction already refreshed the snapshot. Reuse its budget and record
  // the delivered IDs so the next real prompt only carries changes.
  const limit = contextByteLimit(session.memories.injectionTokenBudget, "opencode", state.cwd);
  const delivery = session.delivery ??= new ContextDelivery();
  const update = delivery.prepare(session.memories, "", limit);
  if (update.text && !append(update.text)) return;
  update.acknowledge();
  session.restorePending = false;
  if (update.text) recordPreparedContext(state, "prompt", sessionId, [update.text], {
    turnId: messageId, reason: "guidance-update", sources: update.sources,
    delivery: { ...update.delivery, outcome: "appended" },
  });
}

function sessionState(state: AideState, sessionId: string): OpenCodeSessionState {
  let session = state.sessions.get(sessionId);
  if (!session) {
    session = { processedPrompts: new Set() };
    state.sessions.set(sessionId, session);
  }
  return session;
}

async function handleSessionCreated(
  state: AideState,
  sessionId: string,
): Promise<void> {
  setSessionContext(sessionId);

  const session = sessionState(state, sessionId);
  if (session.startup) return;
  session.startup = initializeSession(sessionId, state.cwd);

  // Register session as an "agent" in aide state for visibility
  if (state.binary) {
    try {
      setState(state.binary, state.cwd, "status", "running", sessionId);
      setState(state.binary, state.cwd, "type", "opencode-session", sessionId);
      setState(
        state.binary,
        state.cwd,
        "startedAt",
        session.startup.startedAt,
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
    if (state.binary && state.memories.fetchFailure) {
      reportContextFailure(state.binary, state.cwd, sessionId, "startup")(state.memories.fetchFailure);
    }
    session.memories = state.memories;
    const startup = startupSnapshot(state.memories);
    // The first prompt can still make room for rules before the prefix is used.
    const welcome = buildWelcomeContext(session.startup, startup);
    if (bytes(welcome) <= contextByteLimit(startup.injectionTokenBudget, "opencode", state.cwd)) {
      session.welcomeSources = startup.sources;
      session.welcome = welcome;
    }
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
    cwd: state.cwd, session: sessionId, startedAt: state.sessions.get(sessionId)?.startup?.startedAt });
  enqueueObservation({ kind: "command", binary: state.binary, cwd: state.cwd,
    args: ["reflect", "run", `--session=${sessionId}`] });
}

async function handleSessionDeleted(
  state: AideState,
  sessionId: string,
): Promise<void> {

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

  state.sessions.delete(sessionId);
  state.contextSessions.delete(sessionId);
  state.pruningTrackers.complete(sessionId);
}

function preparePromptContext(
  session: OpenCodeSessionState,
  context: MemoryInjection | undefined,
  prompt: string,
  limit: number,
) {
  // A prior system transform or prompt fixes the prefix, even across compaction.
  const first = !session.prefix && !session.processedPrompts.size;
  let room = first ? remainingBytes(limit, session.welcome ?? "") : limit;
  if (!context) return { room };
  const delivery = (session.delivery ??= new ContextDelivery());
  let update = delivery.prepare(context, prompt, room);
  if (room < limit && update.delivery.deferredCount) {
    // Reclaim history only when it displaces rules or their recovery notice.
    const { decisions, overridingDecisions } = context.static;
    const rules = delivery.prepare({
      ...context,
      static: { global: [], project: [], decisions, overridingDecisions },
      personalContext: [],
    }, "", limit);
    if (bytes(rules.text) > room) {
      session.welcomeSources = [];
      session.welcome = context.brief && bytes(PROJECT_BRIEF_GUIDE) <= remainingBytes(limit, rules.text)
        ? PROJECT_BRIEF_GUIDE : undefined;
      room = remainingBytes(limit, session.welcome ?? "");
      update = delivery.prepare(context, prompt, room);
    }
  }
  return { room, update };
}

async function handleUserPrompt(
  state: AideState,
  sessionId: string,
  textContent: string,
  partId: string,
  command: boolean,
  append: (text: string) => void,
): Promise<void> {
  if (!sessionId || sessionId === "unknown") return;
  const session = sessionState(state, sessionId);
  const seen = session.processedPrompts;
  if (seen.has(partId)) return;
  const prompt = textContent;

  // Emit a user-prompt observe event so the convergence detector can find
  // corrective markers near edit sequences. Gated behind AIDE_REFLECT,
  // mirroring src/hooks/skill-injector.ts for cross-harness parity.
  if (!command && prompt && state.binary && reflectEnabled(state.cwd)) {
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

  const additions: {
    reason: string;
    text: string;
    delivery?: Partial<Delivery>;
    sources?: MemoryInjection["sources"];
    attrs?: Record<string, string>;
  }[] = [];
  const context = currentContext(state, session, sessionId, "prompt");
  const limit = contextByteLimit(context?.injectionTokenBudget, "opencode", state.cwd);
  const { room, update } = preparePromptContext(session, context, command ? "" : prompt, limit);
  if (update?.text) additions.push({
    reason: update.isReminder ? "decision-reminder" : "guidance-update",
    text: update.text, sources: update.sources,
    delivery: { ...update.delivery, outcome: "appended" },
  });

  // Missing after hooks, failures and protocol results have no writable text channel.
  for (const claim of session.dependencyAdvisories?.values() ?? []) {
    const text = claim();
    if (text) additions.push({ reason: "dependency-advisory", text });
  }
  session.dependencyAdvisories?.clear();
  const mode = swarmTransition(state, session);
  if (mode) additions.push({ reason: "swarm-transition", text: mode });
  let matchLog: string | undefined;
  if (!command && prompt) {
    const skills = discoverSkills(state.cwd, state.pluginRoot ?? undefined);
    const { matched, delivery, text, reused } = planSkillInjection(
      prompt, skills, "opencode", () => session.skillClaim ??= inMemoryClaims(),
      () => remainingBytes(room, additions.map(item => item.text).join("\n\n")),
    );
    if (text) {
      additions.push({
        delivery, reason: delivery.reason, text, attrs: { suppressed_skill_count: String(reused.length) },
      });
      matchLog = "Matched " + matched.length + " skills: " + matched.map(s => s.name).join(", ");
    }
  }
  if (additions.length) append(additions.map(item => item.text).join("\n\n"));
  update?.acknowledge();
  session.restorePending = false;
  session.memories = context;
  seen.add(partId);
  if (seen.size > 1000) seen.delete(seen.values().next().value!);
  for (const { reason, text, sources, attrs, delivery } of additions) {
    recordPreparedContext(state, "prompt", sessionId, [text], { turnId: partId, reason, sources, attrs, delivery });
  }
  if (matchLog) await state.host.log("info", matchLog);
}

// =============================================================================
// Tool hooks
// =============================================================================

function createToolBeforeHandler(
  state: AideState,
): (
  input: { tool: string; sessionID: string; callID: string; agent?: string },
  output: { args: Record<string, unknown> },
) => Promise<void> {
  return async (input, output) => {
    establishContext(state, input.sessionID, "unknown");
    const tool = normaliseTool(input.tool, output.args, state.toolCwd);
    const agent = input.agent ?? state.sessions.get(input.sessionID)?.agent;
    if (agent && denySwarmTool(state, agent, tool.name)) {
      throw new Error(`Agent "${agent}" is not allowed to use "${tool.name}" in swarm mode.`);
    }

    // Write guard: block Write tool on existing files
    try {
      const guardResult = checkWriteGuard(tool.name, tool.args, state.toolCwd);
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

    const advisory = prepareDependencyAdvisory(input.tool, tool.args, state.toolCwd, input.sessionID, state.binary);
    if (advisory) {
      const session = sessionState(state, input.sessionID);
      // V1 can omit the after hook for failed tools.
      const pending = session.dependencyAdvisories ??= new Map();
      pending.set(input.callID, advisory);
      if (pending.size > 256) pending.delete(pending.keys().next().value!);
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
    turnId?: string;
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
      state.toolCwd,
    );
    const toolArgs = tool.args;
    const failed = Boolean(toolFailureText(undefined, _output));
    const exitCode = tool.name === "Bash" ? _output.metadata?.exit : undefined;
    let retrievalHint: string | undefined;
    // OpenCode's before hook can change arguments, but cannot add model
    // context. Prepare advice here, before recording this read as earlier
    // evidence, and append it with the result after pruning below.
    if (
      typeof _output.output === "string" &&
      !failed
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

    // Failed actions still count as tool observations, but are not evidence of completed work.
    if (!failed && !(typeof exitCode === "number" && exitCode !== 0)) {
      enqueueObservation({ kind: "partial-memory", binary: state.binary, cwd: state.cwd, info: {
        toolName: tool.name,
        sessionId: input.sessionID,
        filePath: tool.filePath,
        command: tool.command,
        description: tool.description,
      } });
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
        exitCode,
        sessionId: input.sessionID,
        host: "opencode",
        invocationId: input.callID,
        turnId: input.turnId,
      });
    } catch (err) {
      debug(SOURCE, `Tool observe recording failed (non-fatal): ${err}`);
    }

    const session = sessionState(state, input.sessionID);
    if (!failed && session.memories?.brief && session.delivery) {
      const lookup = disclosedLookup(input.tool, toolArgs, _output);
      if (lookup) session.delivery.noteLookup(lookup);
    }
    // Existing mutations apply only to the rendered-string contract. Never
    // invent an output property on a protocol result or count that as a change.
    if (failed || typeof _output.output !== "string") return;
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

    const append = (reason: string, text: string) => {
      const addition = "\n\n" + text;
      _output.output += addition;
      recordPreparedContext(state, "tool", input.sessionID, [addition], {
        turnId: input.turnId, reason, attrs: { invocation_id: input.callID },
      });
    };
    const advisory = session.dependencyAdvisories?.get(input.callID)?.();
    if (advisory) append("dependency-advisory", advisory);
    session.dependencyAdvisories?.delete(input.callID);
    const mode = swarmTransition(state, session);
    if (mode) append("swarm-transition", mode);
    if (!session.pruningExplained && state.pruningTrackers.hasPruned(input.sessionID)) {
      session.pruningExplained = true;
      append("pruning", `<aide-context-pruning>
Tool outputs may contain these tags from aide's context optimization:
- [aide:dedup] — This output is identical to a previous call. Refer to the earlier result.
- [aide:supersede] — A prior Read of this file is now stale after a Write/Edit.
- [aide:purge] — Large error output was trimmed; use its retained-original path to recover details.
</aide-context-pruning>`);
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
            append("comment-warning", result.warning);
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
          delivery: { channel: "tool", reason: "retrieval-hint" },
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
    const session = state.sessions.get(input.sessionID);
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
      } catch {
        debug(
          SOURCE,
          "Failed to save pre-compaction summary (non-fatal)",
        );
      }
    }

    if (session) {
      session.memories = currentContext(state, session, input.sessionID, "compaction");
      session.delivery = undefined;
      session.skillClaim = undefined;
      session.swarm = false;
      session.pruningExplained = false;
    }

    if (session?.startup && session.memories) {
      let summary = buildWelcomeContext(session.startup, session.memories);
      const limit = contextByteLimit(session.memories.injectionTokenBudget, "opencode", state.cwd);
      const fallback = bytes(summary) > limit
        ? new ContextDelivery().prepare(session.memories, "", limit) : undefined;
      if (fallback) summary = fallback.text;
      if (!summary) return;
      output.context.push(summary);
      recordPreparedContext(state, "compaction", input.sessionID, [summary], {
        sources: fallback?.sources ?? session.memories.sources,
        delivery: { ...fallback?.delivery, outcome: "appended" },
      });
    }
  };
}

// The Loom hash excludes local decisions and memories. Refresh on submission,
// never on each inference step, and keep the prior snapshot on a failed read.
function currentContext(
  state: AideState, session: OpenCodeSessionState, sessionId: string, channel: InjectionChannel,
): MemoryInjection | undefined {
  if (!state.binary || !session.startup) return session.memories;
  const context = readSessionContext(state.binary, state.toolCwd, getProjectName(state.cwd), 2, {
    onFailure: reportContextFailure(state.binary, state.cwd, sessionId, channel),
  });
  if (!context) return session.memories;
  for (const diagnostic of context.personalContextDiagnostics ?? []) debug(SOURCE, diagnostic);
  return context;
}

// Count the exact strings this adapter adds. These observations can recur on
// each transform; they are neither unique source counts nor provider usage.
function recordPreparedContext(
  state: AideState,
  source: InjectionChannel | "command",
  sessionId: string | undefined,
  contents: string[],
  options: {
    turnId?: string;
    reason?: string;
    delivery?: Partial<Delivery>;
    attrs?: Record<string, string>;
    sources?: MemoryInjection["sources"];
  } = {},
): void {
  if (!state.binary) return;
  const { reason = source, turnId } = options;
  const session = sessionId ? state.sessions.get(sessionId) : undefined;
  const prefix = source === "system" && session
    ? (session.prefix ??= new PrefixMonitor()).observe(contents)
    : undefined;
  if (!contents.length && prefix?.prefix_status !== "changed") return;
  recordObserveEventsBatch(
    state.binary,
    state.cwd,
    (contents.length ? contents : [""]).map((content) => {
      const sources = options.sources ?? (source === "system" ? session?.welcomeSources : undefined) ?? [];
      const provenance = sources.map(loomProvenance).filter((item) => item !== undefined);
      return injectionBatchEvent({
        delivery: { ...options.delivery, channel: source === "command" ? "prompt" : source, reason },
        source: `opencode-${source}`,
        subtype: "context",
        sessionId,
        content,
        contentBoundary: "appended_text",
        redactPreview: reason === "guidance-update" || reason === "decision-reminder" || sources.some(loomPreviewPrivate),
        attrs: {
          host: "opencode",
          ...prefix,
          ...options.attrs,
          ...(turnId ? { turn_id: turnId } : {}),
          ...(provenance.length ? { loom_provenance: JSON.stringify(provenance) } : {}),
        },
      });
    }),
  );
}

function swarmTransition(state: AideState, session: OpenCodeSessionState): string | undefined {
  const active = !!state.binary && getState(state.binary, state.cwd, "mode") === "swarm";
  if (active === !!session.swarm) return;
  session.swarm = active;
  return active ? `<aide-messaging>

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

</aide-messaging>` : "Swarm mode ended. Stop using the swarm messaging protocol.";
}

function createSystemTransformHandler(
  state: AideState,
): (
  input: { sessionID?: string; turnId?: string },
  output: { system: string[] },
) => Promise<void> {
  return async (_input, output) => {
    const previousLength = output.system.length;
    const session = _input.sessionID ? state.sessions.get(_input.sessionID) : undefined;
    if (session?.welcome) output.system.push(session.welcome);

    recordPreparedContext(
      state,
      "system",
      _input.sessionID,
      output.system.slice(previousLength),
      { turnId: _input.turnId },
    );
  };
}

// =============================================================================
// Permission handler (tool access control)
// =============================================================================

function denySwarmTool(state: AideState, agent: string, tool: string): boolean {
  return !!state.binary && isToolDenied(agent, tool) &&
    getState(state.binary, state.cwd, "mode") === "swarm";
}

function createPermissionHandler(state: AideState): AideEngine["permission"] {
  return async (input, output) => {
    const raw = input.permission ?? (typeof input.tool === "string" ? input.tool : undefined);
    const agent = input.agent ?? (input.sessionID ? state.sessions.get(input.sessionID)?.agent : undefined);
    if (raw && agent && denySwarmTool(state, agent, canonicalOpenCodeToolName(raw))) {
      output.status = "deny";
    }
  };
}

// =============================================================================
// Shell environment injection
// =============================================================================

function createShellEnvHandler(state: AideState): AideEngine["shellEnv"] {
  return async ({ sessionID }, { env }) => {
    env.AIDE_PLATFORM = "opencode";
    delete env.AIDE_SESSION_ID;
    delete env.AIDE_AGENT_NAME;
    delete env.AIDE_MODE;
    if (sessionID) env.AIDE_SESSION_ID = sessionID;

    const mode = state.binary ? getState(state.binary, state.cwd, "mode") : null;
    if (mode) env.AIDE_MODE = mode;
    const agent = sessionID ? state.sessions.get(sessionID)?.agent : undefined;
    if (mode === "swarm" && agent) env.AIDE_AGENT_NAME = agent;
  };
}
