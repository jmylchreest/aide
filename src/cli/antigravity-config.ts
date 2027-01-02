/**
 * Google Antigravity configuration generator and installer.
 *
 * Manages ~/.gemini/config/{mcp_config.json, hooks.json, skills/} (user scope)
 * and .agents/{mcp_config.json, hooks.json, skills/} (project scope) when installing AIDE
 * standalone without `agy plugin install`.
 *
 * When the native Antigravity plugin is already installed at
 * ~/.gemini/config/plugins/aide (or .agents/plugins/aide), the plugin
 * bundles MCP + hooks + skills together, so standalone install cleans up
 * duplicate loose entries instead of double-registering hooks or MCP servers.
 */

import { existsSync, mkdirSync, readFileSync, rmSync } from "node:fs";
import { homedir } from "node:os";
import { dirname, join } from "node:path";
import { isDeepStrictEqual } from "node:util";
import { packageLauncher } from "../lib/release-launcher.js";
import { getRunningPluginVersion } from "../lib/plugin-version.js";
import { writeSetting } from "./dev-settings.js";
import {
  isTable,
  removeSyncedSkills,
  syncSkillsDir,
  type SkillsSyncResult,
} from "./skills-sync.js";

const MCP_SERVER_NAME = "aide";
const HOOK_BUNDLE_NAME = "aide";
// Recognise only launchers written by the installer. Direct version pins, local
// paths and wrappers belong to their author even when the key is named aide.
const managedLauncher =
  /^(?:aide-plugin|bunx (?:-y )?@jmylchreest\/aide-plugin|bunx --bun --package @jmylchreest\/aide-plugin@\d+\.\d+\.\d+ aide-plugin)$/;

export function isAideAntigravityHookCommand(command?: string): boolean {
  const match = command?.match(
    /^(.+) hook --platform antigravity (?:session-start|pre-invocation|post-invocation|pre-tool|post-tool|stop)$/,
  );
  return !!match && managedLauncher.test(match[1]);
}

export function managedAntigravityMcp(
  server?: Record<string, unknown>,
): boolean {
  if (
    !server ||
    typeof server.command !== "string" ||
    !Array.isArray(server.args)
  )
    return false;
  const i = server.args.indexOf("mcp");
  return (
    i >= 0 &&
    managedLauncher.test([server.command, ...server.args.slice(0, i)].join(" "))
  );
}

export function managedAntigravityHooks(
  bundle?: AntigravityNamedHookBundle,
): boolean {
  if (
    !bundle ||
    Object.keys(bundle).some(
      (key) => key !== "enabled" && !(key in generateAntigravityHookBundle("")),
    )
  )
    return false;
  const commands = collectBundleCommands(bundle);
  return commands.length > 0 && commands.every(isAideAntigravityHookCommand);
}

export function antigravityRelease(
  version: string,
  current?: Record<string, unknown>,
  bundle?: AntigravityNamedHookBundle,
) {
  const { hookPrefix, mcpCommand, mcpArgs } = packageLauncher(version);
  const args = Array.isArray(current?.args) ? current.args : [];
  const extra = args.includes("mcp") ? args.slice(args.indexOf("mcp") + 1) : [];
  const prefix = hookPrefix + " --platform antigravity";
  const hooks = generateAntigravityHookBundle(prefix);
  if (bundle) {
    const retained = structuredClone(bundle);
    for (const key of [
      "SessionStart",
      "PreInvocation",
      "PostInvocation",
      "Stop",
    ] as const) {
      for (const h of retained[key] ?? [])
        h.command = h.command.replace(
          /^.* hook --platform antigravity /,
          prefix + " ",
        );
      if (retained[key]?.length) hooks[key] = retained[key];
    }
    for (const key of ["PreToolUse", "PostToolUse"] as const) {
      for (const g of retained[key] ?? []) {
        for (const h of g.hooks)
          h.command = h.command.replace(
            /^.* hook --platform antigravity /,
            prefix + " ",
          );
      }
      if (retained[key]?.length) hooks[key] = retained[key];
    }
  }
  return {
    mcp: { ...current, command: mcpCommand, args: [...mcpArgs, ...extra] },
    hooks: { ...bundle, ...hooks },
  };
}

