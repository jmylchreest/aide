import {
  renderContextualDecision,
  DECISION_APPLICABILITY_GUIDANCE,
  applicabilityLabel,
} from "./decision-context.js";
/**
 * Session initialization logic — platform-agnostic.
 *
 * Extracted from src/hooks/session-start.ts.
 * Handles directory creation, config loading, session state,
 * memory fetching, and welcome context building.
 */

import {
  existsSync,
  readFileSync,
  writeFileSync,
  mkdirSync,
  readdirSync,
  unlinkSync,
  statSync,
} from "fs";
import { basename, join } from "path";
import { execFileSync } from "child_process";
import { homedir } from "os";
import type {
  AideConfig,
  SessionState,
  SessionInitResult,
  MemoryInjection,
  InjectedSource,
  StartupNotices,
} from "./types.js";
import { DEFAULT_CONFIG, DECISION_PRECEDENCE_OVERRIDE } from "./types.js";
import { isTruthy, isFalsy } from "../lib/hook-utils.js";
import { anchoredRoot } from "../lib/anchor.js";
import { debug } from "../lib/logger.js";

/**
 * Ensure all .aide directories exist
 */
export function ensureDirectories(cwd: string): {
  created: number;
  existed: number;
} {
  // Resolve to the canonical project root so we don't plant a stray .aide/
  // in a subdirectory the harness happened to launch from. When no marker
  // is found, fall back to cwd (caller's hasMarker gate elsewhere refuses
  // bootstrap unless AIDE_FORCE_INIT is set).
  const { root } = anchoredRoot(cwd);
  const dirs = [
    join(root, ".aide"),
    join(root, ".aide", "skills"),
    join(root, ".aide", "config"),
    join(root, ".aide", "state"),
    join(root, ".aide", "memory"),
    join(root, ".aide", "worktrees"),
    join(root, ".aide", "_logs"),
    join(homedir(), ".aide"),
    join(homedir(), ".aide", "skills"),
    join(homedir(), ".aide", "config"),
  ];

  let created = 0;
  let existed = 0;

  for (const dir of dirs) {
    if (!existsSync(dir)) {
      try {
        mkdirSync(dir, { recursive: true });
        created++;
      } catch {
        // May not have permission
      }
    } else {
      existed++;
    }
  }

  // Ensure .gitignore exists in .aide directory.
  // Structure: exclude all local-only runtime data, allow shared/ and config/.
  // shared/ contains git-friendly markdown exports (decisions, memories).
  const gitignorePath = join(root, ".aide", ".gitignore");
  const requiredGitignoreContent = `# AIDE local runtime files - do not commit
# These are machine-specific and/or binary (non-mergeable)
_logs/
state/
bin/
worktrees/
memory/
code/
grammars/
cache/

# Runtime socket - machine-specific
aide.sock

# MCP sync state - machine-specific
config/mcp.json
config/mcp-sync.journal.json

# Legacy top-level database
aide-memory.db

# Shared data IS committed (git-friendly markdown with frontmatter)
# See: aide share export / aide share import
!shared/
`;
  if (!existsSync(gitignorePath)) {
    try {
      writeFileSync(gitignorePath, requiredGitignoreContent);
    } catch {
      // Ignore
    }
  } else {
    // Migrate old gitignore format
    try {
      let existingContent = readFileSync(gitignorePath, "utf-8");
      let updated = false;

      // Ensure shared/ is allowed
      if (!existingContent.includes("!shared/")) {
        existingContent =
          existingContent.trimEnd() +
          `\n
# Shared data IS committed (git-friendly markdown with frontmatter)
!shared/
`;
        updated = true;
      }

      // Ensure grammars are ignored (platform-specific binaries)
      if (!existingContent.includes("grammars/")) {
        existingContent =
          existingContent.trimEnd() +
          `\n
# Tree-sitter grammars - platform-specific binaries
grammars/
`;
        updated = true;
      }

      // Ensure the subscription cache (git clones of peer context repos)
      // is ignored — an embedded checkout must never reach the host repo
      if (!existingContent.includes("cache/")) {
        existingContent =
          existingContent.trimEnd() +
          `\n
# Subscription cache - machine-local peer checkouts (aide sync)
cache/
`;
        updated = true;
      }

      // Ensure runtime socket is ignored
      if (!existingContent.includes("aide.sock")) {
        existingContent =
          existingContent.trimEnd() +
          `\n
# Runtime socket - machine-specific
aide.sock
`;
        updated = true;
      }

      // Ensure MCP sync files are ignored
      if (!existingContent.includes("config/mcp.json")) {
        existingContent =
          existingContent.trimEnd() +
          `\n
# MCP sync state - machine-specific
config/mcp.json
config/mcp-sync.journal.json
`;
        updated = true;
      }

      if (updated) {
        writeFileSync(gitignorePath, existingContent);
      }
    } catch {
      // Ignore
    }
  }

  return { created, existed };
}

