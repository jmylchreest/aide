/**
 * aide OpenCode plugin entry point — one package for OpenCode V1 and V2.
 *
 * The default export is a plain object both hosts understand (verified live
 * on V1 1.18.35 and V2 2.4.3):
 *   - V2 (`Plugin.define` shape) calls `setup(ctx)` → ./v2.ts
 *   - V1 ≥ 1.18.29 calls `server(ctx)`              → ./v1.ts
 * There is deliberately no named function export: V1 1.19.x switches to a
 * legacy loader when it sees one, calling every function it finds, including
 * `setup` with a V1 context (observed live). V1 older than 1.18.29 is not
 * supported.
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
import { debug, setDebugCwd } from "../lib/logger.js";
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

// Older generated development shims re-export this function as their default.
export const AidePlugin: Plugin = async (ctx: PluginInput): Promise<Hooks> => {
  // Log raw plugin input BEFORE any resolution for diagnostics.
  // This is the key to understanding what OpenCode actually passes.
  const rawLog = `aide plugin init (raw ctx): directory=${JSON.stringify(ctx.directory)} worktree=${JSON.stringify(ctx.worktree)} project=${JSON.stringify(ctx.project)}`;

  const resolved = resolveProjectRoot(ctx);
  setDebugCwd(resolved.root);

  // Best-effort log to OpenCode's log system (mirrored to aide's debug log)
  const host = createV1Host(ctx.client);
  await host.log("info", rawLog);

  const forceInit = !!process.env.AIDE_FORCE_INIT;
  const resolvedLog = `aide plugin resolved: root=${resolved.root} hasProjectRoot=${resolved.hasProjectRoot}${forceInit ? " (AIDE_FORCE_INIT=1)" : ""}`;
  await host.log("info", resolvedLog);

  return createHooks(resolved.root, ctx.worktree, ctx.client, pluginRoot, {
    skipInit: !resolved.hasProjectRoot,
    toolCwd: ctx.directory,
  });
};

/**
 * OpenCode V2 entry: one call per location; returns cleanup. Ignores calls
 * with a non-V2 context (a V1 loader probing exports): `server` handles V1,
 * and a second engine here would double every hook and re-point logging.
 */
async function setup(ctx: V2Context): Promise<() => Promise<void>> {
  if (!ctx?.location?.directory || typeof ctx.session?.hook !== "function") {
    debug("opencode-v2", "setup called without a V2 context; ignoring (V1 host uses server)");
    return async () => {};
  }
  return v2Setup(ctx, pluginRoot);
}

const plugin = { id: "aide", setup, server: AidePlugin };
export default plugin;

// Re-export types for consumers
export type { Plugin, PluginInput, Hooks } from "./types.js";