// A single operation may switch both launchers and the dev snapshot. Capture
// the original bytes first so a failed later write can restore earlier ones.
export function commitAntigravitySettings<T>(
  changes: [string, unknown][],
  finish: () => T,
): T {
  const staged = changes.map(([file, value]) => ({
    file,
    previous: existsSync(file) ? readFileSync(file, "utf8") : undefined,
    next:
      value === undefined ? undefined : JSON.stringify(value, null, 2) + "\n",
  }));
  const undo: typeof staged = [];
  function put(file: string, data?: string) {
    if (data === undefined) rmSync(file, { force: true });
    else {
      mkdirSync(dirname(file), { recursive: true });
      writeSetting(file, data);
    }
  }
  try {
    for (const item of staged) {
      if (item.previous === item.next) continue;
      put(item.file, item.next);
      undo.push(item);
    }
    return finish();
  } catch (error) {
    const failures = [error];
    for (const item of undo.reverse()) {
      try {
        put(item.file, item.previous);
      } catch (e) {
        failures.push(e);
      }
    }
    if (failures.length > 1)
      throw new AggregateError(
        failures,
        "Antigravity settings rollback failed",
        { cause: error },
      );
    throw error;
  }
}

// =============================================================================
// Paths & Plugin Detection
// =============================================================================

export function getAntigravityGlobalConfigDir(): string {
  return (
    process.env.ANTIGRAVITY_CONFIG_DIR?.trim() ||
    join(homedir(), ".gemini", "config")
  );
}

export function getAntigravityProjectConfigDir(cwd = process.cwd()): string {
  return join(cwd, ".agents");
}

export function getAntigravityMcpConfigPath(
  scope: "user" | "project" = "user",
  cwd = process.cwd(),
): string {
  return join(
    scope === "user"
      ? getAntigravityGlobalConfigDir()
      : getAntigravityProjectConfigDir(cwd),
    "mcp_config.json",
  );
}

export function getAntigravityHooksJsonPath(
  scope: "user" | "project",
  cwd = process.cwd(),
): string {
  const dir =
    scope === "user"
      ? getAntigravityGlobalConfigDir()
      : getAntigravityProjectConfigDir(cwd);
  return join(dir, "hooks.json");
}

export function getAntigravitySkillsDir(
  scope: "user" | "project",
  cwd = process.cwd(),
): string {
  const dir =
    scope === "user"
      ? getAntigravityGlobalConfigDir()
      : getAntigravityProjectConfigDir(cwd);
  return join(dir, "skills");
}

export function hasAntigravityPlugin(configDir: string): boolean {
  const pluginDir = join(configDir, "plugins", "aide");
  for (const name of [
    "plugin.json",
    ".antigravity-plugin/plugin.json",
    ".gemini-plugin/plugin.json",
  ]) {
    const file = join(pluginDir, name);
    if (existsSync(file))
      return JSON.parse(readFileSync(file, "utf8")).name === "aide";
  }
  return false;
}

export function getInstalledAntigravityPluginDir(
  scope: "user" | "project" = "user",
  cwd = process.cwd(),
): string | null {
  const configDir =
    scope === "user"
      ? getAntigravityGlobalConfigDir()
      : getAntigravityProjectConfigDir(cwd);
  if (!hasAntigravityPlugin(configDir)) return null;
  // agy keeps disabled bundles on disk. Their presence does not transfer
  // ownership of a user's independently registered MCP, hooks or skills.
  for (const dir of new Set([getAntigravityGlobalConfigDir(), configDir])) {
    const path = join(dir, "config.json");
    if (
      existsSync(path) &&
      JSON.parse(readFileSync(path, "utf8")).plugins?.aide?.enabled === false
    )
      return null;
  }
  return join(configDir, "plugins", "aide");
}

export function isAntigravityPluginManaged(cwd = process.cwd()): boolean {
  return Boolean(
    getInstalledAntigravityPluginDir("user", cwd) ||
    getInstalledAntigravityPluginDir("project", cwd),
  );
}

// =============================================================================
// JSON Readers & Writers
// =============================================================================

export interface AntigravityFlatHook {
  type?: string;
  command: string;
  timeout?: number;
}

export interface AntigravityGroupedHook {
  matcher: string;
  hooks: AntigravityFlatHook[];
}

export interface AntigravityNamedHookBundle {
  enabled?: boolean;
  SessionStart?: AntigravityFlatHook[];
  PreInvocation?: AntigravityFlatHook[];
  PostInvocation?: AntigravityFlatHook[];
  PreToolUse?: AntigravityGroupedHook[];
  PostToolUse?: AntigravityGroupedHook[];
  Stop?: AntigravityFlatHook[];
  [key: string]: unknown;
}

export type AntigravityHooksJson = Record<string, AntigravityNamedHookBundle>;

export interface AntigravityMcpConfig {
  mcpServers?: Record<string, Record<string, unknown>>;
  [key: string]: unknown;
}

