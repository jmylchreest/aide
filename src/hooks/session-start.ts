#!/usr/bin/env bun
/**
 * Session Start Hook (SessionStart)
 *
 * Initializes aide state and configuration on session start.
 * - Creates .aide directories if needed
 * - Loads config files
 * - Removes legacy AIDE-managed HUD wrapper files if present
 * - Runs `aide session init` (single binary call for state reset, cleanup, memory fetch)
 *
 * Debug logging: Set AIDE_DEBUG=1 to enable startup tracing
 * Logs written to: .aide/_logs/startup.log
 */

import {
  existsSync,
  readFileSync,
  unlinkSync,
} from "fs";
import { join, dirname } from "path";
import { fileURLToPath } from "url";
import { homedir } from "os";
import { Logger, debug, setDebugCwd } from "../lib/logger.js";
import { updateHookContextWindow } from "../core/hook-context.js";
import {
  readStdin,
  detectPlatform,
  isTruthy,
  emitHookResult,
  installHookSafetyNet,
} from "../lib/hook-utils.js";
import {
  findAideBinary,
  ensureAideBinary,
} from "../lib/aide-downloader.js";
import { findProjectRoot } from "../lib/project-root.js";
import {
  resolveAnchorViaBinary,
  setSessionContext,
  writeSessionAnchor,
} from "../lib/anchor.js";
import {
  injectionBatchEvent,
  loomProvenance,
  loomPreviewPrivate,
  recordObserveEventsBatch,
  type ObserveBatchEvent,
} from "../core/read-tracking.js";
import { buildResumeContext } from "../core/session-resume-logic.js";
import {
  ensureDirectories as coreEnsureDirectories,
  loadConfig as coreLoadConfig,
  loadGlobalConfig as coreLoadGlobalConfig,
  initializeSession as coreInitializeSession,
  cleanupStaleStateFiles as coreCleanupStaleStateFiles,
  getProjectName,
  runSessionInit as coreRunSessionInit,
  buildWelcomeContext as coreBuildWelcomeContext,
  formatTimeAgo,
} from "../core/session-init.js";
import { claudeInstructions, isFileGuidance } from "./claude-instructions.js";
import { HookDisclosure } from "../core/hook-disclosure.js";
import { contextFetchFailureEvent } from "../core/context-fetch.js";
import { bytes, joinContext, remainingBytes } from "../core/context-budget.js";
import { syncMcpServers } from "../core/mcp-sync.js";
import type {
  AideConfig,
  SessionState,
  SessionInitResult,
  MemoryInjection,
  StartupNotices,
} from "../core/types.js";

const SOURCE = "session-start";
debug(SOURCE, `Hook started (AIDE_DEBUG=${process.env.AIDE_DEBUG || "unset"})`);

interface HookInput {
  hook_event_name: string;
  session_id: string;
  agent_id?: string;
  cwd: string;
  transcript_path?: string;
  permission_mode?: string;
  /** How the session began: startup | resume | clear | compact */
  source?: string;
}

interface HookOutput {
  continue: boolean;
  suppressOutput?: boolean;
  hookSpecificOutput?: {
    hookEventName: string;
    additionalContext?: string;
  };
}

interface BinaryCheckResult {
  binary: string | null;
  error: string | null;
  warning: string | null;
  downloaded: boolean;
}

/**
 * Check for aide binary with logging, version checking, and auto-download
 */
async function checkAideBinary(
  cwd: string,
  log: Logger,
): Promise<BinaryCheckResult> {
  log.start("checkAideBinary");

  const result = await ensureAideBinary(cwd);

  if (result.binary) {
    if (result.downloaded) {
      log.info(`aide binary downloaded successfully to ${result.binary}`);
    }
    if (result.warning) {
      log.info("aide update available");
    }
    log.end("checkAideBinary", {
      found: true,
      path: result.binary,
      downloaded: result.downloaded,
      hasWarning: !!result.warning,
    });
    return result;
  }

  log.warn("aide binary not found and download failed");
  log.end("checkAideBinary", { found: false });

  return result;
}

