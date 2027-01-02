/**
 * Shared utilities for Claude Code and Codex CLI hooks.
 *
 * readStdin() is the only unique implementation here. All other functions
 * are convenience wrappers around src/core/aide-client.ts that resolve the
 * binary from AIDE_PLUGIN_ROOT / CLAUDE_PLUGIN_ROOT automatically.
 */

import {
  findAideBinary as clientFindBinary,
  runAide as clientRunAide,
  setState,
  getState,
  deleteState,
  clearAgentState as clientClearAgentState,
  sanitizeForLog,
  shellEscape,
} from "../core/aide-client.js";
import { debug } from "./logger.js";
import { anchoredRoot, readSessionAnchor } from "./anchor.js";
import { startHookBudget } from "./hook-budget.js";

export { sanitizeForLog, shellEscape };

/**
 * A hook's JSON result object (printed to stdout for the harness). Typed as
 * `object` rather than `Record<string, unknown>` so callers can pass their own
 * named result interfaces (interfaces lack the implicit index signature
 * `Record` requires).
 */
export type HookResult = object;

/**
 * Serialise and print a hook result as exactly one JSON line on stdout, with a
 * raw-string fallback if serialisation itself throws. Defaults to
 * `{continue:true}` — the fail-open result a hook emits when it has nothing
 * specific to say. Callers needing a different shape (e.g. `{}` or a permission
 * decision) pass it explicitly: the output decision stays with the caller, this
 * helper only guarantees a single, always-valid line.
 */
export function emitHookResult(result: HookResult = { continue: true }): boolean {
  try {
    console.log(JSON.stringify(result));
    return true;
  } catch {
    console.log('{"continue":true}');
    return false;
  }
}

/**
 * Register process-level last-resort handlers so an uncaught error or rejection
 * still emits a valid hook result (fail-open) instead of crashing with no
 * output. `fallback` is the result emitted on crash (default `{continue:true}`).
 * Replaces the identical uncaughtException/unhandledRejection block that was
 * copy-pasted across every hook.
 */
export function installHookSafetyNet(
  source: string,
  fallback: HookResult = { continue: true },
): void {
  startHookBudget(source);
  process.on("uncaughtException", (err) => {
    debug(source, `UNCAUGHT EXCEPTION: ${err}`);
    emitHookResult(fallback);
    process.exit(0);
  });
  process.on("unhandledRejection", (reason) => {
    debug(source, `UNHANDLED REJECTION: ${reason}`);
    emitHookResult(fallback);
    process.exit(0);
  });
}

/** Maximum stdin payload size: 50 MiB. Prevents unbounded memory allocation. */
const MAX_STDIN_BYTES = 50 * 1024 * 1024;

/**
 * Read JSON input from stdin (used by all hooks).
 * Rejects payloads exceeding MAX_STDIN_BYTES.
 */
export async function readStdin(): Promise<string> {
  const chunks: Buffer[] = [];
  let totalBytes = 0;
  for await (const chunk of process.stdin) {
    totalBytes += chunk.length;
    if (totalBytes > MAX_STDIN_BYTES) {
      throw new Error(
        `stdin payload exceeds ${MAX_STDIN_BYTES} bytes, rejecting`,
      );
    }
    chunks.push(chunk);
  }
  return Buffer.concat(chunks).toString("utf-8");
}

/**
 * Normalize hook input JSON from different platforms (Claude Code, Codex CLI).
 *
 * Both platforms use command-type hooks with JSON stdin, but field names may
 * differ between versions. This function maps known alternative names to the
 * canonical snake_case format used by aide hook scripts.
 *
 * Returns the normalized JSON string (or the original if no changes needed).
 */
export function normalizeHookInput(raw: string): string {
  return prepareHookInput(raw).input;
}