export function readAntigravityMcpConfig(path: string): AntigravityMcpConfig {
  if (!existsSync(path)) return {};
  try {
    const text = readFileSync(path, "utf-8");
    // agy treats a blank standalone file as an empty server list.
    if (!text.trim()) return {};
    const parsed: unknown = JSON.parse(text);
    if (!isTable(parsed)) throw new Error("Expected a JSON object");
    if ("mcpServers" in parsed && !isTable(parsed.mcpServers)) {
      throw new Error("Expected an object for mcpServers");
    }
    return parsed as AntigravityMcpConfig;
  } catch (cause) {
    throw new Error(`Cannot read Antigravity MCP config at ${path}`, { cause });
  }
}

export function writeAntigravityMcpConfig(
  path: string,
  config: AntigravityMcpConfig,
): void {
  mkdirSync(dirname(path), { recursive: true });
  writeSetting(path, JSON.stringify(config, null, 2) + "\n");
}

export function readAntigravityHooksJson(path: string): AntigravityHooksJson {
  if (!existsSync(path)) return {};
  try {
    const parsed: unknown = JSON.parse(readFileSync(path, "utf-8"));
    if (!isTable(parsed)) throw new Error("Expected a JSON object");
    for (const [name, bundle] of Object.entries(parsed)) {
      if (!isTable(bundle)) {
        throw new Error(`Expected hook bundle "${name}" to be an object`);
      }
    }
    return parsed as AntigravityHooksJson;
  } catch (cause) {
    throw new Error(`Cannot read Antigravity hooks at ${path}`, { cause });
  }
}

export function writeAntigravityHooksJson(
  path: string,
  hooks: AntigravityHooksJson,
): void {
  mkdirSync(dirname(path), { recursive: true });
  writeSetting(path, JSON.stringify(hooks, null, 2) + "\n");
}

export function generateAntigravityHookBundle(
  hookPrefix: string,
): AntigravityNamedHookBundle {
  return {
    SessionStart: [
      {
        type: "command",
        command: `${hookPrefix} session-start`,
        timeout: 60,
      },
    ],
    PreInvocation: [
      {
        type: "command",
        command: `${hookPrefix} pre-invocation`,
        timeout: 10,
      },
    ],
    PostInvocation: [
      {
        type: "command",
        command: `${hookPrefix} post-invocation`,
        timeout: 5,
      },
    ],
    PreToolUse: [
      {
        matcher: "*",
        hooks: [
          {
            type: "command",
            command: `${hookPrefix} pre-tool`,
            timeout: 5,
          },
        ],
      },
    ],
    PostToolUse: [
      {
        matcher: "*",
        hooks: [
          {
            type: "command",
            command: `${hookPrefix} post-tool`,
            timeout: 5,
          },
        ],
      },
    ],
    Stop: [
      {
        type: "command",
        command: `${hookPrefix} stop`,
        timeout: 15,
      },
    ],
  };
}

export function collectBundleCommands(
  bundle?: AntigravityNamedHookBundle,
): string[] {
  if (!bundle) return [];
  const commands: string[] = [];
  for (const key of [
    "SessionStart",
    "PreInvocation",
    "PostInvocation",
    "Stop",
  ] as const) {
    for (const h of bundle[key] ?? []) {
      if (typeof h?.command === "string") commands.push(h.command);
    }
  }
  for (const key of ["PreToolUse", "PostToolUse"] as const) {
    for (const g of bundle[key] ?? []) {
      for (const h of g?.hooks ?? []) {
        if (typeof h?.command === "string") commands.push(h.command);
      }
    }
  }
  return commands;
}

// =============================================================================
// Skills Sync
// =============================================================================

export type AntigravitySkillsResult = SkillsSyncResult;

export function installAntigravitySkills(
  scope: "user" | "project",
  paths: { source?: string; destination?: string; cwd?: string } = {},
): AntigravitySkillsResult {
  const dest = paths.destination ?? getAntigravitySkillsDir(scope, paths.cwd);
  return syncSkillsDir(dest, paths.source);
}

export function uninstallAntigravitySkills(
  scope: "user" | "project",
  cwd = process.cwd(),
): string[] {
  return removeSyncedSkills(getAntigravitySkillsDir(scope, cwd));
}

// =============================================================================
// Status / Install / Uninstall
// =============================================================================