const LEGACY_WRAPPER_VERSION_RE = /aide-wrapper-version:\s*(\d+)/;
const LEGACY_WRAPPER_MANAGED_RE = /aide-hud-wrapper\.ts - Installed to/;

/**
 * Remove legacy AIDE-managed HUD wrapper and pointer files from ~/.claude/bin.
 * User-owned files at aide-hud.ts without an AIDE marker are left untouched.
 */
function removeLegacyHudFiles(log: Logger): void {
  log.start("removeLegacyHudFiles");
  const claudeBinDir = join(homedir(), ".claude", "bin");
  const pointerPath = join(claudeBinDir, "aide-hud.path");
  const wrapperPath = join(claudeBinDir, "aide-hud.ts");

  try {
    if (existsSync(pointerPath)) {
      unlinkSync(pointerPath);
      log.info(`Removed legacy HUD pointer ${pointerPath}`);
    }
  } catch (err) {
    log.warn("Failed to remove legacy HUD pointer", err);
  }

  try {
    if (existsSync(wrapperPath)) {
      const content = readFileSync(wrapperPath, "utf-8");
      if (
        LEGACY_WRAPPER_VERSION_RE.test(content) ||
        LEGACY_WRAPPER_MANAGED_RE.test(content)
      ) {
        unlinkSync(wrapperPath);
        log.info(`Removed legacy AIDE-managed HUD wrapper ${wrapperPath}`);
      } else {
        log.debug("Leaving unrecognized file at aide-hud.ts untouched");
      }
    }
  } catch (err) {
    log.warn("Failed to remove legacy HUD wrapper", err);
  }

  log.end("removeLegacyHudFiles", { success: true });
}

/**
 * Ensure all .aide directories exist — delegates to core
 */
function ensureDirectories(cwd: string, log: Logger): void {
  log.start("ensureDirectories");
  const { created, existed } = coreEnsureDirectories(cwd);
  log.end("ensureDirectories", { created, existed });
}

/**
 * Load or create config file — delegates to core
 */
function loadConfig(cwd: string, log: Logger): AideConfig {
  log.start("loadConfig");
  const config = coreLoadConfig(cwd);
  log.end("loadConfig");
  return config;
}

/**
 * Clean up stale state files — delegates to core
 */
function cleanupStaleStateFiles(cwd: string, log: Logger): void {
  log.start("cleanupStaleStateFiles");
  const { scanned, deleted } = coreCleanupStaleStateFiles(cwd);
  log.end("cleanupStaleStateFiles", { scanned, deleted });
}

/**
 * Initialize session state — delegates to core
 */
function initializeSession(
  sessionId: string,
  cwd: string,
  log: Logger,
): SessionState {
  log.start("initializeSession");
  const state = coreInitializeSession(sessionId, cwd);
  log.end("initializeSession", { sessionId: sessionId.slice(0, 8) });
  return state;
}

// getProjectName, runSessionInit, formatTimeAgo, buildWelcomeContext
// are now imported from ../core/session-init.js above.
// The runSessionInit wrapper below adds logging around the core function.

/**
 * Run session init with logging — wraps core function
 */
function runSessionInit(
  ctx: StartupContext,
  projectName: string,
  sessionLimit: number,
  config?: AideConfig,
): MemoryInjection {
  const { cwd, launchedCwd, log } = ctx;
  log.start("sessionInit");

  const binary = findAideBinary(cwd);
  if (!binary) {
    log.debug("aide binary not found, skipping session init");
    log.end("sessionInit", { skipped: true, reason: "no-binary" });
    return {
      static: {
        global: [],
        project: [],
        decisions: [],
        overridingDecisions: [],
      },
      dynamic: { sessions: [] },
    };
  }

  const result = coreRunSessionInit(
    binary,
    launchedCwd,
    projectName,
    sessionLimit,
    config,
  );

  for (const diagnostic of result.personalContextDiagnostics ?? []) debugLog(diagnostic);
  log.end("sessionInit", {
    ...(result.fetchFailure && { fetchFailure: result.fetchFailure.reason }),
    globalCount: result.static.global.length,
    projectCount: result.static.project.length,
    decisionCount: result.static.decisions.length,
    sessionCount: result.dynamic.sessions.length,
  });

  return result;
}