/** Extract routing information during normalization, even for large tool results. */
export function prepareHookInput(raw: string): { input: string; toolName?: string } {
  try {
    const data = JSON.parse(raw) as Record<string, unknown>;

    // Map known alternative field names → canonical snake_case. The cwd
    // aliases matter for anchoring: a harness renaming its cwd field must
    // degrade to the process-cwd fallback, never silently re-root hooks.
    const aliases: Record<string, string> = {
      hookEventName: "hook_event_name",
      sessionId: "session_id",
      toolName: "tool_name",
      agentId: "agent_id",
      agentName: "agent_name",
      toolInput: "tool_input",
      permissionMode: "permission_mode",
      workingDirectory: "cwd",
      working_directory: "cwd",
      workingDir: "cwd",
    };

    let changed = false;
    for (const [alt, canonical] of Object.entries(aliases)) {
      if (alt in data && !(canonical in data)) {
        data[canonical] = data[alt];
        delete data[alt];
        changed = true;
      }
    }

    return {
      input: changed ? JSON.stringify(data) : raw,
      toolName: typeof data.tool_name === "string" ? data.tool_name : undefined,
    };
  } catch {
    return { input: raw };
  }
}

/**
 * Detect which AI assistant harness is running these hooks.
 *
 * - Codex CLI: hook dispatcher sets AIDE_PLATFORM=codex
 * - Claude Code: sets CLAUDE_PLUGIN_ROOT
 * - OpenCode uses a separate code path (src/opencode/hooks.ts), so hooks
 *   in src/hooks/ are only invoked by Claude Code or Codex.
 */
export function detectPlatform(): "claude-code" | "codex" | "antigravity" {
  if (process.env.AIDE_PLATFORM === "antigravity") return "antigravity";
  if (process.env.AIDE_PLATFORM === "codex") return "codex";
  return "claude-code";
}

import { existsSync, readFileSync } from "fs";
import { join } from "path";

const TRUTHY = new Set(["1", "true", "on", "yes"]);
const FALSY = new Set(["0", "false", "off", "no"]);

/**
 * isTruthy reports whether an env-var value should be treated as "on".
 * Accepts the same set as the Go config helper: 1/true/on/yes
 * (case-insensitive, whitespace-trimmed). Use for opt-in flags.
 */
export function isTruthy(v: string | undefined): boolean {
  if (!v) return false;
  return TRUTHY.has(v.trim().toLowerCase());
}

/**
 * isFalsy reports whether an env-var value was explicitly set to disable.
 * Accepts 0/false/off/no. Unset/empty/unknown values return false so the
 * caller's default-on behaviour wins. Use for opt-out flags.
 */
export function isFalsy(v: string | undefined): boolean {
  if (!v) return false;
  return FALSY.has(v.trim().toLowerCase());
}

/**
 * reflectEnabled mirrors the Go-side config.ResolveReflectEnabled precedence
 * so TS hooks that need to gate on the reflect setting see the same answer
 * as `aide reflect run`. Precedence:
 *
 *   1. AIDE_REFLECT env (recognised truthy/falsy values win)
 *   2. .aide/config/aide.json `reflect.enabled` at the resolved project
 *      root (resolved via the anchor, falling back to the walk up from
 *      cwd — does NOT just look at cwd/.aide/)
 *   3. default false
 *
 * Used by skill-injector.ts and opencode/hooks.ts to gate the user_prompt
 * observe-event emit that convergence detection depends on.
 */
export function reflectEnabled(cwd: string): boolean {
  const env = process.env.AIDE_REFLECT;
  if (env !== undefined && env !== "") {
    const norm = env.trim().toLowerCase();
    if (TRUTHY.has(norm)) return true;
    if (FALSY.has(norm)) return false;
  }
  try {
    const { root } = anchoredRoot(cwd);
    const cfgPath = join(root, ".aide", "config", "aide.json");
    if (existsSync(cfgPath)) {
      const cfg = JSON.parse(readFileSync(cfgPath, "utf-8")) as {
        reflect?: { enabled?: boolean };
      };
      return cfg?.reflect?.enabled === true;
    }
  } catch {
    // Unreadable / malformed config — treat as unset.
  }
  return false;
}