/**
 * Get project name from git remote or directory name
 */
export function getProjectName(cwd: string): string {
  try {
    const remoteUrl = execFileSync(
      "git",
      ["config", "--get", "remote.origin.url"],
      {
        cwd,
        stdio: ["pipe", "pipe", "pipe"],
        timeout: 2000,
      },
    )
      .toString()
      .trim();

    const match = remoteUrl.match(/[/:]([^/]+?)(?:\.git)?$/);
    if (match) return match[1];
  } catch {
    // Not a git repo or no remote
  }

  return basename(cwd) || "unknown";
}

/**
 * Load config from ~/.aide/config/aide.json (global).
 * Used before a project root has been resolved (e.g. by the SessionStart
 * hook deciding whether to honour `requireGit`).
 */
export function loadGlobalConfig(): AideConfig {
  const configPath = join(homedir(), ".aide", "config", "aide.json");
  if (!existsSync(configPath)) return DEFAULT_CONFIG;
  try {
    return {
      ...DEFAULT_CONFIG,
      ...JSON.parse(readFileSync(configPath, "utf-8")),
    };
  } catch {
    return DEFAULT_CONFIG;
  }
}

/**
 * Load config layered as: defaults → global (~/.aide/config/aide.json) →
 * project (`<cwd>/.aide/config/aide.json`). Project values override global.
 * Does NOT create a default config file — only user-set values are persisted.
 */
export function loadConfig(cwd: string): AideConfig {
  const global = loadGlobalConfig();
  const { root } = anchoredRoot(cwd);
  const projectPath = join(root, ".aide", "config", "aide.json");

  if (existsSync(projectPath)) {
    try {
      const project = JSON.parse(readFileSync(projectPath, "utf-8"));
      return { ...DEFAULT_CONFIG, ...global, ...project };
    } catch {
      return global;
    }
  }

  return global;
}

/** A cheap gate before starting a process. Go confirms the projection returned. */
export function progressiveConfigured(cwd: string): boolean {
  if (isFalsy(process.env.AIDE_MEMORY_INJECT)) return false;
  const mode = process.env.AIDE_DISCLOSURE_MODE?.trim();
  if (mode) return mode === "progressive";
  if (process.env.AIDE_CONTEXT_MODE === "brief") return true;
  if (process.env.AIDE_CONTEXT_MODE === "full") return false;
  return loadConfig(cwd).context?.disclosure_mode === "progressive";
}

/**
 * Initialize session state file
 */
export function initializeSession(
  sessionId: string,
  cwd: string,
): SessionState {
  const state: SessionState = {
    sessionId,
    startedAt: new Date().toISOString(),
    cwd,
    activeMode: null,
    agentCount: 0,
  };

  // Session state is kept in-memory only (returned to the caller).
  // We no longer write .aide/state/session.json — this eliminates a race
  // condition where concurrent sessions would overwrite each other's file.
  // Callers that need startedAt (e.g. getSessionCommits) receive it as a
  // parameter from the in-memory SessionState or use a fallback default.

  return state;
}

/**
 * Clean up stale state files older than 24 hours
 */
