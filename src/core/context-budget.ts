import { readFileSync } from "node:fs";
import { homedir } from "node:os";
import { join } from "node:path";
import { anchoredRoot } from "../lib/anchor.js";
import {
  getCodexGlobalConfigDir,
  isAideHookCommand,
} from "../lib/codex-home.js";

// Mirrors Go's memory.injection_token_budget and free-text estimate. At
// runtime prefer the resolved value returned with the session snapshot.
export const DEFAULT_CONTEXT_BUDGET = 8000;
const CODEX_DEFAULT_LIMIT = 2500;
const valid = (n: unknown): n is number =>
  typeof n === "number" && Number.isSafeInteger(n) && n >= 0;

function read(path: string) {
  try {
    return JSON.parse(readFileSync(path, "utf8"));
  } catch {
    return undefined;
  }
}

/** Installer fallback. A global install must not capture the caller's project. */
export function configuredContextBudget(cwd?: string): number {
  const env = process.env.AIDE_MEMORY_INJECTION_TOKEN_BUDGET?.trim();
  const setting = (root: string) =>
    read(join(root, ".aide", "config", "aide.json"))?.memory
      ?.injection_token_budget;
  const result = env
    ? /^\d+$/.test(env)
      ? Number(env)
      : undefined
    : ((cwd ? setting(anchoredRoot(cwd).root) : undefined) ??
      setting(homedir()));
  return valid(result) ? result : DEFAULT_CONTEXT_BUDGET;
}

// The installed ceiling can lag the project setting, or still be absent on
// older installs. If multiple scopes register this hook, respect the tightest.
function codexLimit(cwd: string, handler: string): number {
  const limits: number[] = [];
  for (const dir of [getCodexGlobalConfigDir(), join(cwd, ".codex")]) {
    const hooks = read(join(dir, "hooks.json"))?.hooks;
    if (!hooks || typeof hooks !== "object") continue;
    for (const groups of Object.values(hooks)) {
      if (!Array.isArray(groups)) continue;
      for (const group of groups) {
        if (!Array.isArray(group?.hooks)) continue;
        for (const hook of group.hooks) {
          const cmd = hook?.command;
          if (
            typeof cmd !== "string" ||
            !isAideHookCommand(cmd) ||
            !cmd.trimEnd().endsWith(" hook " + handler)
          )
            continue;
          const n = hook.additionalContextLimit;
          limits.push(valid(n) ? n || Infinity : CODEX_DEFAULT_LIMIT);
        }
      }
    }
  }
  return limits.length ? Math.min(...limits) : CODEX_DEFAULT_LIMIT;
}

export function contextByteLimit(
  budget: number | undefined,
  host?: string,
  cwd = process.cwd(),
  handler = "session-start",
) {
  const internal = valid(budget) ? budget : configuredContextBudget(cwd);
  const hostLimit = host === "codex" ? codexLimit(cwd, handler) : Infinity;
  return 3 * Math.min(internal || Infinity, hostLimit);
}

export const bytes = (text: string) => Buffer.byteLength(text, "utf8");
export const joinContext = (...parts: string[]) =>
  parts.filter(Boolean).join("\n\n");

/** Leave room for a separator only if the adjacent section is present. */
export function remainingBytes(limit: number, other: string): number {
  return Math.max(0, limit - (other ? bytes(other) + 2 : 0));
}