/**
 * Build welcome context — wraps core function
 */
function buildWelcomeContext(
  state: SessionState,
  memories: MemoryInjection,
  notices: StartupNotices = {},
): string {
  return coreBuildWelcomeContext(state, memories, notices);
}

// Debug helper - writes to debug.log (not stderr)
function debugLog(msg: string): void {
  debug(SOURCE, msg);
}

// Global error handlers to prevent hook crashes without JSON output
installHookSafetyNet(SOURCE);

interface StartupContext {
  epoch?: string;
  data: HookInput;
  launchedCwd: string;
  cwd: string;
  sessionId: string;
  tsRealRoot: string;
  hookStart: number;
  log: Logger;
}

function prepareSessionFiles(ctx: StartupContext) {
  const { cwd, log, hookStart } = ctx;
  // Initialize directories (FS only, fast)
  debugLog("ensureDirectories starting...");
  ensureDirectories(cwd, log);
  debugLog(`ensureDirectories complete (${Date.now() - hookStart}ms)`);

  // Clean up legacy AIDE-managed HUD wrapper files if present (FS only, fast)
  debugLog("removeLegacyHudFiles starting...");
  removeLegacyHudFiles(log);
  debugLog(`removeLegacyHudFiles complete (${Date.now() - hookStart}ms)`);
}

function syncSessionMcp(ctx: StartupContext) {
  const { cwd, log, hookStart } = ctx;
  // Sync MCP server configs across assistants (FS only, fast).
  // Opt-in via AIDE_MCP_SYNC=1 (defaults to disabled).
  if (isTruthy(process.env.AIDE_MCP_SYNC)) {
    debugLog("mcpSync starting...");
    log.start("mcpSync");
    try {
      const mcpResult = syncMcpServers(detectPlatform(), cwd);
      const totalImported =
        mcpResult.user.imported + mcpResult.project.imported;
      const totalWritten =
        mcpResult.user.serversWritten + mcpResult.project.serversWritten;
      const totalSkipped = mcpResult.user.skipped + mcpResult.project.skipped;
      log.end("mcpSync", {
        userServers: mcpResult.user.serversWritten,
        projectServers: mcpResult.project.serversWritten,
        imported: totalImported,
        skipped: totalSkipped,
      });
      if (totalImported > 0) {
        debugLog(
          `mcp-sync: imported ${totalImported} server(s), ${totalWritten} total`,
        );
      }
    } catch (err) {
      log.warn("MCP sync failed (non-fatal)", err);
      log.end("mcpSync", { success: false, error: String(err) });
    }
    debugLog(`mcpSync complete (${Date.now() - hookStart}ms)`);
  } else {
    debugLog("mcpSync disabled (opt-in via AIDE_MCP_SYNC=1)");
    log.info("MCP sync disabled (set AIDE_MCP_SYNC=1 to enable)");
  }
}

function persistSessionAnchor(
  ctx: StartupContext,
  resolvedBinary: string | null,
) {
  const { cwd, launchedCwd, sessionId, tsRealRoot, data, hookStart, log } = ctx;
  // Persist the session anchor — the cache anchor-aware consumers read
  // instead of re-deriving the root. Best-effort: readers fall back to
  // shelling out, then to the TS walk.
  if (resolvedBinary && sessionId !== "unknown") {
    const source = data.source;
    const window = updateHookContextWindow(
      resolvedBinary,
      cwd,
      detectPlatform(),
      data,
      source === "startup" ||
        source === "compact" ||
        source === "clear" ||
        source === "resume"
        ? source
        : "unknown",
    );
    ctx.epoch = window?.id;
    debugLog("anchor resolve/persist starting...");
    try {
      const anchor = resolveAnchorViaBinary(resolvedBinary, launchedCwd);
      if (anchor) {
        writeSessionAnchor(sessionId, launchedCwd, anchor);
        // Go-vs-TS disagreement is the misanchoring class the anchor
        // exists to catch. Both sides compare symlink-resolved spellings so
        // path aliases don't false-warn; tsRealRoot comes from the same
        // findProjectRoot call that produced cwd, so the two cannot drift.
        if (anchor.realRoot !== tsRealRoot) {
          log.warn(
            `anchor mismatch: binary resolved ${anchor.root}, TS walk resolved ${cwd}`,
          );
        }
        debugLog(
          `anchor persisted: root=${anchor.root} chain=${anchor.chain.length} (${Date.now() - hookStart}ms)`,
        );
      }
    } catch (err) {
      log.warn("anchor persist failed (non-fatal)", err);
    }
  }
}

