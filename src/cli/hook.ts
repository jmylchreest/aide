/**
 * Hook dispatcher for Codex CLI and Google Antigravity.
 *
 * Codex hooks.json calls `aide-plugin hook <name>` and Antigravity hooks.json
 * calls `aide-plugin hook --platform antigravity <name>`. Input is normalized
 * from stdin and passed through to the shared hook logic.
 */

import { execFileSync } from "child_process";
import { existsSync } from "fs";
import { dirname, join, resolve } from "path";
import { fileURLToPath } from "url";
import { emitHookResult, readStdin, prepareHookInput } from "../lib/hook-utils.js";
import { debug } from "../lib/logger.js";
import { startHookBudget } from "../lib/hook-budget.js";
import { CODEX_TOOL_MATCHERS } from "../lib/hook-policy.js";

const ANTIGRAVITY_COMPOSITE_HOOKS = [
  "session-start",
  "pre-invocation",
  "post-invocation",
  "pre-tool",
  "post-tool",
  "stop",
] as const;

/** Maps hook CLI names to their script files in src/hooks/. */
const HOOK_MAP: Record<string, string> = {
  "session-start": "session-start.ts",
  "subagent-tracker": "subagent-tracker.ts",
  "pre-compact": "pre-compact.ts",
  "post-compact": "post-compact.ts",
  "skill-injector": "skill-injector.ts",
  "tool-tracker": "tool-tracker.ts",
  "write-guard": "write-guard.ts",
  "pre-tool-enforcer": "pre-tool-enforcer.ts",
  "context-guard": "context-guard.ts",
  "search-enrichment": "search-enrichment.ts",
  "post-tool-tracker": "post-tool-tracker.ts",
  "tool-observe": "tool-observe.ts",
  "comment-checker": "comment-checker.ts",
  "context-pruning": "context-pruning.ts",
  persistence: "persistence.ts",
  "session-summary": "session-summary.ts",
  "agent-cleanup": "agent-cleanup.ts",
  "session-end": "session-end.ts",
  "usage-catchup": "usage-catchup.ts",
};

// These run on every tool call. Load just the requested handler and pass it
// the normalized input directly, avoiding a second Bun startup and stdin pipe.
const CODEX_HANDLERS = new Map([
  ["pre-tool-enforcer", () => import("../hooks/pre-tool-enforcer.js")],
  ["tool-tracker", () => import("../hooks/tool-tracker.js")],
  ["post-tool-tracker", () => import("../hooks/post-tool-tracker.js")],
  ["tool-observe", () => import("../hooks/tool-observe.js")],
]);

export function listHooks(): string[] {
  return [
    ...new Set([...Object.keys(HOOK_MAP), ...ANTIGRAVITY_COMPOSITE_HOOKS]),
  ];
}

// Mirror the shared handlers' tool checks before starting another runtime.
export function needsCodexHook(hookName: string, toolName?: string): boolean {
  // Only Claude supports the result replacement contract.
  if (hookName === "context-pruning") return false;
  if (!toolName) return true;
  return CODEX_TOOL_MATCHERS.get(hookName)?.test(toolName) ?? true;
}

/**
 * Dispatch a hook by name.
 *
 * Reads stdin, normalizes field names for cross-platform compatibility,
 * then runs the hook or the Antigravity adapter.
 */
export async function dispatchHook(
  hookName: string,
  platform: "codex" | "antigravity" = process.env.AIDE_PLATFORM ===
  "antigravity"
    ? "antigravity"
    : "codex",
): Promise<void> {
  if (platform === "antigravity") {
    const { dispatchAntigravityHook } = await import("./antigravity-hook.js");
    await dispatchAntigravityHook(hookName, HOOK_MAP);
    return;
  }

  // Existing Codex installations may still invoke the old command.
  if (hookName === "hud-updater") hookName = "post-tool-tracker";
  const started = performance.now();
  try {
    await dispatchCodexHook(hookName);
  } finally {
    const elapsed = Math.round(performance.now() - started);
    if (elapsed >= 500) debug(hookName, `Slow Codex hook: ${elapsed}ms`);
  }
}

async function dispatchCodexHook(hookName: string): Promise<void> {
  const deadline = startHookBudget(hookName);
  const scriptFile = HOOK_MAP[hookName];
  if (!scriptFile) {
    console.error(
      `Unknown hook: ${hookName}\nAvailable hooks: ${Object.keys(HOOK_MAP).join(", ")}`,
    );
    process.exit(1);
  }

  const { input, toolName } = prepareHookInput(await readStdin());
  if (!needsCodexHook(hookName, toolName)) {
    emitHookResult();
    return;
  }

  const thisDir = dirname(fileURLToPath(import.meta.url));
  const pluginRoot = resolve(thisDir, "..", "..");
  const hookEnv = {
    AIDE_PLUGIN_ROOT: pluginRoot,
    AIDE_PLATFORM: "codex",
    ...(deadline === undefined ? {} : { AIDE_HOOK_DEADLINE_MS: String(deadline) }),
  };
  const load = CODEX_HANDLERS.get(hookName);
  if (load) {
    // The CLI runs one hook per process. Set its environment before loading
    // the handler so imports and nested commands see the same deadline.
    Object.assign(process.env, hookEnv);
    const { runHook } = await load();
    await runHook(input);
    return;
  }

  const scriptPath = join(pluginRoot, "src", "hooks", scriptFile);

  if (!existsSync(scriptPath)) {
    console.error(`Hook script not found: ${scriptPath}`);
    process.exit(1);
  }

  try {
    execFileSync(process.execPath, [scriptPath], {
      input,
      stdio: ["pipe", "inherit", "inherit"],
      env: { ...process.env, ...hookEnv },
      timeout: 120_000,
    });
  } catch (err: unknown) {
    if (err && typeof err === "object" && "status" in err) {
      process.exitCode = (err as { status: number }).status ?? 1;
      return;
    }
    throw err;
  }
}
