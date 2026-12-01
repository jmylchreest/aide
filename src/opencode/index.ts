/**
 * aide OpenCode plugin entry point — one package for OpenCode V1 and V2.
 *
 * The default export is a plain object both hosts understand (verified live
 * on V1 1.18.35 and V2 2.4.3):
 *   - V2 (`Plugin.define` shape) calls `setup(ctx)` → ./v2.ts
 *   - V1 ≥ 1.18.29 calls `server(ctx)`              → ./v1.ts
 * The named `AidePlugin` function export serves V1 hosts older than 1.18.29,
 * which call exported functions instead.
 *
 * Provides first-class integration with OpenCode (opencode.ai),
 * reusing the same core logic as the Claude Code hooks.
 *
 * Usage:
 *   - As a local plugin: copy/symlink to .opencode/plugins/
 *   - As an npm package: add "@jmylchreest/aide-plugin" to opencode.json
 *
 * Environment variables:
 *   AIDE_FORCE_INIT=1  Force aide initialization even in non-git directories.
 *                      By default, aide skips initialization when no .git/ or
 *                      .aide/ directory is found. Set this in the MCP server's
 *                      "environment" config to always create .aide/ in the
 *                      working directory.
 *
 * @example opencode.json
 * ```json
 * {
 *   "$schema": "https://opencode.ai/config.json",
 *   "plugin": ["@jmylchreest/aide-plugin"],
 *   "mcp": {
 *     "aide": {
 *       "type": "local",
 *       "command": ["bunx", "-y", "@jmylchreest/aide-plugin", "mcp"],
 *       "enabled": true
 *     }
 *   }
 * }
 * ```
 */

import { dirname, join } from "path";
import { fileURLToPath } from "url";
import { createHooks } from "./v1.js";
import { isDebugEnabled } from "../lib/logger.js";
import { resolveProjectRoot } from "./resolve-root.js";
import { createV1Host } from "./v1-host.js";
import { v2Setup } from "./v2.js";
import type { V2Context } from "./v2-types.js";
import type { Plugin, PluginInput, Hooks } from "./types.js";

// Resolve the plugin package root so we can find bundled skills.
// Works whether running from source (repo) or installed via npm.
const __filename = fileURLToPath(import.meta.url);
const __dirname = dirname(__filename);
// index.ts lives in src/opencode/, so the package root is two levels up.
const pluginRoot = join(__dirname, "..", "..");

if (!process.env.AIDE_PLUGIN_ROOT) {
  process.env.AIDE_PLUGIN_ROOT = pluginRoot;
}

export const AidePlugin: Plugin = async (ctx: PluginInput): Promise<Hooks> => {
  // Log raw plugin input BEFORE any resolution for diagnostics.
  // This is the key to understanding what OpenCode actually passes.
  const rawLog = [
    `aide plugin init (raw ctx):`,
    `  ctx.directory = ${JSON.stringify(ctx.directory)}`,
    `  ctx.worktree  = ${JSON.stringify(ctx.worktree)}`,
    `  ctx.project   = ${JSON.stringify(ctx.project, null, 2)?.split("\n").join("\n  ")}`,
  ].join("\n");

  // Best-effort log to OpenCode's log system
  const host = createV1Host(ctx.client);
  await host.log("info", rawLog);

  // Also log to stderr when debugging
  if (isDebugEnabled()) console.error(rawLog);

  const resolved = resolveProjectRoot(ctx);

  const forceInit = !!process.env.AIDE_FORCE_INIT;
  const resolvedLog = `aide plugin resolved: root=${resolved.root} hasProjectRoot=${resolved.hasProjectRoot}${forceInit ? " (AIDE_FORCE_INIT=1)" : ""}`;
  await host.log("info", resolvedLog);
  if (isDebugEnabled()) console.error(resolvedLog);

  return createHooks(resolved.root, ctx.worktree, ctx.client, pluginRoot, {
    skipInit: !resolved.hasProjectRoot,
  });
};

/** OpenCode V2 entry: one call per location; returns cleanup. */
async function setup(ctx: V2Context): Promise<() => Promise<void>> {
  return v2Setup(ctx, pluginRoot);
}

const plugin = { id: "aide", setup, server: AidePlugin };
export default plugin;

// Re-export types for consumers
export type { Plugin, PluginInput, Hooks } from "./types.js";