function initializeSessionContext(ctx: StartupContext) {
  const { cwd, sessionId, data, log, hookStart } = ctx;
  // Load config (FS only, fast)
  debugLog("loadConfig starting...");
  const config = loadConfig(cwd, log);
  debugLog(`loadConfig complete (${Date.now() - hookStart}ms)`);

  // Cleanup stale state files on disk (FS only, fast)
  debugLog("cleanupStaleStateFiles starting...");
  cleanupStaleStateFiles(cwd, log);
  debugLog(`cleanupStaleStateFiles complete (${Date.now() - hookStart}ms)`);

  // Initialize session state file (FS only, fast)
  debugLog("initializeSession starting...");
  const state = initializeSession(sessionId, cwd, log);
  debugLog(`initializeSession complete (${Date.now() - hookStart}ms)`);

  // Reset state, clean up agents and fetch memories in one binary call.
  const projectName = getProjectName(cwd);
  debugLog("sessionInit starting...");
  const memories = runSessionInit(ctx, projectName, 2, config);
  debugLog(`sessionInit complete (${Date.now() - hookStart}ms)`);

  if (detectPlatform() === "claude-code" && !data.agent_id) {
    try {
      const instructions = claudeInstructions(data);
      if (data.source === "clear" || data.source === "resume") instructions?.reset();
      if (instructions) {
        // InstructionsLoaded is asynchronous. The prompt hook can use evidence
        // that arrives after startup, while startup still emits decisions and memories.
        const deferred = new Set(memories.personalContext?.filter(isFileGuidance).map((record) => record.hash));
        memories.personalContext = memories.personalContext?.filter((record) => !isFileGuidance(record));
        memories.sources = memories.sources?.filter((source) =>
          (source.kind !== "guidance" && source.kind !== "reference") || !deferred.has(source.id),
        );
      }
    } catch (error) {
      debugLog(`Claude instruction evidence unavailable: ${error}`);
    }
  }

  return { state, memories };
}

function welcomeSessionContext(
  ctx: StartupContext,
  state: SessionState,
  memories: MemoryInjection,
  binaryResult: BinaryCheckResult,
) {
  const { log, hookStart } = ctx;
  const {
    error: binaryError,
    warning: binaryWarning,
    downloaded: binaryDownloaded,
  } = binaryResult;
  // Build startup notices
  const notices: StartupNotices = {
    error: binaryError,
    warning: binaryWarning,
    info: [],
  };
  if (binaryDownloaded) {
    notices.info!.push("aide binary downloaded");
  }

  // Log notices via debug (avoids stderr which Claude Code interprets as error)
  if (notices.error) {
    debugLog(`NOTICE ERROR: ${notices.error}`);
  }
  if (notices.warning) {
    debugLog(`NOTICE WARNING: ${notices.warning}`);
  }
  for (const info of notices.info || []) {
    debugLog(`NOTICE INFO: ${info}`);
  }

  // Build welcome context with injected memories
  debugLog("buildWelcomeContext starting...");
  log.start("buildWelcomeContext");
  const context = buildWelcomeContext(state, memories, notices);
  log.end("buildWelcomeContext");
  debugLog(`buildWelcomeContext complete (${Date.now() - hookStart}ms)`);

  return context;
}