export function cleanupStaleStateFiles(cwd: string): {
  scanned: number;
  deleted: number;
} {
  const { root } = anchoredRoot(cwd);
  const stateDir = join(root, ".aide", "state");
  if (!existsSync(stateDir)) {
    return { scanned: 0, deleted: 0 };
  }

  const now = Date.now();
  const maxAge = 24 * 60 * 60 * 1000;
  let scanned = 0;
  let deleted = 0;

  try {
    const files = readdirSync(stateDir);
    for (const file of files) {
      if (file.endsWith("-state.json") || file === "session.json") {
        scanned++;
        const filePath = join(stateDir, file);
        const stats = statSync(filePath);
        const age = now - stats.mtimeMs;
        if (age > maxAge) {
          try {
            unlinkSync(filePath);
            deleted++;
          } catch {
            // Ignore
          }
        }
      }
    }
  } catch {
    // Ignore
  }

  return { scanned, deleted };
}

/**
 * Run `aide session init` — single binary invocation that:
 * 1. Deletes global state keys
 * 2. Cleans up stale agent state
 * 3. Returns memories, decisions, recent sessions
 */
export function runSessionInit(
  binary: string,
  cwd: string,
  projectName: string,
  sessionLimit: number,
  config?: AideConfig,
  preserveMode = false,
): MemoryInjection {
  const shareImport =
    config?.share?.autoImport || isTruthy(process.env.AIDE_SHARE_AUTO_IMPORT);
  return loadSessionContext(binary, cwd, projectName, sessionLimit, "init", shareImport, preserveMode)
    ?? emptyMemoryInjection();
}

export const PROJECT_BRIEF_GUIDE = [
  "## Project brief",
  "",
  "Apply decisions in scope. Expand relevant [more] rules before acting with `decision_get(topic,effective=true)`. Browse `decision_search`, `decision_list(effective=true,compact=true)` or `decision_history`.",
  "Sessions and project memories (even category decision) are historical evidence. Verify against current rules and code. Use `memory_search` or `memory_list` with compact=true, then `memory_get(id)`.",
  "CLI `./.aide/bin/aide` accepts `decision get TOPIC --effective` or `memory get ID`.",
].join("\n");

/** Refresh context without startup side effects. Keep cached context on failure. */
export function readSessionContext(
  binary: string,
  cwd: string,
  projectName: string,
  sessionLimit: number,
  loomContextHash?: string,
  alreadyInjectedPaths?: readonly string[],
  timeoutMs?: number,
  refresh?: "decisions" | "with-guidance",
): MemoryInjection | null {
  return loadSessionContext(binary, cwd, projectName, sessionLimit, "context",
    false, false, loomContextHash, alreadyInjectedPaths, timeoutMs, refresh);
}

function emptyMemoryInjection(): MemoryInjection {
  return {
    static: { global: [], project: [], decisions: [], overridingDecisions: [] },
    dynamic: { sessions: [] },
  };
}