export function isAntigravityConfigured(
  scope: "user" | "project",
  cwd = process.cwd(),
): { mcp: boolean; hooks: boolean; plugin: boolean } {
  const plugin = Boolean(getInstalledAntigravityPluginDir(scope, cwd));
  let mcp: boolean;
  try {
    const cfg = readAntigravityMcpConfig(
      getAntigravityMcpConfigPath(scope, cwd),
    );
    mcp = Boolean(cfg.mcpServers?.[MCP_SERVER_NAME]);
  } catch {
    mcp = false;
  }
  let hooks: boolean;
  try {
    const h = readAntigravityHooksJson(getAntigravityHooksJsonPath(scope, cwd));
    hooks = Boolean(h[HOOK_BUNDLE_NAME]);
  } catch {
    hooks = false;
  }
  return { mcp, hooks, plugin };
}

export function installAntigravity(
  scope: "user" | "project",
  opts: { noMcp?: boolean; cwd?: string } = {},
): {
  mcpWritten: boolean;
  hooksWritten: boolean;
  mcpRepaired: boolean;
  hooksRepaired: boolean;
  pluginManaged: boolean;
  skills: AntigravitySkillsResult;
} {
  const cwd = opts.cwd ?? process.cwd();
  const pluginManaged = !!getInstalledAntigravityPluginDir(scope, cwd);
  const hooksPath = getAntigravityHooksJsonPath(scope, cwd);
  const mcpPath = getAntigravityMcpConfigPath(scope, cwd);
  const existingHooks = readAntigravityHooksJson(hooksPath);
  const existingMcp = readAntigravityMcpConfig(mcpPath);
  const server = existingMcp.mcpServers?.aide;
  const bundle = existingHooks.aide;

  if (pluginManaged) {
    const cleanup = uninstallAntigravity(scope, cwd, opts.noMcp);
    return {
      mcpWritten: cleanup.mcpRemoved,
      hooksWritten: cleanup.hooksRemoved,
      mcpRepaired: false,
      hooksRepaired: false,
      pluginManaged,
      skills: {
        installed: [],
        updated: [],
        removed: cleanup.skillsRemoved,
        skipped: [],
      },
    };
  }
  if (scope === "project") {
    const user = isAntigravityConfigured("user", cwd);
    if (user.plugin || user.hooks || (user.mcp && !opts.noMcp)) {
      throw new Error(
        "Antigravity already loads global AIDE components. Use one active installation per workspace.",
      );
    }
  }
  const version = getRunningPluginVersion();
  if (!version)
    throw new Error(
      "Install a published AIDE release or use the dev toggle for this checkout.",
    );
  const updateMcp = !opts.noMcp && (!server || managedAntigravityMcp(server));
  const updateHooks = !bundle || managedAntigravityHooks(bundle);
  const desired = antigravityRelease(
    version,
    updateMcp ? server : undefined,
    updateHooks ? bundle : undefined,
  );
  const changes: [string, unknown][] = [];
  const mcpWritten = updateMcp && !isDeepStrictEqual(server, desired.mcp);
  const hooksWritten = updateHooks && !isDeepStrictEqual(bundle, desired.hooks);
  if (mcpWritten) {
    (existingMcp.mcpServers ??= {}).aide = desired.mcp;
    changes.push([mcpPath, existingMcp]);
  }
  if (hooksWritten) {
    existingHooks.aide = desired.hooks;
    changes.push([hooksPath, existingHooks]);
  }
  const skills = commitAntigravitySettings(changes, () =>
    installAntigravitySkills(scope, { cwd }),
  );
  return {
    mcpWritten,
    hooksWritten,
    mcpRepaired: mcpWritten && !!server,
    hooksRepaired: hooksWritten && !!bundle,
    pluginManaged,
    skills,
  };
}

export function uninstallAntigravity(
  scope: "user" | "project",
  cwd = process.cwd(),
  keepMcp = false,
) {
  const hooksPath = getAntigravityHooksJsonPath(scope, cwd);
  const hooks = readAntigravityHooksJson(hooksPath);
  const mcpPath = getAntigravityMcpConfigPath(scope, cwd);
  const mcp = readAntigravityMcpConfig(mcpPath);
  const mcpRemoved = !keepMcp && managedAntigravityMcp(mcp.mcpServers?.aide);
  const hooksRemoved = managedAntigravityHooks(hooks.aide);
  const changes: [string, unknown][] = [];
  if (mcpRemoved && mcp.mcpServers) {
    delete mcp.mcpServers.aide;
    if (!Object.keys(mcp.mcpServers).length) delete mcp.mcpServers;
    changes.push([mcpPath, mcp]);
  }
  if (hooksRemoved) {
    delete hooks.aide;
    changes.push([hooksPath, Object.keys(hooks).length ? hooks : undefined]);
  }
  const skillsRemoved = commitAntigravitySettings(changes, () =>
    uninstallAntigravitySkills(scope, cwd),
  );
  return { mcpRemoved, hooksRemoved, skillsRemoved };
}