function resumeSessionContext(ctx: StartupContext, context: string, limit: number) {
  const { cwd, sessionId, data, log } = ctx;
  // On resume/compact, re-inject the last session checkpoint so the agent
  // rebuilds working context instead of relearning it (MiMo-style context
  // reconstruction, done at the SessionStart boundary).
  // Observe events for the checkpoint, the lifecycle marker, and every
  // injected source accumulate here and ship as ONE batched spawn — the
  // per-source spawns used to dominate startup time.
  const observeBatch: ObserveBatchEvent[] = [];
  log.start("resumeCheckpoint");
  try {
    const resumeBinary = findAideBinary(cwd);
    if (resumeBinary) {
      const resume = buildResumeContext(
        resumeBinary,
        cwd,
        sessionId,
        data.source,
      );
      if (resume && bytes(resume) <= remainingBytes(limit, context)) {
        context = joinContext(context, resume);
        debugLog(`Injected resume checkpoint (source=${data.source})`);
        observeBatch.push(
          injectionBatchEvent({
            source: "resume-checkpoint",
            delivery: { channel: "startup", reason: "resume-checkpoint", outcome: "emitted" },
            subtype: "session_memory",
            content: resume,
            sessionId,
            attrs: { trigger: data.source || "resume" },
          }),
        );
      }
    }
  } catch (err) {
    debugLog(`Resume checkpoint injection failed (non-fatal): ${err}`);
  }
  log.end("resumeCheckpoint");

  return { context, observeBatch };
}

function observeSessionStart(
  ctx: StartupContext,
  context: string,
  start: ReturnType<HookDisclosure["start"]>,
  observeBatch: ObserveBatchEvent[],
) {
  const { cwd, sessionId, data, log } = ctx;
  log.start("observeEvents");
  try {
    const binary = findAideBinary(cwd);
    if (binary) {
      // Lifecycle trigger so SessionStart is traceable in the dashboard,
      // symmetric with subagent-start/stop. Fires regardless of whether
      // any memories were injected.
      observeBatch.push({
        kind: "session",
        name: "session-start",
        category: "lifecycle",
        subtype: data.source || "startup",
        session: sessionId,
        attrs: {
          context_epoch: start.epoch,
          emitted_bytes: String(bytes(context)),
          deferred_count: String(start.deferredCount),
          ...(Number.isFinite(start.limit) && { budget_bytes: String(start.limit) }),
        },
      });
    }
    if (binary && start.welcome.fetchFailure) {
      observeBatch.push(contextFetchFailureEvent(start.welcome.fetchFailure, sessionId, "startup"));
    }
    if (binary && context && start.sources) {
      for (const [index, src] of start.sources.entries()) {
        const recordId = start.sourceIds?.get(src);
        const provenance = loomProvenance(src, index);
        const redactPreview = loomPreviewPrivate(src);
        const attrs: Record<string, string> = { scope: src.scope, context_epoch: start.epoch };
        if (src.category) attrs.category = src.category;
        if (!redactPreview && src.tags && src.tags.length > 0) attrs.tags = src.tags.join(",");
        if (src.sessionId) attrs.source_session_id = src.sessionId;
        if (typeof src.score === "number") {
          attrs.score_at_injection = src.score.toFixed(2);
        }

        observeBatch.push(
          injectionBatchEvent({
            source: SOURCE,
            delivery: {
              channel: "startup", reason: SOURCE, outcome: "emitted",
              ...(recordId && { recordIds: [recordId] }),
            },
            subtype: src.kind,
            name: redactPreview ? src.id : src.name,
            redactPreview,
            content: src.content,
            sessionId,
            attrs: { ...attrs, source_id: src.id, ...(provenance ? { loom_provenance: JSON.stringify([provenance]) } : {}) },
          }),
        );
      }
    }
    if (binary) {
      recordObserveEventsBatch(binary, cwd, observeBatch);
    }
  } catch {
    // Non-fatal — don't break session start for telemetry
  }
  log.end("observeEvents", { events: observeBatch.length });
}