function loadSessionContext(
  binary: string,
  cwd: string,
  projectName: string,
  sessionLimit: number,
  command: "init" | "context",
  shareImport = false,
  preserveMode = false,
  loomContextHash?: string,
  alreadyInjectedPaths?: readonly string[],
  timeoutMs = 15000,
  refresh?: "decisions" | "with-guidance",
): MemoryInjection | null {
  const result = emptyMemoryInjection();
  if (isFalsy(process.env.AIDE_MEMORY_INJECT)) {
    return result;
  }

  try {
    const args = [
      "session",
      command,
      `--project=${projectName}`,
      `--session-limit=${sessionLimit}`,
    ];

    // Go owns the mode, including global/project overrides. Preserve explicit
    // legacy opt-in for older CLIs unless the new environment setting wins.
    if (!process.env.AIDE_DISCLOSURE_MODE && process.env.AIDE_CONTEXT_MODE === "brief") args.push("--brief");
    if (refresh === "decisions") args.push("--decisions-only");
    if (refresh === "with-guidance") args.push("--refresh-decisions");
    // Add --share-import if configured or env var set
    if (shareImport) args.push("--share-import");
    if (preserveMode) args.push("--preserve-mode");
    if (loomContextHash) args.push(`--if-loom-unchanged=${loomContextHash}`);
    const input = alreadyInjectedPaths?.length
      ? JSON.stringify({ already_injected: alreadyInjectedPaths })
      : undefined;
    if (input) args.push("--harness-context-stdin");

    const output = execFileSync(binary, args, {
      cwd,
      input,
      encoding: "utf-8",
      timeout: timeoutMs,
    }).trim();

    if (!output) return null;

    const data: SessionInitResult = JSON.parse(output);
    if (data.not_modified) return null;
    for (const record of data.suppressed_guidance ?? []) {
      debug("session-context", `Loom skipped already-loaded guidance ${JSON.stringify(record.path)} (source ${JSON.stringify(record.source_id)})`);
    }

    // Surface retention pruning — a silent mass deletion (e.g. first sweep
    // after a default-TTL change) must leave a user-visible trace.
    if (data.retention_pruned) {
      const total = Object.values(data.retention_pruned).reduce(
        (a, b) => a + b,
        0,
      );
      if (total > 0) {
        const detail = Object.entries(data.retention_pruned)
          .map(([k, v]) => `${v} ${k}`)
          .join(", ");
        result.retentionNote = `Retention sweep removed ${total} records past their configured TTL (${detail}). Tune via cleanup.*_max_age.`;
      }
    }

    if (data.injection_token_budget !== undefined) {
      result.injectionTokenBudget = data.injection_token_budget;
    }
    if (isFalsy(process.env.AIDE_MEMORY_INJECT)) {
      return result;
    }

    if (data.brief) result.brief = true;
    if (data.decisions_only) result.decisionsOnly = true;
    if (data.decisions_unavailable) result.decisionsUnavailable = true;
    if (data.incomplete_decision_layers) result.incompleteDecisionLayers = data.incomplete_decision_layers;
    const renderProjectMemory = (m: SessionInitResult["project_memories"][number]) => {
      if (!data.brief || !m.id || m.loom_origin) return m.content;
      const metadata = [m.category, m.created_at?.slice(0, 10), m.id].filter(Boolean);
      return `[${metadata.join(", ")}] ${m.content}`;
    };
    result.static.global = data.global_memories.map((m) => m.content);
    result.static.project = data.project_memories.map(renderProjectMemory);
    result.static.projectOverflow = data.project_memory_overflow ?? false;
    // Split at the override threshold. Ordering within each bucket is already
    // fixed by the CLI (precedence desc, then ring, then topic), so the
    // rendered block is byte-identical across runs for an unchanged store.
    const renderDecision = (d: SessionInitResult["decisions"][number]) => {
      const rule = d.assessment ?? `${renderContextualDecision(d)}${decisionOriginSuffix(d)}`;
      return data.brief && d.expandable ? `${rule} [more]` : rule;
    };
    result.assessedDecisions = data.decisions.some((d) =>
      Boolean(d.assessment),
    );
    result.personalContext = data.personal_context;
    result.personalContextDiagnostics = data.personal_context_diagnostics;
    result.loomContextHash = data.loom_context_hash;
    result.static.overridingDecisions = data.decisions
      .filter((d) => (d.precedence ?? 0) >= DECISION_PRECEDENCE_OVERRIDE)
      .map(renderDecision);
    result.static.decisions = data.decisions
      .filter((d) => (d.precedence ?? 0) < DECISION_PRECEDENCE_OVERRIDE)
      .map(renderDecision);

    for (const sess of data.recent_sessions) {
      const timeAgo = sess.last_at ? formatTimeAgo(sess.last_at) : "";
      const header = `Session ${sess.session_id}${timeAgo ? ` (${timeAgo})` : ""}`;
      const memories = sess.memories
        .map((m) => `- [${m.category}${data.brief && m.id ? ", " + m.id : ""}] ${m.content}`)
        .join("\n");
      result.dynamic.sessions.push(`${header}:\n${memories}`);
    }

    result.estate = data.estate;

    // Codebase Map — survey modules analyzer output, already capped by the
    // Go producer. Separately kill-switchable from memory injection.
    if (
      !isFalsy(process.env.AIDE_SURVEY_INJECT) &&
      data.codebase_map &&
      data.codebase_map.length > 0
    ) {
      result.codebaseMap = data.codebase_map;
      result.codebaseMapNote = data.codebase_map_note;
    }

    const sources: InjectedSource[] = [];
    for (const d of [...data.decisions.filter((d) => (d.precedence ?? 0) >= DECISION_PRECEDENCE_OVERRIDE),
      ...data.decisions.filter((d) => (d.precedence ?? 0) < DECISION_PRECEDENCE_OVERRIDE)]) {
      sources.push({
        kind: "decision",
        scope: d.origin_kind === "personal" ? "global" : "project",
        id: d.topic,
        name: d.topic,
        ...(data.brief ? {
          revision: d.revision, applicability: d.applicability,
          origin: d.origin_kind === "parent" || d.origin_kind === "peer" || d.origin_kind === "personal"
            ? d.origin_kind : "local",
        } : {}),
        loomOrigins: d.loom_origins,
        content:
          renderDecision(d),
      });
    }
    for (const m of data.global_memories) {
      sources.push({
        kind: "memory",
        scope: "global",
        id: m.id,
        name: m.tags?.[0] ?? m.category ?? "memory",
        content: m.content,
        category: m.category,
        tags: m.tags,
        score: m.score,
      });
    }
    for (const m of data.project_memories) {
      sources.push({
        kind: "memory",
        scope: "project",
        id: m.id,
        name: m.tags?.[0] ?? m.category ?? "memory",
        content: renderProjectMemory(m),
        category: m.category,
        tags: m.tags,
        score: m.score,
        loomOrigins: m.loom_origin ? [m.loom_origin] : undefined,
        ranking: m.ranking,
      });
    }
    for (const record of result.personalContext ?? []) {
      if (record.kind === "memory") continue;
      sources.push({
        kind: record.kind,
        scope: record.scope === "project" ? "project" : "global",
        id: record.hash ?? record.source_id,
        name: record.source_id,
        content: record.content,
        loomOrigins: [{
          source_id: record.source_id,
          hash: record.hash ?? "",
          scope: record.scope ?? "personal",
          scope_id: record.scope_id,
          weight_modifier: record.weight_modifier ?? 0,
        }],
      });
    }
    for (const sess of data.recent_sessions) {
      for (const m of sess.memories) {
        sources.push({
          kind: "session_memory",
          scope: "session",
          id: data.brief && m.id ? m.id : `${sess.session_id}:${m.content.slice(0, 32)}`,
          name: m.category || "session",
          content: m.content,
          category: m.category,
          sessionId: sess.session_id,
        });
      }
    }
    for (const mod of result.codebaseMap ?? []) {
      sources.push({
        kind: "module",
        scope: "project",
        id: `module:${mod.name}`,
        name: mod.name,
        content: `${mod.name} — ${mod.size} files, hub: ${mod.hub}`,
      });
    }
    result.sources = sources;
    return result;
  } catch {
    // Older binaries lack the read-only command. Never fall back to init.
    return null;
  }
}

