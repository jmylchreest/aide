/**
 * Google Antigravity configuration generator and installer.
 *
 * Manages ~/.gemini/config/{mcp_config.json, hooks.json, skills/} (user scope)
 * and .agents/{hooks.json, skills/} (project scope) when installing AIDE
 * standalone without `agy plugin install`.
 *
 * When the native Antigravity plugin is already installed at
 * ~/.gemini/config/plugins/aide (or .agents/plugins/aide), the plugin
 * bundles MCP + hooks + skills together, so standalone install cleans up
 * duplicate loose entries instead of double-registering hooks or MCP servers.
 */

import {
  cpSync,
  existsSync,
  mkdirSync,
  readdirSync,
  readFileSync,
  rmSync,
  statSync,
  writeFileSync,
} from "node:fs";
import { homedir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import whichSync from "which";

const MCP_SERVER_NAME = "aide";
const HOOK_BUNDLE_NAME = "aide";
const AIDE_PLUGIN_BIN_NAME = "aide-plugin";
const SKILLS_MANIFEST = ".aide-skills.json";

function isTable(value: unknown): value is Record<string, unknown> {
  return Boolean(value) && typeof value === "object" && !Array.isArray(value);
}

function isPackageRunnerShim(path: string): boolean {
  return /[\\/]node_modules[\\/]\.bin[\\/]/i.test(path);
}

export function isAideAntigravityHookCommand(command?: string): boolean {
  if (!command) return false;
  return (
    command.includes(AIDE_PLUGIN_BIN_NAME) ||
    /index\.ts["']?\s+hook/.test(command) ||
    command.includes("preflight.mjs")
  );
}

function commandIsRunnable(command: string, args: string[] = []): boolean {
  if (!command) return false;
  if (!whichSync.sync(command, { nothrow: true })) return false;
  if (["bun", "bunx", "node"].includes(command)) {
    const script = args.find((a) => !a.startsWith("-"));
    if (script && (script.startsWith("/") || /^[A-Za-z]:[\\/]/.test(script))) {
      return existsSync(script);
    }
  }
  return true;
}

function isHookCommandRunnable(command: string): boolean {
  const parts = command
    .split(/\s+/)
    .map((p) => p.replace(/^["']|["']$/g, ""))
    .filter(Boolean);
  return commandIsRunnable(parts[0] ?? "", parts.slice(1));
}

function resolvePluginCommand(): {
  hookPrefix: string;
  mcpCommand: string;
  mcpArgs: string[];
  wrapperEnv?: Record<string, string>;
} {
  try {
    const resolved = whichSync.sync(AIDE_PLUGIN_BIN_NAME, { nothrow: true });
    if (resolved && isPackageRunnerShim(resolved)) {
      const args = ["-y", "@jmylchreest/aide-plugin"];
      return {
        hookPrefix: `bunx ${args.join(" ")} hook --platform antigravity`,
        mcpCommand: "bunx",
        mcpArgs: [...args, "mcp"],
      };
    }
    if (resolved) {
      return {
        hookPrefix: `${AIDE_PLUGIN_BIN_NAME} hook --platform antigravity`,
        mcpCommand: AIDE_PLUGIN_BIN_NAME,
        mcpArgs: ["mcp"],
      };
    }
  } catch {
    // not on PATH
  }

  const thisDir = dirname(fileURLToPath(import.meta.url));
  const pluginRoot = resolve(thisDir, "..", "..");
  const cliPath = join(pluginRoot, "src", "cli", "index.ts");
  const wrapperPath = join(pluginRoot, "bin", "aide-wrapper.ts");

  return {
    hookPrefix: `bun "${cliPath}" hook --platform antigravity`,
    mcpCommand: "bun",
    mcpArgs: [wrapperPath, "mcp"],
    wrapperEnv: { AIDE_PLUGIN_ROOT: pluginRoot },
  };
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

export function getAntigravityMcpConfigPath(): string {
  return join(getAntigravityGlobalConfigDir(), "mcp_config.json");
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

function hasPluginManifest(pluginDir: string): boolean {
  return (
    existsSync(join(pluginDir, "plugin.json")) ||
    existsSync(join(pluginDir, ".antigravity-plugin", "plugin.json")) ||
    existsSync(join(pluginDir, ".gemini-plugin", "plugin.json"))
  );
}

export function getInstalledAntigravityPluginDir(
  scope: "user" | "project" = "user",
  cwd = process.cwd(),
): string | null {
  const base =
    scope === "user"
      ? join(getAntigravityGlobalConfigDir(), "plugins", "aide")
      : join(getAntigravityProjectConfigDir(cwd), "plugins", "aide");
  return hasPluginManifest(base) ? base : null;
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
    const parsed: unknown = JSON.parse(readFileSync(path, "utf-8"));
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
  writeFileSync(path, JSON.stringify(config, null, 2) + "\n");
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
  writeFileSync(path, JSON.stringify(hooks, null, 2) + "\n");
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

function collectBundleCommands(bundle?: AntigravityNamedHookBundle): string[] {
  if (!bundle) return [];
  const commands: string[] = [];
  for (const key of ["SessionStart", "PreInvocation", "PostInvocation", "Stop"] as const) {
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

export interface AntigravitySkillsResult {
  installed: string[];
  updated: string[];
  removed: string[];
  skipped: string[];
}

function getBundledSkillsDir(): string | null {
  const thisDir = dirname(fileURLToPath(import.meta.url));
  const dir = join(resolve(thisDir, "..", ".."), "skills");
  return existsSync(dir) ? dir : null;
}

function readSkillsManifest(skillsDir: string): string[] {
  try {
    const parsed = JSON.parse(
      readFileSync(join(skillsDir, SKILLS_MANIFEST), "utf-8"),
    ) as { skills?: string[] };
    return parsed.skills ?? [];
  } catch {
    return [];
  }
}

function dirsEqual(src: string, dest: string): boolean {
  const srcEntries = readdirSync(src, { withFileTypes: true });
  const destEntries = readdirSync(dest, { withFileTypes: true });
  if (srcEntries.length !== destEntries.length) return false;
  const destNames = new Set(destEntries.map((e) => e.name));
  for (const entry of srcEntries) {
    if (!destNames.has(entry.name)) return false;
    const s = join(src, entry.name);
    const d = join(dest, entry.name);
    if (entry.isDirectory()) {
      if (!statSync(d).isDirectory() || !dirsEqual(s, d)) return false;
    } else {
      if (!statSync(d).isFile()) return false;
      if (readFileSync(s, "utf-8") !== readFileSync(d, "utf-8")) return false;
    }
  }
  return true;
}

export function installAntigravitySkills(
  scope: "user" | "project",
  paths: { source?: string; destination?: string; cwd?: string } = {},
): AntigravitySkillsResult {
  const result: AntigravitySkillsResult = {
    installed: [],
    updated: [],
    removed: [],
    skipped: [],
  };
  const src = paths.source ?? getBundledSkillsDir();
  if (!src) return result;

  const dest = paths.destination ?? getAntigravitySkillsDir(scope, paths.cwd);
  mkdirSync(dest, { recursive: true });
  const owned = new Set(readSkillsManifest(dest));
  const synced: string[] = [];

  for (const entry of readdirSync(src, { withFileTypes: true })) {
    if (!entry.isDirectory()) continue;
    const from = join(src, entry.name);
    if (!existsSync(join(from, "SKILL.md"))) continue;
    const to = join(dest, entry.name);

    const exists = existsSync(to);
    if (exists && !owned.has(entry.name)) {
      result.skipped.push(entry.name);
      continue;
    }
    if (exists && dirsEqual(from, to)) {
      synced.push(entry.name);
      continue;
    }
    rmSync(to, { recursive: true, force: true });
    cpSync(from, to, { recursive: true });
    (exists ? result.updated : result.installed).push(entry.name);
    synced.push(entry.name);
  }

  for (const name of owned) {
    if (!synced.includes(name)) {
      const p = join(dest, name);
      if (existsSync(p)) {
        rmSync(p, { recursive: true, force: true });
        result.removed.push(name);
      }
    }
  }

  writeFileSync(
    join(dest, SKILLS_MANIFEST),
    JSON.stringify({ skills: synced }, null, 2) + "\n",
  );
  return result;
}

export function uninstallAntigravitySkills(
  scope: "user" | "project",
  cwd = process.cwd(),
): string[] {
  const dest = getAntigravitySkillsDir(scope, cwd);
  if (!existsSync(dest)) return [];
  const removed: string[] = [];
  for (const name of readSkillsManifest(dest)) {
    const p = join(dest, name);
    if (existsSync(p)) {
      rmSync(p, { recursive: true, force: true });
      removed.push(name);
    }
  }
  rmSync(join(dest, SKILLS_MANIFEST), { force: true });
  return removed;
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
  if (scope === "user") {
    try {
      const cfg = readAntigravityMcpConfig(getAntigravityMcpConfigPath());
      mcp = Boolean(cfg.mcpServers?.[MCP_SERVER_NAME]);
    } catch {
      mcp = false;
    }
  } else {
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
  const pluginManaged = isAntigravityPluginManaged(cwd);
  const hooksPath = getAntigravityHooksJsonPath(scope, cwd);
  const mcpPath = getAntigravityMcpConfigPath();

  // Parse existing files up front so a corrupt file throws before any write.
  const existingHooks = readAntigravityHooksJson(hooksPath);
  const existingMcp =
    scope === "user" ? readAntigravityMcpConfig(mcpPath) : {};

  let mcpWritten = false;
  let hooksWritten = false;
  let mcpRepaired = false;
  let hooksRepaired = false;

  if (pluginManaged) {
    // Native plugin owns MCP + hooks + skills; clean up any redundant loose config.
    if (scope === "user" && existingMcp.mcpServers?.[MCP_SERVER_NAME]) {
      delete existingMcp.mcpServers[MCP_SERVER_NAME];
      if (Object.keys(existingMcp.mcpServers).length === 0) {
        delete existingMcp.mcpServers;
      }
      writeAntigravityMcpConfig(mcpPath, existingMcp);
      mcpWritten = true;
    }
    if (existingHooks[HOOK_BUNDLE_NAME]) {
      delete existingHooks[HOOK_BUNDLE_NAME];
      writeAntigravityHooksJson(hooksPath, existingHooks);
      hooksWritten = true;
    }
    const removed = uninstallAntigravitySkills(scope, cwd);
    return {
      mcpWritten,
      hooksWritten,
      mcpRepaired: false,
      hooksRepaired: false,
      pluginManaged: true,
      skills: { installed: [], updated: [], removed, skipped: [] },
    };
  }

  const resolved = resolvePluginCommand();

  // 1. MCP registration (user scope only — Antigravity loads mcp_config.json globally or inside plugins)
  if (scope === "user" && !opts.noMcp) {
    const servers = (existingMcp.mcpServers ?? {}) as Record<
      string,
      Record<string, unknown>
    >;
    const current = servers[MCP_SERVER_NAME];
    const currentRunnable =
      current &&
      (current.command !== AIDE_PLUGIN_BIN_NAME ||
        resolved.mcpCommand === AIDE_PLUGIN_BIN_NAME) &&
      commandIsRunnable(
        typeof current.command === "string" ? current.command : "",
        Array.isArray(current.args) ? (current.args as string[]) : [],
      );

    if (!current || !currentRunnable) {
      mcpRepaired = Boolean(current);
      servers[MCP_SERVER_NAME] = {
        ...(current?.command === AIDE_PLUGIN_BIN_NAME ? current : {}),
        command: resolved.mcpCommand,
        args: resolved.mcpArgs,
        ...(resolved.wrapperEnv ? { env: resolved.wrapperEnv } : {}),
      };
      existingMcp.mcpServers = servers;
      writeAntigravityMcpConfig(mcpPath, existingMcp);
      mcpWritten = true;
    }
  }

  // 2. Lifecycle hooks in hooks.json
  const desiredBundle = generateAntigravityHookBundle(resolved.hookPrefix);
  const currentBundle = existingHooks[HOOK_BUNDLE_NAME];
  const currentCmds = collectBundleCommands(currentBundle);
  const hasRequiredEvents =
    currentBundle &&
    (["SessionStart", "PreInvocation", "PostInvocation", "PreToolUse", "PostToolUse", "Stop"] as const).every(
      (ev) => Array.isArray(currentBundle[ev]) && currentBundle[ev]!.length > 0,
    );
  const cmdsRunnable =
    currentCmds.length > 0 && currentCmds.every(isHookCommandRunnable);

  if (!currentBundle || !hasRequiredEvents || !cmdsRunnable) {
    hooksRepaired = Boolean(currentBundle);
    existingHooks[HOOK_BUNDLE_NAME] = {
      ...(currentBundle?.enabled === false ? { enabled: false } : {}),
      ...desiredBundle,
    };
    writeAntigravityHooksJson(hooksPath, existingHooks);
    hooksWritten = true;
  }

  // 3. Bundled skills sync
  const skills = installAntigravitySkills(scope, { cwd });

  return {
    mcpWritten,
    hooksWritten,
    mcpRepaired,
    hooksRepaired,
    pluginManaged: false,
    skills,
  };
}

export function uninstallAntigravity(
  scope: "user" | "project",
  cwd = process.cwd(),
): {
  mcpRemoved: boolean;
  hooksRemoved: boolean;
  skillsRemoved: string[];
} {
  let mcpRemoved = false;
  let hooksRemoved = false;

  const hooksPath = getAntigravityHooksJsonPath(scope, cwd);
  const hooks = readAntigravityHooksJson(hooksPath);

  if (scope === "user") {
    const mcpPath = getAntigravityMcpConfigPath();
    if (existsSync(mcpPath)) {
      const mcp = readAntigravityMcpConfig(mcpPath);
      if (mcp.mcpServers?.[MCP_SERVER_NAME]) {
        delete mcp.mcpServers[MCP_SERVER_NAME];
        if (Object.keys(mcp.mcpServers).length === 0) {
          delete mcp.mcpServers;
        }
        writeAntigravityMcpConfig(mcpPath, mcp);
        mcpRemoved = true;
      }
    }
  }

  if (hooks[HOOK_BUNDLE_NAME]) {
    delete hooks[HOOK_BUNDLE_NAME];
    if (Object.keys(hooks).length === 0) {
      rmSync(hooksPath, { force: true });
    } else {
      writeAntigravityHooksJson(hooksPath, hooks);
    }
    hooksRemoved = true;
  }

  const skillsRemoved = uninstallAntigravitySkills(scope, cwd);
  return { mcpRemoved, hooksRemoved, skillsRemoved };
}