async function main(): Promise<void> {
  let log: Logger | null = null;
  const hookStart = Date.now();

  debugLog(`Hook started at ${new Date().toISOString()}`);

  try {
    debugLog("Reading stdin...");
    const input = await readStdin();
    debugLog(`Stdin read complete (${Date.now() - hookStart}ms)`);

    if (!input.trim()) {
      debugLog("Empty input, exiting");
      emitHookResult();
      return;
    }

    const data: HookInput = JSON.parse(input);
    const launchedCwd = data.cwd || process.cwd();
    const sessionId = data.session_id || "unknown";
    // Recorded up front, but the anchor is only written further down — until
    // then anchoredRoot falls back to the walk, so early callers behave as
    // before and later ones (loadConfig, state cleanup) get the anchor.
    setSessionContext(sessionId);

    // Resolve the project root so we never plant a sibling .aide/ in a
    // subdirectory of a git repo. Mirrors the Go binary's findProjectRoot().
    const {
      root: resolvedRoot,
      realRoot: tsRealRoot,
      hasMarker,
    } = findProjectRoot(launchedCwd);
    if (!hasMarker) {
      const requireGit = coreLoadGlobalConfig().requireGit ?? true;
      if (requireGit) {
        process.stderr.write(
          `[aide] No .git/ or .aide/ found walking up from ${launchedCwd}. ` +
            `Set \`requireGit\`: false in ~/.aide/config/aide.json to allow ` +
            `init in arbitrary directories. Skipping AIDE bootstrap.\n`,
        );
        emitHookResult();
        return;
      }
      process.stderr.write(
        `[aide] No project root found, falling back to ${launchedCwd} (requireGit=false).\n`,
      );
    }
    const cwd = hasMarker ? resolvedRoot : launchedCwd;

    // Switch debug logging to project-local logs
    setDebugCwd(cwd);

    debugLog(
      `Parsed input: cwd=${cwd}, launchedCwd=${launchedCwd}, sessionId=${sessionId.slice(0, 8)}`,
    );

    // Initialize logger
    log = new Logger("session-start", cwd);
    log.info(`Session starting: ${sessionId.slice(0, 8)}`);
    log.start("total");

    debugLog(`Logger initialized, enabled=${log.isEnabled()}`);

    const ctx: StartupContext = {
      data,
      launchedCwd,
      cwd,
      sessionId,
      tsRealRoot,
      hookStart,
      log,
    };
    prepareSessionFiles(ctx);

    syncSessionMcp(ctx);

    // Check that aide binary is available (auto-downloads if missing/outdated)
    debugLog("checkAideBinary starting...");
    const binaryResult = await checkAideBinary(cwd, log);
    const { binary: resolvedBinary, downloaded: binaryDownloaded } =
      binaryResult;

    persistSessionAnchor(ctx, resolvedBinary);

    if (binaryDownloaded) {
      debugLog(`aide binary was downloaded`);
    }
    debugLog(`checkAideBinary complete (${Date.now() - hookStart}ms)`);

    const { state, memories } = initializeSessionContext(ctx);

    const delivery = new HookDisclosure(cwd, detectPlatform(), sessionId, data.agent_id, launchedCwd);
    const start = delivery.start(memories, ctx.epoch, (welcome) =>
      welcomeSessionContext(ctx, state, welcome, binaryResult));
    const { context, observeBatch } = resumeSessionContext(ctx, joinContext(start.prefix, start.text), start.limit);

    log.end("total");
    log.info("Session start complete");
    debugLog(`Flushing logs to ${log.getLogFile()}...`);
    log.flush();
    debugLog(`Hook complete (${Date.now() - hookStart}ms total)`);

    const output: HookOutput = {
      continue: true,
      ...(process.env.AIDE_DEBUG ? {} : { suppressOutput: true }),
      hookSpecificOutput: {
        hookEventName: "SessionStart",
        additionalContext: context,
      },
    };

    if (emitHookResult(output) === false) return;
    start.acknowledge();
    observeSessionStart(ctx, context, start, observeBatch);
  } catch (error) {
    debugLog(`ERROR: ${error}`);
    // Log error if logger is available
    if (log) {
      log.error("Session start failed", error);
      log.flush();
    }
    // On error, allow continuation without context
    emitHookResult();
  }
}

main();