/**
 * codeWatchEnabled mirrors the Go-side `code.watch` resolution so TS hooks
 * gate the same way as `aide mcp`. Precedence:
 *
 *   1. AIDE_CODE_WATCH env (recognised truthy/falsy values win)
 *   2. .aide/config/aide.json `code.watch` at the resolved project root
 *   3. default true
 */
export function codeWatchEnabled(cwd: string): boolean {
  const env = process.env.AIDE_CODE_WATCH;
  if (env !== undefined && env !== "") {
    const norm = env.trim().toLowerCase();
    if (TRUTHY.has(norm)) return true;
    if (FALSY.has(norm)) return false;
  }
  try {
    const { root } = anchoredRoot(cwd);
    const cfgPath = join(root, ".aide", "config", "aide.json");
    if (existsSync(cfgPath)) {
      const cfg = JSON.parse(readFileSync(cfgPath, "utf-8")) as {
        code?: { watch?: boolean };
      };
      if (typeof cfg?.code?.watch === "boolean") return cfg.code.watch;
    }
  } catch {
    // Unreadable / malformed config — treat as unset.
  }
  return true;
}

/**
 * Get the plugin root directory from environment variables.
 */
// The env var alone — callers here pass it to clientFindBinary, which does
// its own validation. Not aide-downloader.getPluginRoot, which validates and
// falls back to the script location.
function pluginRootFromEnv(): string | undefined {
  return (
    process.env.AIDE_PLUGIN_ROOT ||
    process.env.CLAUDE_PLUGIN_ROOT ||
    process.env.PLUGIN_ROOT
  );
}

/**
 * Find the aide binary — Claude Code convenience wrapper.
 *
 * Reads AIDE_PLUGIN_ROOT / CLAUDE_PLUGIN_ROOT from the environment
 * and delegates to the platform-agnostic aide-client implementation.
 *
 * With a sessionId, the persisted session anchor is consulted first: the
 * search starts at the ANCHORED root (sub-ms cache read, agrees with the
 * Go resolver in worktree/submodule layouts) and parent scopes' .aide/bin
 * directories join the search path. Falls back to the plain cwd search
 * when no valid anchor exists.
 */
export function findAideBinary(cwd?: string, sessionId?: string): string | null {
  if (cwd && sessionId) {
    const anchor = readSessionAnchor(sessionId, cwd);
    if (anchor) {
      return clientFindBinary({
        cwd: anchor.root,
        pluginRoot: pluginRootFromEnv(),
        additionalPaths: anchor.chain
          .slice(1)
          .map((s) => join(s.root, ".aide", "bin")),
      });
    }
  }
  return clientFindBinary({ cwd, pluginRoot: pluginRootFromEnv() });
}

/**
 * Run an aide command with the auto-discovered binary.
 */
export function runAide(cwd: string, args: string[]): string | null {
  const binary = findAideBinary(cwd);
  if (!binary) return null;
  return clientRunAide(binary, cwd, args);
}

/**
 * Set state in aide (global or per-agent)
 */
export function setMemoryState(
  cwd: string,
  key: string,
  value: string,
  agentId?: string,
): boolean {
  const binary = findAideBinary(cwd);
  if (!binary) return false;
  return setState(binary, cwd, key, value, agentId);
}

/**
 * Get state from aide
 */
export function getMemoryState(
  cwd: string,
  key: string,
  agentId?: string,
): string | null {
  const binary = findAideBinary(cwd);
  if (!binary) return null;
  return getState(binary, cwd, key, agentId);
}

/**
 * Clear all state for an agent
 */
export function clearAgentState(cwd: string, agentId: string): boolean {
  const binary = findAideBinary(cwd);
  if (!binary) return false;
  return clientClearAgentState(binary, cwd, agentId);
}