/**
 * Provenance suffix for a non-local decision: parent decisions cascade
 * from the anchor chain (override locally), peer decisions come from a
 * read-only subscription layer (promote with `aide decision adopt`).
 */
function decisionOriginSuffix(
  d: SessionInitResult["decisions"][number],
): string {
  if (!d.origin_name) return "";
  if (d.origin_kind === "peer") {
    return ` — from peer **${d.origin_name}** (read-only; adopt with \`aide decision adopt ${d.topic} --from=${d.origin_name}\`)`;
  }
  return ` — inherited from parent **${d.origin_name}** (override with a local \`decision set ${d.topic}\`)`;
}

export function formatTimeAgo(isoTimestamp: string): string {
  try {
    const dt = new Date(isoTimestamp);
    const now = new Date();
    const seconds = (now.getTime() - dt.getTime()) / 1000;
    const minutes = seconds / 60;
    const hours = seconds / 3600;
    const days = seconds / 86400;

    if (minutes < 60) return `${Math.floor(minutes)}m ago`;
    if (hours < 24) return `${Math.floor(hours)}h ago`;
    if (days < 7) return `${Math.floor(days)}d ago`;

    const month = dt.toLocaleString("en", { month: "short" });
    return `${dt.getDate()} ${month}`;
  } catch {
    return "";
  }
}

export function formatLoomGuidance(records: NonNullable<MemoryInjection["personalContext"]>): string {
  const lines = ["## Guidance and References", ""];
  for (const record of records) {
    lines.push(
      `### ${record.kind} (${[record.source_id, record.scope, record.scope_id, applicabilityLabel(record.applicability)].filter(Boolean).join(", ")})`,
      "",
      record.content,
      "",
    );
  }
  return lines.join("\n");
}

