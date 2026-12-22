/**
 * Google Antigravity hook adapter and batched in-process lifecycle dispatcher.
 *
 * Antigravity executes hooks synchronously over JSON stdin/stdout and parses
 * stdout strictly with protojson per event type:
 *   - SessionStart / PreInvocation / PostInvocation:
 *       {} | { injectSteps: [{ systemMessage: { systemMessage: "..." } }] }
 *   - PreToolUse:
 *       {} | { decision: "allow" | "deny" | "ask" | "force_ask", reason?: string, overwrite?: Record<string, unknown> }
 *   - PostToolUse:
 *       {} | { overwriteResult: string }
 *   - Stop:
 *       {} | { decision: "continue", reason?: string }
 *
 * Unlike Claude Code, unknown top-level keys (such as `continue` or
 * `hookSpecificOutput`) fail protojson deserialization and drop the output.
 * Because PreToolUse and PostToolUse cannot return `injectSteps`, soft tool
 * advisories (write-guard, context-guard, search-enrichment, comment-checker,
 * mode reminders) are queued per conversation and flushed via `injectSteps`
 * on the immediately following PostInvocation (with PreInvocation as fallback).
 */

import { execFileSync } from "node:child_process";
import { createHash, randomUUID } from "node:crypto";
import {
  existsSync,
  mkdirSync,
  readFileSync,
  renameSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { dirname, isAbsolute, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

import { getState } from "../core/aide-client.js";
import { cleanupAgent } from "../core/cleanup.js";
import {
  checkComments,
  getCheckableFilePath,
  getContentToCheck,
} from "../core/comment-checker.js";
import {
  checkContextGuard,
  checkSmartReadHint,
} from "../core/context-guard.js";
import {
  DECISION_APPLICABILITY_GUIDANCE,
  renderContextualDecision,
  type ContextualDecision,
} from "../core/decision-context.js";
import { dependencyAdvisory } from "../core/dependency-advisory.js";
import { HarnessInstructions } from "../core/harness-instructions.js";
import { updateHookContextWindow } from "../core/hook-context.js";
import { hookSkillClaims } from "../core/hook-skill-claims.js";
import {
  collectTranscriptUsage,
  recordModelUsage,
} from "../core/model-usage.js";
import {
  buildSummaryFromPartials,
  cleanupPartials,
  gatherPartials,
  storePartialMemory,
} from "../core/partial-memory.js";
import { checkPersistence } from "../core/persistence-logic.js";
import {
  emitInjectionEvent,
  injectionBatchEvent,
  loomPreviewPrivate,
  loomProvenance,
  previewContent,
  recordObserveEvent,
  recordObserveEventsBatch,
} from "../core/read-tracking.js";
import { checkSearchEnrichment } from "../core/search-enrichment.js";
import {
  formatLoomGuidance,
  getProjectName,
  loadGlobalConfig,
  readSessionContext,
} from "../core/session-init.js";
import { buildResumeContext } from "../core/session-resume-logic.js";
import {
  buildSessionSummary,
  storeSessionSummary,
} from "../core/session-summary-logic.js";
import { planSkillInjection } from "../core/skill-injection.js";
import { discoverSkills } from "../core/skill-matcher.js";
import { evaluateToolUse } from "../core/tool-enforcement.js";
import { recordToolEvent } from "../core/tool-observe.js";
import { trackToolUse, updateToolStats } from "../core/tool-tracking.js";
import { catchUpTranscriptUsage } from "../core/transcript-usage.js";
import {
  DECISION_PRECEDENCE_OVERRIDE,
  type MemoryInjection,
  type ToolUseInfo,
} from "../core/types.js";
import { checkWriteGuard } from "../core/write-guard.js";
import { getAnchoredRoot, setSessionContext } from "../lib/anchor.js";
import { hookCommandTimeout, startHookBudget } from "../lib/hook-budget.js";
import {
  emitHookResult,
  findAideBinary,
  installHookSafetyNet,
  isFalsy,
  readStdin,
  reflectEnabled,
} from "../lib/hook-utils.js";
import {
  formatHud,
  getAgentStates,
  getSessionState,
  loadHudConfig,
  writeHudOutput,
} from "../lib/hud.js";
import { debug, setDebugCwd } from "../lib/logger.js";
import { findProjectRoot } from "../lib/project-root.js";

const SOURCE = "antigravity-hook";

export interface AntigravityToolCall {
  id?: string;
  name?: string;
  args?: Record<string, unknown>;
}

export interface AntigravityHookStdin {
  conversationId?: string;
  workspacePaths?: string[];
  transcriptPath?: string;
  artifactDirectoryPath?: string;
  modelName?: string;
  lastUserInput?: string;
  hookEventName?: string;
  cwd?: string;
  // PreInvocation / PostInvocation
  invocationNum?: number;
  initialNumSteps?: number;
  // PreToolUse / PostToolUse
  toolCall?: AntigravityToolCall;
  stepIdx?: number;
  error?: string;
  // Stop
  executionNum?: number;
  terminationReason?: string;
  fullyIdle?: boolean;
  continuationActive?: boolean;
  // Legacy / fallback snake_case fields
  session_id?: string;
  transcript_path?: string;
  prompt?: string;
  tool_name?: string;
  tool_input?: Record<string, unknown>;
  tool_use_id?: string;
  stop_hook_active?: boolean;
}

export interface NormalizedAntigravityInput {
  hook_event_name: string;
  raw_event_name: string;
  session_id: string;
  cwd: string;
  transcript_path?: string;
  artifact_directory_path?: string;
  prompt?: string;
  invocation_num: number;
  initial_num_steps?: number;
  tool_name?: string;
  raw_tool_name?: string;
  tool_use_id?: string;
  tool_input?: Record<string, unknown>;
  raw_tool_args?: Record<string, unknown>;
  error?: string;
  is_error?: boolean;
  tool_result?: { success: boolean };
  stop_hook_active?: boolean;
  termination_reason?: string;
  fully_idle?: boolean;
}

export interface AntigravityHookState {
  version: 1;
  advisories: string[];
  lastInitialNumSteps?: number;
}

/**
 * Map Antigravity native tool names and PascalCase args to AIDE's canonical
 * tool names and snake_case tool_input fields, preserving original keys.
 */
export function normalizeAntigravityToolCall(toolCall?: AntigravityToolCall): {
  toolName?: string;
  rawToolName?: string;
  toolUseId?: string;
  toolInput?: Record<string, unknown>;
  rawArgs?: Record<string, unknown>;
} {
  if (!toolCall || typeof toolCall !== "object") return {};
  const rawName =
    typeof toolCall.name === "string" && toolCall.name
      ? toolCall.name
      : undefined;
  if (!rawName) return {};
  const args =
    toolCall.args &&
    typeof toolCall.args === "object" &&
    !Array.isArray(toolCall.args)
      ? toolCall.args
      : {};
  const normalized: Record<string, unknown> = { ...args };
  const lower = rawName.toLowerCase();
  let canonical = rawName;

  if (
    lower === "read_file" ||
    lower === "view_file" ||
    lower === "view_file_outline" ||
    lower === "view_code_item"
  ) {
    canonical = "Read";
    const filePath = args.Path ?? args.AbsolutePath ?? args.File ?? args.file_path;
    if (typeof filePath === "string") normalized.file_path = filePath;
    if (typeof args.StartLine === "number" && args.StartLine > 0) {
      normalized.offset = args.StartLine;
      if (typeof args.EndLine === "number" && args.EndLine >= args.StartLine) {
        normalized.limit = args.EndLine - args.StartLine + 1;
      }
    } else if (typeof args.EndLine === "number" && args.EndLine > 0) {
      normalized.limit = args.EndLine;
    }
  } else if (lower === "write_file" || lower === "write_to_file") {
    canonical = "Write";
    const filePath = args.Path ?? args.TargetFile ?? args.file_path;
    if (typeof filePath === "string") normalized.file_path = filePath;
    const content = args.Content ?? args.CodeContent ?? args.content;
    if (typeof content === "string") normalized.content = content;
  } else if (
    lower === "edit_file" ||
    lower === "replace_file_content" ||
    lower === "multi_replace_file_content"
  ) {
    canonical = "Edit";
    const filePath = args.Path ?? args.TargetFile ?? args.file_path;
    if (typeof filePath === "string") normalized.file_path = filePath;
    if (typeof args.Replacement === "string") {
      normalized.new_string = args.Replacement;
    } else if (Array.isArray(args.Edits)) {
      const joined = args.Edits.map((e) =>
        e && typeof e === "object" && typeof (e as Record<string, unknown>).Replacement === "string"
          ? ((e as Record<string, unknown>).Replacement as string)
          : "",
      )
        .filter(Boolean)
        .join("\n");
      if (joined) normalized.new_string = joined;
    } else if (Array.isArray(args.ReplacementChunks)) {
      const joined = args.ReplacementChunks.map((c) =>
        c &&
        typeof c === "object" &&
        typeof (c as Record<string, unknown>).ReplacementContent === "string"
          ? ((c as Record<string, unknown>).ReplacementContent as string)
          : "",
      )
        .filter(Boolean)
        .join("\n");
      if (joined) normalized.new_string = joined;
    }
  } else if (lower === "run_command") {
    canonical = "Bash";
    if (typeof args.CommandLine === "string")
      normalized.command = args.CommandLine;
    if (typeof args.toolSummary === "string")
      normalized.description = args.toolSummary;
  } else if (lower === "grep_search") {
    canonical = "Grep";
    if (typeof args.Query === "string") normalized.pattern = args.Query;
    if (typeof args.SearchPath === "string") normalized.path = args.SearchPath;
  } else if (lower === "find_by_name") {
    canonical = "Glob";
    if (typeof args.Pattern === "string") normalized.pattern = args.Pattern;
    if (typeof args.SearchDirectory === "string")
      normalized.path = args.SearchDirectory;
  } else if (lower === "search_web") {
    canonical = "WebSearch";
    if (typeof args.query === "string") normalized.query = args.query;
  } else if (lower === "read_url_content") {
    canonical = "WebFetch";
    if (typeof args.Url === "string") normalized.url = args.Url;
  } else if (lower === "invoke_subagent") {
    canonical = "Task";
    if (typeof args.Prompt === "string") normalized.prompt = args.Prompt;
    const role =
      typeof args.TypeName === "string"
        ? args.TypeName
        : typeof args.Role === "string"
          ? args.Role
          : undefined;
    if (role) normalized.subagent_type = role;
    if (typeof args.Role === "string") normalized.description = args.Role;
    if (typeof args.Model === "string") normalized.model = args.Model;
  } else if (lower === "update_steps") {
    canonical = "TodoWrite";
    if (Array.isArray(args.steps)) normalized.todos = args.steps;
  }

  return {
    toolName: canonical,
    rawToolName: rawName,
    toolUseId: typeof toolCall.id === "string" ? toolCall.id : undefined,
    toolInput: normalized,
    rawArgs: args,
  };
}

/**
 * Normalize an Antigravity stdin JSON object into AIDE's internal hook input shape.
 */
export function normalizeAntigravityHookInput(
  raw: AntigravityHookStdin,
): NormalizedAntigravityInput {
  const rawEvent = raw.hookEventName || "SessionStart";
  const sessionId = raw.conversationId || raw.session_id || "unknown";
  const workspaceFallback =
    Array.isArray(raw.workspacePaths) &&
    typeof raw.workspacePaths[0] === "string" &&
    raw.workspacePaths[0]
      ? raw.workspacePaths[0]
      : undefined;
  const cwd = raw.cwd || workspaceFallback || process.cwd();
  const transcriptPath = raw.transcriptPath || raw.transcript_path;
  const artifactDir =
    typeof raw.artifactDirectoryPath === "string" && raw.artifactDirectoryPath
      ? raw.artifactDirectoryPath
      : undefined;

  const invocationNum =
    typeof raw.invocationNum === "number" && Number.isSafeInteger(raw.invocationNum)
      ? raw.invocationNum
      : 0;
  const initialNumSteps =
    typeof raw.initialNumSteps === "number" &&
    Number.isSafeInteger(raw.initialNumSteps)
      ? raw.initialNumSteps
      : undefined;

  const hasError = typeof raw.error === "string" && raw.error.length > 0;
  let internalEvent = rawEvent;
  if (rawEvent === "PreInvocation") {
    internalEvent = "UserPromptSubmit";
  } else if (rawEvent === "PostToolUse" && hasError) {
    internalEvent = "PostToolUseFailure";
  }

  const tc = normalizeAntigravityToolCall(raw.toolCall);
  const toolName = tc.toolName ?? raw.tool_name;
  const toolInput = tc.toolInput ?? raw.tool_input;
  const toolUseId = tc.toolUseId ?? raw.tool_use_id;

  return {
    hook_event_name: internalEvent,
    raw_event_name: rawEvent,
    session_id: sessionId,
    cwd,
    ...(transcriptPath ? { transcript_path: transcriptPath } : {}),
    ...(artifactDir ? { artifact_directory_path: artifactDir } : {}),
    ...(typeof raw.lastUserInput === "string"
      ? { prompt: raw.lastUserInput }
      : typeof raw.prompt === "string"
        ? { prompt: raw.prompt }
        : {}),
    invocation_num: invocationNum,
    ...(initialNumSteps !== undefined
      ? { initial_num_steps: initialNumSteps }
      : {}),
    ...(toolName ? { tool_name: toolName } : {}),
    ...(tc.rawToolName ? { raw_tool_name: tc.rawToolName } : {}),
    ...(toolUseId ? { tool_use_id: toolUseId } : {}),
    ...(toolInput ? { tool_input: toolInput } : {}),
    ...(tc.rawArgs ? { raw_tool_args: tc.rawArgs } : {}),
    ...(hasError ? { error: raw.error, is_error: true } : {}),
    ...(rawEvent === "PostToolUse"
      ? { tool_result: { success: !hasError } }
      : {}),
    stop_hook_active: Boolean(raw.continuationActive ?? raw.stop_hook_active),
    ...(typeof raw.terminationReason === "string"
      ? { termination_reason: raw.terminationReason }
      : {}),
    ...(typeof raw.fullyIdle === "boolean"
      ? { fully_idle: raw.fullyIdle }
      : {}),
  };
}

/**
 * Format an injected systemMessage payload for SessionStart, PreInvocation,
 * or PostInvocation. Returns `{}` when text is empty.
 */
export function buildInjectStepsOutput(
  text?: string | null,
): Record<string, unknown> {
  const trimmed = text?.trim();
  if (!trimmed) return {};
  return {
    injectSteps: [
      {
        systemMessage: {
          systemMessage: trimmed,
        },
      },
    ],
  };
}

/**
 * Translate a standard AIDE/Claude hook JSON output object into strict
 * Antigravity protojson for the given Antigravity hook event name.
 */
export function translateToAntigravityOutput(
  antigravityEvent: string,
  aideOutput: unknown,
  onQueuedAdvisory?: (text: string) => void,
): Record<string, unknown> {
  if (!aideOutput || typeof aideOutput !== "object") return {};
  const out = aideOutput as Record<string, unknown>;
  const specific =
    out.hookSpecificOutput && typeof out.hookSpecificOutput === "object"
      ? (out.hookSpecificOutput as Record<string, unknown>)
      : undefined;
  const additionalContext =
    typeof specific?.additionalContext === "string"
      ? specific.additionalContext
      : undefined;

  switch (antigravityEvent) {
    case "SessionStart":
    case "PreInvocation":
    case "PostInvocation":
      return buildInjectStepsOutput(additionalContext);

    case "PreToolUse": {
      if (out.continue === false || out.allow === false) {
        const reason =
          (typeof out.message === "string" && out.message) ||
          (typeof out.reason === "string" && out.reason) ||
          "Blocked by aide policy";
        return { decision: "deny", reason };
      }
      if (additionalContext && onQueuedAdvisory) {
        onQueuedAdvisory(additionalContext);
      }
      if (out.allow === true) {
        return { decision: "allow" };
      }
      return {};
    }

    case "PostToolUse": {
      if (additionalContext && onQueuedAdvisory) {
        onQueuedAdvisory(additionalContext);
      }
      if (typeof specific?.updatedToolOutput === "string") {
        return { overwriteResult: specific.updatedToolOutput };
      }
      return {};
    }

    case "Stop": {
      if (out.decision === "block" || out.decision === "continue") {
        return {
          decision: "continue",
          ...(typeof out.reason === "string" && out.reason
            ? { reason: out.reason }
            : {}),
        };
      }
      return {};
    }

    default:
      return {};
  }
}

// =============================================================================
// Per-conversation scratch state (advisory queue & compaction step tracking)
// =============================================================================

function stateFilePath(
  sessionId: string,
  artifactDirectoryPath?: string,
  stateBaseDir?: string,
): string {
  const hash = createHash("sha256").update(sessionId).digest("hex").slice(0, 24);
  if (stateBaseDir) {
    return join(stateBaseDir, `${hash}.json`);
  }
  if (artifactDirectoryPath && isAbsolute(artifactDirectoryPath)) {
    return join(artifactDirectoryPath, "scratch", `.aide-hook-state-${hash}.json`);
  }
  return join(tmpdir(), "aide-antigravity-hooks", `${hash}.json`);
}

export function readAntigravityState(
  sessionId: string,
  artifactDirectoryPath?: string,
  stateBaseDir?: string,
): AntigravityHookState {
  if (!sessionId || sessionId === "unknown") {
    return { version: 1, advisories: [] };
  }
  const path = stateFilePath(sessionId, artifactDirectoryPath, stateBaseDir);
  try {
    const parsed = JSON.parse(readFileSync(path, "utf-8"));
    if (parsed?.version === 1 && Array.isArray(parsed.advisories)) {
      return {
        version: 1,
        advisories: parsed.advisories.filter(
          (a: unknown): a is string => typeof a === "string" && a.length > 0,
        ),
        ...(typeof parsed.lastInitialNumSteps === "number"
          ? { lastInitialNumSteps: parsed.lastInitialNumSteps }
          : {}),
      };
    }
  } catch {
    // Missing or unreadable — start clean
  }
  return { version: 1, advisories: [] };
}

export function writeAntigravityState(
  sessionId: string,
  state: AntigravityHookState,
  artifactDirectoryPath?: string,
  stateBaseDir?: string,
): void {
  if (!sessionId || sessionId === "unknown") return;
  const target = stateFilePath(sessionId, artifactDirectoryPath, stateBaseDir);
  const dir = dirname(target);
  const tmp = `${target}.${randomUUID()}.tmp`;
  try {
    mkdirSync(dir, { recursive: true, mode: 0o700 });
    writeFileSync(tmp, JSON.stringify(state), { mode: 0o600 });
    renameSync(tmp, target);
  } catch (err) {
    debug(SOURCE, `Failed to write hook scratch state: ${err}`);
    rmSync(tmp, { force: true });
  }
}

function appendAdvisories(
  sessionId: string,
  newAdvisories: string[],
  artifactDirectoryPath?: string,
): void {
  const clean = newAdvisories.map((s) => s.trim()).filter(Boolean);
  if (clean.length === 0 || !sessionId || sessionId === "unknown") return;
  const state = readAntigravityState(sessionId, artifactDirectoryPath);
  for (const item of clean) {
    if (!state.advisories.includes(item) && state.advisories.length < 16) {
      state.advisories.push(item);
    }
  }
  writeAntigravityState(sessionId, state, artifactDirectoryPath);
}

function drainAdvisories(
  sessionId: string,
  artifactDirectoryPath?: string,
): string[] {
  if (!sessionId || sessionId === "unknown") return [];
  const state = readAntigravityState(sessionId, artifactDirectoryPath);
  if (state.advisories.length === 0) return [];
  const drained = state.advisories;
  state.advisories = [];
  writeAntigravityState(sessionId, state, artifactDirectoryPath);
  return drained;
}

// =============================================================================
// Subagent priming helper (PreToolUse overwrite on invoke_subagent)
// =============================================================================

function buildSubagentPrimingContext(
  binary: string,
  cwd: string,
): string | null {
  if (isFalsy(process.env.AIDE_MEMORY_INJECT)) return null;
  const projectName = getProjectName(cwd);
  let globalMems: string[] = [];
  let projectMems: string[] = [];
  let overridingDecisions: string[] = [];
  let ordinaryDecisions: string[] = [];

  try {
    const out = execFileSync(
      binary,
      [
        "memory",
        "list",
        "--category=global",
        "--tags=scope:global",
        "--format=json",
      ],
      { cwd, stdio: ["pipe", "pipe", "pipe"], timeout: hookCommandTimeout(2500) },
    )
      .toString()
      .trim();
    if (out && out !== "[]") {
      globalMems = (JSON.parse(out) as Array<{ content: string }>).map(
        (m) => m.content,
      );
    }
  } catch {
    // optional
  }

  try {
    const out = execFileSync(
      binary,
      ["memory", "list", `--tags=project:${projectName}`, "--format=json"],
      { cwd, stdio: ["pipe", "pipe", "pipe"], timeout: hookCommandTimeout(2500) },
    )
      .toString()
      .trim();
    if (out && out !== "[]") {
      projectMems = (JSON.parse(out) as Array<{ content: string }>).map(
        (m) => m.content,
      );
    }
  } catch {
    // optional
  }

  try {
    const out = execFileSync(binary, ["decision", "list", "--format=json"], {
      cwd,
      stdio: ["pipe", "pipe", "pipe"],
      timeout: hookCommandTimeout(2500),
    })
      .toString()
      .trim();
    if (out && out !== "[]") {
      const decisions: Array<ContextualDecision & { precedence?: number }> =
        JSON.parse(out);
      overridingDecisions = decisions
        .filter((d) => (d.precedence ?? 0) >= DECISION_PRECEDENCE_OVERRIDE)
        .map(renderContextualDecision);
      ordinaryDecisions = decisions
        .filter((d) => (d.precedence ?? 0) < DECISION_PRECEDENCE_OVERRIDE)
        .map(renderContextualDecision);
    }
  } catch {
    // optional
  }

  if (
    globalMems.length === 0 &&
    projectMems.length === 0 &&
    overridingDecisions.length === 0 &&
    ordinaryDecisions.length === 0
  ) {
    return null;
  }

  const lines: string[] = ["<aide-subagent-context>"];
  if (overridingDecisions.length || ordinaryDecisions.length) {
    lines.push("", DECISION_APPLICABILITY_GUIDANCE);
  }
  if (globalMems.length > 0) {
    lines.push("", "## User Preferences", "");
    for (const m of globalMems) lines.push(`- ${m}`);
  }
  if (projectMems.length > 0) {
    lines.push("", "## Project Context", "");
    for (const m of projectMems) lines.push(`- ${m}`);
  }
  if (overridingDecisions.length > 0) {
    lines.push(
      "",
      "## Overriding Decisions",
      "",
      "Within their stated applicability, these decisions take precedence over ordinary decisions and general best practice:",
      "",
    );
    for (const d of overridingDecisions) lines.push(`- ${d}`);
  }
  if (ordinaryDecisions.length > 0) {
    lines.push("", "## Project Decisions", "");
    for (const d of ordinaryDecisions) lines.push(`- ${d}`);
  }
  lines.push("", "</aide-subagent-context>");
  return lines.join("\n");
}

// =============================================================================
// Loom personal context refresh helper (PreInvocation turn start)
// =============================================================================

type GuidanceRecord = NonNullable<MemoryInjection["personalContext"]>[number];
type FileGuidance = GuidanceRecord & { source_path: string; hash: string };

function isFileGuidance(record: GuidanceRecord): record is FileGuidance {
  return (
    (record.kind === "guidance" || record.kind === "reference") &&
    Boolean(record.source_path) &&
    Boolean(record.hash)
  );
}

function refreshLoomContext(
  binary: string,
  cwd: string,
  sessionId: string,
): string | null {
  if (!sessionId || sessionId === "unknown" || !isAbsolute(cwd)) return null;
  try {
    const { root, hasMarker } = findProjectRoot(cwd);
    if (!hasMarker) return null;
    // Antigravity hook payloads do not report an authoritative loaded-file list;
    // keep loadedPaths empty per the harness-integration evidence contract.
    const state = new HarnessInstructions({
      harness: "antigravity",
      sessionId,
      cwd: root,
    });
    const context = readSessionContext(
      binary,
      root,
      getProjectName(root),
      0,
      state.contextHash(),
      [],
    );
    const records = (context?.personalContext ?? [])
      .filter(isFileGuidance)
      .filter((r) => state.claim(r.source_id, r.source_path, r.hash));
    if (context?.loomContextHash) state.saveContextHash(context.loomContextHash);
    if (records.length === 0) return null;

    const events = records.map((record, index) => {
      const src = context?.sources?.find((c) => c.id === record.hash);
      const provenance = src && loomProvenance(src, index);
      return injectionBatchEvent({
        source: "antigravity-instructions",
        delivery: { channel: "prompt", reason: "antigravity-instructions" },
        subtype: record.kind,
        name: record.source_id,
        content: record.content,
        redactPreview: !src || loomPreviewPrivate(src),
        sessionId,
        attrs: {
          source_id: record.source_id,
          ...(provenance
            ? { loom_provenance: JSON.stringify([provenance]) }
            : {}),
        },
      });
    });
    recordObserveEventsBatch(binary, root, events);
    return formatLoomGuidance(records);
  } catch (err) {
    debug(SOURCE, `Loom refresh skipped: ${err}`);
    return null;
  }
}

// =============================================================================
// Composite Lifecycle Handlers
// =============================================================================

function resolvePluginRoot(): string {
  const envRoot =
    process.env.AIDE_PLUGIN_ROOT ||
    process.env.PLUGIN_ROOT ||
    process.env.CLAUDE_PLUGIN_ROOT;
  if (envRoot && existsSync(envRoot)) return envRoot;
  const thisDir = dirname(fileURLToPath(import.meta.url));
  return resolve(thisDir, "..", "..");
}

function spawnHookScript(
  scriptFile: string,
  normalized: NormalizedAntigravityInput,
  deadline?: number,
): unknown {
  const pluginRoot = resolvePluginRoot();
  const scriptPath = join(pluginRoot, "src", "hooks", scriptFile);
  if (!existsSync(scriptPath)) return {};

  const out = execFileSync(process.execPath, [scriptPath], {
    input: JSON.stringify(normalized),
    encoding: "utf8",
    stdio: ["pipe", "pipe", "inherit"],
    env: {
      ...process.env,
      AIDE_PLUGIN_ROOT: pluginRoot,
      AIDE_PLATFORM: "antigravity",
      ...(deadline === undefined
        ? {}
        : { AIDE_HOOK_DEADLINE_MS: String(deadline) }),
    },
    timeout: 60_000,
  });
  const lastLine = out
    .trim()
    .split("\n")
    .filter((l) => l.trim())
    .at(-1);
  return lastLine ? JSON.parse(lastLine) : {};
}

function handleSessionStart(
  normalized: NormalizedAntigravityInput,
  deadline?: number,
): Record<string, unknown> {
  let result: Record<string, unknown> = {};
  try {
    const rawOut = spawnHookScript("session-start.ts", normalized, deadline);
    result = translateToAntigravityOutput("SessionStart", rawOut);
  } catch (err) {
    debug(SOURCE, `session-start subprocess failed: ${err}`);
  }

  // Bounded transcript usage catch-up on startup/resume
  if (normalized.session_id !== "unknown") {
    try {
      const binary = findAideBinary(normalized.cwd, normalized.session_id);
      if (binary) {
        catchUpTranscriptUsage(
          binary,
          normalized.cwd,
          "antigravity",
          normalized.session_id,
          normalized.transcript_path,
          { budgetMs: 1500 },
        );
      }
    } catch {
      // non-fatal
    }
  }

  return result;
}

function handlePreInvocation(
  normalized: NormalizedAntigravityInput,
): Record<string, unknown> {
  const { cwd, session_id: sessionId } = normalized;
  setSessionContext(sessionId);
  setDebugCwd(cwd);

  const sections: string[] = [];
  const binary = findAideBinary(cwd, sessionId);

  // 1. Check trajectory step count for mid-session compaction / rewind, and
  // drain any advisories left over if PostInvocation did not already emit them.
  if (sessionId && sessionId !== "unknown") {
    const state = readAntigravityState(
      sessionId,
      normalized.artifact_directory_path,
    );
    const prevSteps = state.lastInitialNumSteps;
    const curSteps = normalized.initial_num_steps;
    let stateChanged = false;

    if (curSteps !== undefined && curSteps !== prevSteps) {
      state.lastInitialNumSteps = curSteps;
      stateChanged = true;
    }

    if (state.advisories.length > 0) {
      sections.push(...state.advisories);
      state.advisories = [];
      stateChanged = true;
    }

    if (stateChanged) {
      writeAntigravityState(
        sessionId,
        state,
        normalized.artifact_directory_path,
      );
    }

    if (
      binary &&
      typeof prevSteps === "number" &&
      typeof curSteps === "number" &&
      curSteps < prevSteps
    ) {
      try {
        const window = updateHookContextWindow(
          binary,
          cwd,
          "antigravity",
          normalized,
          "compact",
        );
        recordObserveEvent(binary, cwd, {
          kind: "session",
          name: "post-compact",
          category: "lifecycle",
          subtype: "compact",
          session: sessionId,
          attrs: {
            host: "antigravity",
            actor_id: sessionId,
            context_status: window?.status ?? "unknown",
            ...(window ? { context_epoch: window.id } : {}),
          },
        });
        const resume = buildResumeContext(binary, cwd, sessionId, "compact");
        if (resume) {
          sections.unshift(resume);
          emitInjectionEvent(binary, cwd, {
            source: "resume-checkpoint",
            delivery: { channel: "prompt", reason: "resume-checkpoint" },
            subtype: "session_memory",
            content: resume,
            sessionId,
            attrs: { trigger: "compact" },
          });
        }
      } catch (err) {
        debug(SOURCE, `Compaction recovery skipped: ${err}`);
      }
    }
  }

  // 2. Turn-start actions run only on invocationNum === 0 (equivalent to UserPromptSubmit).
  if (normalized.invocation_num === 0) {
    const prompt = normalized.prompt || "";

    // Ensure .aide directories exist when anchored to a valid project root
    const { root, hasMarker } = getAnchoredRoot({ sessionId, cwd });
    if (hasMarker || !(loadGlobalConfig().requireGit ?? true)) {
      for (const sub of ["", "skills", "config", "state", "memory"]) {
        const d = sub ? join(root, ".aide", sub) : join(root, ".aide");
        if (!existsSync(d)) {
          try {
            mkdirSync(d, { recursive: true });
          } catch {
            // ignore
          }
        }
      }
    }

    if (prompt && binary && reflectEnabled(cwd)) {
      try {
        recordObserveEvent(binary, cwd, {
          kind: "hook",
          name: "user_prompt",
          category: "input",
          tokens: Math.round(prompt.length / 3.0),
          session: sessionId,
          attrs: { text: previewContent(prompt, 2000) },
        });
      } catch {
        // non-fatal
      }
    }

    if (prompt) {
      try {
        const pluginRoot = resolvePluginRoot();
        const skills = discoverSkills(cwd, pluginRoot);
        const plan = planSkillInjection(
          prompt,
          skills,
          "antigravity",
          () =>
            binary
              ? hookSkillClaims(binary, cwd, "antigravity", sessionId)
              : undefined,
        );
        if (plan.matched.length > 0 && plan.text) {
          sections.push(plan.text);
          if (binary) {
            try {
              if (plan.reminder) {
                emitInjectionEvent(binary, cwd, {
                  source: "skill-injector",
                  delivery: { channel: "prompt", reason: "skill-reminder" },
                  subtype: "skill",
                  name: "skill-reminder",
                  content: plan.reminder,
                  sessionId,
                  attrs: {
                    host: "antigravity",
                    suppressed_skill_count: String(plan.reused.length),
                  },
                });
              }
              for (const skill of plan.fresh) {
                emitInjectionEvent(binary, cwd, {
                  source: "skill-injector",
                  delivery: plan.delivery,
                  attrs: { host: "antigravity" },
                  subtype: "skill",
                  name: skill.name,
                  content: skill.content,
                  sessionId,
                });
              }
            } catch {
              // non-fatal
            }
          }
        }
      } catch (err) {
        debug(SOURCE, `Skill matching failed: ${err}`);
      }
    }

    if (binary) {
      const loomText = refreshLoomContext(binary, cwd, sessionId);
      if (loomText) sections.push(loomText);

      if (sessionId !== "unknown") {
        try {
          catchUpTranscriptUsage(
            binary,
            cwd,
            "antigravity",
            sessionId,
            normalized.transcript_path,
            { budgetMs: 1500 },
          );
        } catch {
          // non-fatal
        }
      }
    }
  }

  return buildInjectStepsOutput(sections.join("\n\n"));
}

function handlePostInvocation(
  normalized: NormalizedAntigravityInput,
): Record<string, unknown> {
  const advisories = drainAdvisories(
    normalized.session_id,
    normalized.artifact_directory_path,
  );
  return buildInjectStepsOutput(advisories.join("\n\n"));
}

function handlePreToolUse(
  normalized: NormalizedAntigravityInput,
): Record<string, unknown> {
  const { cwd, session_id: sessionId } = normalized;
  const toolName = normalized.tool_name || "";
  const toolInput = normalized.tool_input || {};
  setSessionContext(sessionId);
  setDebugCwd(cwd);

  const binary = findAideBinary(cwd, sessionId);

  // 1. Track active tool for HUD / statusline
  if (binary && sessionId && toolName) {
    try {
      trackToolUse(binary, cwd, {
        toolName,
        agentId: sessionId,
        toolInput: toolInput as ToolUseInfo["toolInput"],
      });
    } catch {
      // non-fatal
    }
  }

  // 2. Role enforcement & active mode reminder + abandoned dependency advisory
  let activeMode: string | null = null;
  if (binary) {
    try {
      activeMode = getState(binary, cwd, "mode");
    } catch {
      // non-fatal
    }
  }
  const enf = evaluateToolUse(toolName, undefined, activeMode);
  if (!enf.allowed) {
    return {
      decision: "deny",
      reason: enf.denyMessage || "Tool blocked by aide role policy.",
    };
  }

  const advisories: string[] = [];
  const depAdv = dependencyAdvisory(
    toolName,
    toolInput,
    cwd,
    sessionId,
    binary,
  );
  const enfReminder = [enf.reminder, depAdv].filter(Boolean).join("\n");
  if (enfReminder) {
    advisories.push(enfReminder);
    if (binary) {
      try {
        emitInjectionEvent(binary, cwd, {
          source: "pre-tool-enforcer",
          delivery: { channel: "tool", reason: "pre-tool-enforcer" },
          subtype: "guard",
          content: enfReminder,
          sessionId,
          attrs: {
            tool: toolName,
            ...(activeMode ? { mode: activeMode } : {}),
          },
        });
      } catch {
        // non-fatal
      }
    }
  }

  // 3. Write guard (skip when write_file is called in Append mode)
  if (normalized.raw_tool_args?.Append !== true) {
    const wg = checkWriteGuard(toolName, toolInput, cwd);
    if (!wg.allowed && wg.message) {
      advisories.push(wg.message);
      if (binary) {
        try {
          const filePath = (toolInput.file_path as string) || "";
          emitInjectionEvent(binary, cwd, {
            source: "write-guard",
            delivery: { channel: "tool", reason: "write-guard" },
            subtype: "guard",
            content: wg.message,
            sessionId,
            attrs: { tool: toolName, ...(filePath ? { file: filePath } : {}) },
          });
        } catch {
          // non-fatal
        }
      }
    }
  }

  // 4. Context guard (large unbounded Read advisory + smart-read hint)
  const cg = checkContextGuard(toolName, toolInput, cwd, sessionId);
  if (cg.shouldAdvise && cg.advisory) {
    advisories.push(cg.advisory);
    if (binary) {
      try {
        emitInjectionEvent(binary, cwd, {
          source: "context-guard",
          delivery: { channel: "tool", reason: "context-guard" },
          subtype: "guard",
          name: "large-file-advisory",
          content: cg.advisory,
          sessionId,
          attrs: { tool: toolName },
        });
      } catch {
        // non-fatal
      }
    }
  } else {
    const hint = checkSmartReadHint(toolName, toolInput, cwd, binary, {
      host: "antigravity",
      sessionId,
      actorId: sessionId,
    });
    if (hint.shouldHint && hint.hint) {
      advisories.push(hint.hint);
      if (binary) {
        try {
          emitInjectionEvent(binary, cwd, {
            source: "context-guard",
            delivery: { channel: "tool", reason: "context-guard" },
            subtype: "guard",
            name: "smart-read-hint",
            content: hint.hint,
            sessionId,
            attrs: { tool: toolName },
          });
        } catch {
          // non-fatal
        }
      }
    }
  }

  // 5. Search enrichment on Grep (grep_search)
  const se = checkSearchEnrichment(toolName, toolInput, cwd, binary);
  if (se.shouldEnrich && se.enrichment) {
    advisories.push(se.enrichment);
    if (binary) {
      try {
        emitInjectionEvent(binary, cwd, {
          source: "search-enrichment",
          delivery: { channel: "tool", reason: "search-enrichment" },
          subtype: "enrichment",
          name: "enrichment",
          content: se.enrichment,
          sessionId,
          attrs: { tool: toolName },
        });
      } catch {
        // non-fatal
      }
    }
  }

  appendAdvisories(
    sessionId,
    advisories,
    normalized.artifact_directory_path,
  );

  // 6. Subagent priming on invoke_subagent via PreToolUse argument overwrite
  if (
    binary &&
    normalized.raw_tool_name?.toLowerCase() === "invoke_subagent" &&
    typeof normalized.raw_tool_args?.Prompt === "string" &&
    !normalized.raw_tool_args.Prompt.includes("<aide-subagent-context>")
  ) {
    const subagentContext = buildSubagentPrimingContext(binary, cwd);
    const agentType =
      (normalized.raw_tool_args.TypeName as string) ||
      (normalized.raw_tool_args.Role as string) ||
      "subagent";
    try {
      recordObserveEvent(binary, cwd, {
        kind: "session",
        name: "subagent-start",
        category: "lifecycle",
        subtype: agentType,
        session: sessionId,
        attrs: { agent_type: agentType, host: "antigravity" },
      });
    } catch {
      // non-fatal
    }
    if (subagentContext) {
      try {
        emitInjectionEvent(binary, cwd, {
          source: "subagent-tracker",
          delivery: { channel: "subagent", reason: "subagent-tracker" },
          subtype: "signal",
          name: "subagent-priming",
          content: subagentContext,
          sessionId,
          attrs: { agent_type: agentType },
        });
      } catch {
        // non-fatal
      }
      return {
        decision: "allow",
        overwrite: {
          Prompt: `${subagentContext}\n\n${normalized.raw_tool_args.Prompt}`,
        },
      };
    }
  }

  return {};
}

function handlePostToolUse(
  normalized: NormalizedAntigravityInput,
): Record<string, unknown> {
  const { cwd, session_id: sessionId } = normalized;
  const toolName = normalized.tool_name || "";
  const toolInput = normalized.tool_input || {};
  setSessionContext(sessionId);
  setDebugCwd(cwd);

  const binary = findAideBinary(cwd, sessionId);

  // 1. Tool observation
  if (binary && toolName) {
    try {
      recordToolEvent(binary, cwd, {
        toolName,
        rawToolName: normalized.raw_tool_name,
        toolInput: toolInput as Record<string, unknown>,
        success: !normalized.is_error,
        errorText: normalized.error,
        sessionId,
        host: "antigravity",
        invocationId: normalized.tool_use_id,
        actorId: sessionId,
      });
    } catch (err) {
      debug(SOURCE, `tool-observe failed: ${err}`);
    }
  }

  // 2. HUD state update + partial memory capture for checkpoints/summaries
  if (binary && toolName) {
    try {
      updateToolStats(binary, cwd, toolName, sessionId, sessionId);
      storePartialMemory(binary, cwd, {
        toolName,
        sessionId,
        filePath: toolInput.file_path as string | undefined,
        command: toolInput.command as string | undefined,
        description: toolInput.description as string | undefined,
        success: !normalized.is_error,
      });
      const config = loadHudConfig(cwd, sessionId);
      const state = getSessionState(cwd, sessionId);
      const agents = sessionId
        ? getAgentStates(cwd).filter((a) => a.session === sessionId)
        : [];
      writeHudOutput(cwd, formatHud(config, state, agents, cwd), sessionId);
    } catch (err) {
      debug(SOURCE, `hud-updater failed: ${err}`);
    }
  }

  // 3. Comment checker on successful Write/Edit calls
  if (!normalized.is_error && toolName) {
    const filePath = getCheckableFilePath(toolName, toolInput);
    const contentResult = filePath
      ? getContentToCheck(toolName, toolInput)
      : null;
    if (filePath && contentResult) {
      const [content, isNewContent] = contentResult;
      const check = checkComments(filePath, content, isNewContent);
      if (check.hasExcessiveComments && check.warning) {
        appendAdvisories(
          sessionId,
          [check.warning],
          normalized.artifact_directory_path,
        );
        if (binary) {
          try {
            emitInjectionEvent(binary, cwd, {
              source: "comment-checker",
              delivery: { channel: "tool", reason: "comment-checker" },
              subtype: "guard",
              content: check.warning,
              sessionId,
              attrs: {
                tool: toolName,
                file: filePath,
                suspicious_count: String(check.suspiciousCount),
              },
            });
          } catch {
            // non-fatal
          }
        }
      }
    }
  }

  return {};
}

function handleStop(
  normalized: NormalizedAntigravityInput,
): Record<string, unknown> {
  const { cwd, session_id: sessionId } = normalized;
  setSessionContext(sessionId);
  setDebugCwd(cwd);

  const binary = findAideBinary(cwd, sessionId);
  if (!binary) return {};

  // 1. Autopilot persistence gate (skip if Stop hook continuation is already active)
  if (
    !normalized.stop_hook_active &&
    normalized.termination_reason !== "USER_CANCELED" &&
    normalized.termination_reason !== "ERROR"
  ) {
    try {
      const persistence = checkPersistence(binary, cwd, sessionId, sessionId);
      if (persistence) {
        return {
          decision: "continue",
          reason: persistence.reason,
        };
      }
    } catch (err) {
      debug(SOURCE, `persistence check failed: ${err}`);
    }
  }

  // 2. Transcript model usage collection
  if (normalized.transcript_path && sessionId && sessionId !== "unknown") {
    try {
      const usage = collectTranscriptUsage(
        normalized.transcript_path,
        "antigravity",
        sessionId,
      );
      recordModelUsage(binary, cwd, usage.events);
    } catch (err) {
      debug(SOURCE, `transcript usage failed: ${err}`);
    }
  }

  // 3. Session summary from partials + transcript
  if (!normalized.stop_hook_active && sessionId && sessionId !== "unknown") {
    try {
      const partials = gatherPartials(binary, cwd, sessionId);
      let summary: string | null =
        partials.length > 0 ? buildSummaryFromPartials(partials) : null;
      if (!summary && normalized.transcript_path) {
        summary = buildSessionSummary(normalized.transcript_path);
      }
      if (summary) {
        if (storeSessionSummary(binary, cwd, sessionId, summary) && partials.length > 0) {
          cleanupPartials(binary, cwd, sessionId);
        }
      } else if (partials.length > 0) {
        cleanupPartials(binary, cwd, sessionId);
      }
    } catch (err) {
      debug(SOURCE, `session-summary failed: ${err}`);
    }
  }

  // 4. Per-agent state cleanup
  if (sessionId && sessionId !== "unknown") {
    try {
      cleanupAgent(binary, cwd, sessionId);
    } catch {
      // non-fatal
    }
  }

  // 5. Instinct / reflect evaluation (no-op in binary when disabled)
  if (sessionId && sessionId !== "unknown") {
    try {
      execFileSync(binary, ["reflect", "run", `--session=${sessionId}`], {
        cwd,
        timeout: hookCommandTimeout(8000),
        stdio: ["pipe", "pipe", "pipe"],
      });
    } catch {
      // non-fatal
    }
  }

  return {};
}

export const ANTIGRAVITY_COMPOSITE_HOOKS = [
  "session-start",
  "pre-invocation",
  "post-invocation",
  "pre-tool",
  "post-tool",
  "stop",
] as const;

/**
 * Execute an Antigravity hook (composite or individual) and return its
 * strict protojson result object.
 */
export function executeAntigravityHook(
  hookName: string,
  rawInput: string,
  scriptMap: Record<string, string>,
  deadline?: number,
): Record<string, unknown> {
  if (!rawInput.trim()) return {};
  const parsed = JSON.parse(rawInput) as AntigravityHookStdin;
  const normalized = normalizeAntigravityHookInput(parsed);

  switch (hookName) {
    case "session-start":
      return handleSessionStart(normalized, deadline);
    case "pre-invocation":
      return handlePreInvocation(normalized);
    case "post-invocation":
      return handlePostInvocation(normalized);
    case "pre-tool":
      return handlePreToolUse(normalized);
    case "post-tool":
      return handlePostToolUse(normalized);
    case "stop":
      return handleStop(normalized);
    default: {
      const scriptFile = scriptMap[hookName];
      if (!scriptFile) {
        throw new Error(`Unknown Antigravity hook: ${hookName}`);
      }
      const rawOut = spawnHookScript(scriptFile, normalized, deadline);
      return translateToAntigravityOutput(
        normalized.raw_event_name,
        rawOut,
        (advisory) =>
          appendAdvisories(
            normalized.session_id,
            [advisory],
            normalized.artifact_directory_path,
          ),
      );
    }
  }
}

/**
 * CLI entry point for `aide-plugin hook --platform antigravity <name>`.
 */
export async function dispatchAntigravityHook(
  hookName: string,
  scriptMap: Record<string, string>,
): Promise<void> {
  // Always fail open with `{}` (valid protojson across all Antigravity events).
  installHookSafetyNet(SOURCE, {});
  process.env.AIDE_PLATFORM = "antigravity";
  const deadline = startHookBudget(hookName);

  try {
    const rawInput = await readStdin();
    const output = executeAntigravityHook(
      hookName,
      rawInput,
      scriptMap,
      deadline,
    );
    emitHookResult(output);
  } catch (err) {
    debug(SOURCE, `Antigravity hook ${hookName} failed: ${err}`);
    emitHookResult({});
  }
}
