import { readFileSync } from "node:fs";
import { parse } from "smol-toml";
import { join } from "node:path";
import { contextSettings } from "./context-config.js";
import { checkoutRoot } from "../lib/project-root.js";
import {
  getCodexGlobalConfigDir,
  isAideHookCommand,
} from "../lib/codex-home.js";

export { DEFAULT_CONTEXT_BUDGET } from "./context-config.js";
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
  return contextSettings(cwd).injectionTokenBudget;
}

// The installed ceiling can lag the project setting, or still be absent on
// older installs. If multiple scopes register this hook, respect the tightest.
function codexLimit(cwd: string, handler: string): number {
  const limits: number[] = [];
  const definitions = [];
  const plugin = process.env.PLUGIN_ROOT;
  if (plugin)
    definitions.push(read(join(plugin, "hooks", "hooks.json"))?.hooks);
  for (const dir of new Set([
    getCodexGlobalConfigDir(),
    join(cwd, ".codex"),
    join(checkoutRoot(cwd), ".codex"),
  ])) {
    definitions.push(read(join(dir, "hooks.json"))?.hooks);
    try {
      definitions.push(
        parse(readFileSync(join(dir, "config.toml"), "utf8")).hooks,
      );
    } catch {
      /* Most checkouts have no inline hooks. */
    }
  }
  for (const hooks of definitions) {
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