/**
 * Build welcome context with proper memory injection
 */
export function buildWelcomeContext(
  state: SessionState,
  memories: MemoryInjection,
  notices: StartupNotices = {},
): string {
  const lines = ["<aide-context>", ""];

  if (notices.error) {
    lines.push("## Setup Issue");
    lines.push("");
    lines.push(notices.error);
    lines.push("");
  }

  if (notices.warning) {
    lines.push("## Update Available");
    lines.push("");
    lines.push(notices.warning);
    lines.push("");
  }

  if (notices.info && notices.info.length > 0) {
    lines.push("## Startup");
    lines.push("");
    for (const info of notices.info) {
      lines.push(`- ${info}`);
    }
    lines.push("");
  }

  lines.push("## Session");
  lines.push("");
  lines.push(`ID: ${state.sessionId.slice(0, 8)}`);
  lines.push(`Project: ${getProjectName(state.cwd)}`);
  lines.push("");

  if (memories.brief) {
    lines.push(PROJECT_BRIEF_GUIDE);
    // Put project-specific bearings before potentially long rule sets. In
    // OpenCode these are the stable startup snapshot, never a moving prefix.
    if (memories.codebaseMap?.length) {
      const asOf = memories.codebaseMapNote ? ` (${memories.codebaseMapNote})` : "";
      lines.push("", `Module hubs${asOf}. Browse with \`survey_list\` (kind=module).`);
      for (const mod of memories.codebaseMap) {
        lines.push(`- **${mod.name}** — ${mod.size} files, hub: ${mod.hub}`);
      }
    }
    for (const session of memories.dynamic.sessions) {
      lines.push("", `Previous work · ${session}`);
    }
    lines.push(
      "",
      "Use `code_search` for definitions, `code_references` for callers, `code_symbols` or `code_outline` for structure. Read known bodies via `code_read_symbol` in batches or bounded reads. Search text for literals/imports. Verify against current source, reuse reads and follow selectors for gaps. Empty or stale results can miss matches.",
    );
  } else {
    lines.push("## Binary Path");
    lines.push("");
    lines.push(
      "The aide CLI is at `.aide/bin/aide`. When running aide commands in Bash:",
    );
    lines.push("- Use full path: `./.aide/bin/aide <command>`");
    lines.push(
      '- Or add to PATH: `export PATH="$PWD/.aide/bin:$PATH" && aide <command>`',
    );
    lines.push("");
    lines.push(
      "When planning work that may be governed by project decisions, start with `./.aide/bin/aide decision context` to see the effective local and inherited rules.",
    );
    lines.push("");
    lines.push("## Code Retrieval");
    lines.push("");
    lines.push(
      "For code tasks, discover aide's code tools when available: `code_search` for definitions by name/signature; `code_references` for callers and impact candidates; `code_symbols` or `code_outline` when file structure is unknown. With known files and symbols, go straight to bodies via `code_read_symbol` (batch related symbols) or bounded reads.",
    );
    lines.push(
      "Use text search for literals/imports and direct reads for small files or when most contents matter. Follow returned read selectors for missing source; do not repeat discovery for a location already identified. Reuse sufficient current source evidence; avoid fetching unchanged bodies through both symbol and direct reads without a specific gap. Read again when needed for missing context or post-edit verification. Verify discovery candidates against current source; a current symbol-body read can supply that evidence. Empty or stale results are not proof of absence.",
    );
  }
  lines.push("");

  if (
    memories.static.decisions.length ||
    memories.static.overridingDecisions?.length
  ) {
    lines.push(DECISION_APPLICABILITY_GUIDANCE, "");
  }
  const overriding = memories.static.overridingDecisions ?? [];
  if (overriding.length > 0) {
    lines.push("## Overriding Decisions");
    lines.push("");
    lines.push(
      memories.assessedDecisions
        ? "Project rules in this section take precedence within their stated applicability. Personal defaults retain the scope stated for each default."
        : "Within their stated applicability, these decisions take precedence over ordinary decisions and general best practice:",
    );
    lines.push("");
    for (const decision of overriding) {
      lines.push(`- ${decision}`);
    }
    lines.push("");
  }

  if (memories.static.decisions.length > 0) {
    lines.push(
      memories.assessedDecisions ? "## Decisions" : "## Project Decisions",
    );
    lines.push("");
    lines.push(
      memories.assessedDecisions
        ? "Apply each decision within its stated scope and precedence."
        : "Architectural decisions for this project. Follow these:",
    );
    lines.push("");
    for (const decision of memories.static.decisions) {
      lines.push(`- ${decision}`);
    }
    lines.push("");
  }

  if (memories.static.global.length > 0) {
    lines.push("## Preferences (Global)");
    lines.push("");
    lines.push("User preferences that apply across all projects:");
    lines.push("");
    for (const mem of memories.static.global) {
      lines.push(`- ${mem}`);
    }
    lines.push("");
  }

  if (memories.static.project.length > 0) {
    lines.push("## Project Context");
    lines.push("");
    lines.push(memories.brief ? "Selected project memories (historical evidence)" : "Memories relevant to this project:");
    lines.push("");
    for (const mem of memories.static.project) {
      lines.push(`- ${mem}`);
    }
    if (memories.static.projectOverflow) {
      lines.push("");
      lines.push(
        "_More project memories exist. Use `memory_search` to find specific context._",
      );
    }
    lines.push("");
  }

  if (memories.personalContext?.length) {
    lines.push(formatLoomGuidance(memories.personalContext));
  }

  if (!memories.brief && memories.dynamic.sessions.length > 0) {
    lines.push("## Recent Sessions");
    lines.push("");
    for (const session of memories.dynamic.sessions) {
      const sessionLines = session.split("\n");
      lines.push(`### ${sessionLines[0]}`);
      if (sessionLines.length > 1) {
        lines.push("");
        lines.push(...sessionLines.slice(1));
      }
      lines.push("");
    }
  }

  if (!memories.brief && memories.codebaseMap && memories.codebaseMap.length > 0) {
    const note = memories.codebaseMapNote
      ? ` (${memories.codebaseMapNote})`
      : "";
    lines.push(`## Codebase Map${note}`);
    lines.push("");
    lines.push(
      "Structural modules discovered by clustering the import graph — what belongs together, not just where files live. Query details via the survey MCP tools (survey_list kind=module).",
    );
    lines.push("");
    for (const mod of memories.codebaseMap) {
      lines.push(`- **${mod.name}** — ${mod.size} files, hub: ${mod.hub}`);
    }
    lines.push("");
  }

  const estate = memories.estate;
  if (
    estate &&
    ((estate.parents?.length ?? 0) > 0 || (estate.subprojects?.length ?? 0) > 0)
  ) {
    lines.push("## Estate");
    lines.push("");
    lines.push(
      "Related project scopes. Each has its OWN aide store: memories and state never cross between them, and writes stay local unless routed with --store. Parent DECISIONS cascade into this context (labeled 'inherited from parent') until overridden locally.",
    );
    lines.push("");
    for (const p of estate.parents ?? []) {
      lines.push(
        `- parent: **${p.name ?? p.path}** at ${p.path} (${p.evidence ?? "parent"}${p.has_store ? ", has own store" : ""})`,
      );
    }
    for (const c of estate.subprojects ?? []) {
      lines.push(
        `- child: **${c.name ?? c.path}** at ./${c.path} (${c.evidence ?? "subproject"}${c.has_store ? ", has own store" : ""}) — its files belong to its own project`,
      );
    }
    lines.push("");
  }

  if (memories.retentionNote) {
    lines.push(`> ${memories.retentionNote}`);
    lines.push("");
  }

  if (memories.brief) {
    lines.push("Modes include autopilot (autonomous), swarm (parallel) and plan (interview).");
  } else {
    lines.push("## Available Modes");
    lines.push("");
    lines.push("- **autopilot**: Full autonomous execution");
    lines.push("- **swarm**: Parallel agents with shared memory");
    lines.push("- **plan**: Planning interview workflow");
  }
  lines.push("");
  lines.push("</aide-context>");

  return lines.join("\n");
}
