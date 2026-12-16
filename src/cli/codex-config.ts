/**
 * Codex CLI configuration generator.
 *
 * Generates .codex/config.toml (MCP server) and .codex/hooks.json
 * for integrating aide with Codex CLI.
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
} from "fs";
import { dirname, join, resolve } from "path";
import { fileURLToPath } from "url";
import { getCodexGlobalConfigDir } from "../lib/codex-home.js";
import { homedir } from "os";
import * as TOML from "smol-toml";
import whichSync from "which";
import { BACKGROUND_HOOKS, BACKGROUND_HOOK_TIMEOUT_SECONDS } from "../lib/hook-policy.js";

const MCP_SERVER_NAME = "aide";
const AIDE_PLUGIN_BIN_NAME = "aide-plugin";

// Package runners add node_modules/.bin to PATH only for their child process.
function isPackageRunnerShim(path: string): boolean {
  return /[\\/]node_modules[\\/]\.bin[\\/]/i.test(path);
}

/** Check if a hook command belongs to aide (matches both global install and local dev paths). */
export function isAideHookCommand(command?: string): boolean {
  if (!command) return false;
  return command.includes(AIDE_PLUGIN_BIN_NAME) || /index\.ts["']? hook/.test(command);
}

/**
 * Check that a configured command can actually run: the binary resolves on
 * PATH, and if it's a script runner pointed at an absolute path, that path
 * still exists. Catches configs left behind by an uninstalled global
 * `aide-plugin` or a moved dev checkout.
 */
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

/** Runnability check for a hooks.json command string (space-separated). */
function isHookCommandRunnable(command: string): boolean {
  const parts = command.split(" ").filter(Boolean);
  return commandIsRunnable(parts[0] ?? "", parts.slice(1));
}

/**
 * Resolve the command prefix for hook/mcp commands.
 *
 * Use bunx for package-runner shims and the executable for global installs.
 * Otherwise fall back to `bun <path-to-cli>` for local dev.
 */
function resolvePluginCommand(): { bin: string; hookPrefix: string; mcpCommand: string; mcpArgs: string[]; wrapperEnv?: Record<string, string> } {
  try {
    const resolved = whichSync.sync(AIDE_PLUGIN_BIN_NAME, { nothrow: true });
    if (resolved && isPackageRunnerShim(resolved)) {
      const args = ["-y", "@jmylchreest/aide-plugin"];
      return {
        bin: "bunx",
        hookPrefix: `bunx ${args.join(" ")} hook`,
        mcpCommand: "bunx",
        mcpArgs: [...args, "mcp"],
      };
    }
    if (resolved) {
      return {
        bin: AIDE_PLUGIN_BIN_NAME,
        hookPrefix: `${AIDE_PLUGIN_BIN_NAME} hook`,
        mcpCommand: AIDE_PLUGIN_BIN_NAME,
        mcpArgs: ["mcp"],
      };
    }
  } catch { /* not on PATH */ }

  // Fallback: use bun with full path to the wrapper/CLI
  const thisDir = dirname(fileURLToPath(import.meta.url));
  const pluginRoot = resolve(thisDir, "..", "..");
  const cliPath = join(pluginRoot, "src", "cli", "index.ts");
  const wrapperPath = join(pluginRoot, "bin", "aide-wrapper.ts");

  return {
    bin: `bun ${cliPath}`,
    hookPrefix: `bun ${cliPath} hook`,
    mcpCommand: "bun",
    mcpArgs: [wrapperPath, "mcp"],
    wrapperEnv: { AIDE_PLUGIN_ROOT: pluginRoot },
  };
}

// =============================================================================
// Config paths
// =============================================================================

export { getCodexGlobalConfigDir };

export function getCodexProjectConfigDir(cwd?: string): string {
  return join(cwd || process.cwd(), ".codex");
}

export function getCodexConfigTomlPath(scope: "user" | "project"): string {
  const dir =
    scope === "user"
      ? getCodexGlobalConfigDir()
      : getCodexProjectConfigDir();
  return join(dir, "config.toml");
}

export function getCodexHooksJsonPath(scope: "user" | "project"): string {
  const dir =
    scope === "user"
      ? getCodexGlobalConfigDir()
      : getCodexProjectConfigDir();
  return join(dir, "hooks.json");
}

/**
 * Codex discovers skills from `.agents/skills` (walking up from cwd) and
 * `~/.agents/skills` — NOT from ~/.codex/. See
 * https://developers.openai.com/codex/skills
 */
export function getCodexSkillsDir(scope: "user" | "project"): string {
  const base = scope === "user" ? homedir() : process.cwd();
  return join(base, ".agents", "skills");
}

// =============================================================================
// TOML config read/write
// =============================================================================

interface CodexTomlConfig {
  mcp_servers?: Record<string, Record<string, unknown>>;
  [key: string]: unknown;
}

function readCodexToml(path: string): CodexTomlConfig {
  if (!existsSync(path)) return {};
  try {
    const config = TOML.parse(readFileSync(path, "utf-8"));
    for (const key of ["features", "plugins", "mcp_servers"]) {
      if (key in config && !isTable(config[key])) {
        throw new Error(`Expected a table for ${key}`);
      }
    }
    return config as CodexTomlConfig;
  } catch (cause) {
    throw new Error(`Cannot read Codex configuration at ${path}`, { cause });
  }
}

function writeCodexToml(path: string, config: CodexTomlConfig): void {
  const dir = dirname(path);
  mkdirSync(dir, { recursive: true });
  writeFileSync(
    path,
    TOML.stringify(config as Record<string, unknown>) + "\n",
  );
}

// =============================================================================
// hooks.json generation
// =============================================================================

interface CodexHookEntry {
  type: string;
  command: string;
  timeout?: number;
  async?: boolean;
  statusMessage?: string;
}

interface CodexHookMatcher {
  matcher: string;
  hooks: CodexHookEntry[];
}

interface CodexHooksJson {
  hooks: Record<string, CodexHookMatcher[]>;
}

function isTable(value: unknown): value is Record<string, unknown> {
  return !!value && typeof value === "object" && !Array.isArray(value);
}

// Parse both Codex files before changing either. An unreadable file must
// never be treated as a fresh profile or echoed back with private values.
function readCodexHooks(path: string): CodexHooksJson {
  if (!existsSync(path)) return { hooks: {} };
  try {
    const parsed: unknown = JSON.parse(readFileSync(path, "utf-8"));
    if (!isTable(parsed)) throw new Error("Expected an object");
    if (!("hooks" in parsed)) return { ...parsed, hooks: {} };
    if (!isTable(parsed.hooks)) throw new Error("Expected a hooks object");
    for (const groups of Object.values(parsed.hooks)) {
      if (!Array.isArray(groups)) throw new Error("Invalid hook groups");
      for (const group of groups) {
        if (!isTable(group) || !Array.isArray(group.hooks)) {
          throw new Error("Invalid hook group");
        }
        for (const hook of group.hooks) {
          if (!isTable(hook) || ("command" in hook && typeof hook.command !== "string")) {
            throw new Error("Invalid hook entry");
          }
        }
      }
    }
    return parsed as unknown as CodexHooksJson;
  } catch (cause) {
    throw new Error(`Cannot read Codex hooks at ${path}`, { cause });
  }
}

// Matchers can include commands from several plugins. Only drop groups
// that became empty because we removed an Aide command.
function removeAideHooks(config: CodexHooksJson): boolean {
  let changed = false;
  for (const [event, groups] of Object.entries(config.hooks)) {
    const remaining = groups.flatMap((group) => {
      const hooks = group.hooks.filter((hook) => !isAideHookCommand(hook.command));
      if (hooks.length === group.hooks.length) return [group];
      changed = true;
      return hooks.length ? [{ ...group, hooks }] : [];
    });
    if (groups.length && !remaining.length) delete config.hooks[event];
    else config.hooks[event] = remaining;
  }
  return changed;
}

export function generateHooksJson(hookPrefix: string): CodexHooksJson {
  const config: CodexHooksJson = {
    hooks: {
      SessionStart: [
        {
          matcher: "*",
          hooks: [
            {
              type: "command",
              command: `${hookPrefix} session-start`,
              timeout: 60,
              statusMessage: "Initializing aide session",
            },
            {
              type: "command",
              command: `${hookPrefix} usage-catchup`,
              timeout: 3,
            },
          ],
        },
      ],
      SubagentStart: [
        {
          matcher: "*",
          hooks: [
            {
              type: "command",
              command: `${hookPrefix} subagent-tracker`,
              timeout: 30,
              statusMessage: "Initializing aide subagent",
            },
          ],
        },
      ],
      PreCompact: [
        {
          matcher: "*",
          hooks: [
            {
              type: "command",
              command: `${hookPrefix} pre-compact`,
              timeout: 10,
            },
          ],
        },
      ],
      PostCompact: [
        {
          matcher: "*",
          hooks: [
            {
              type: "command",
              command: `${hookPrefix} post-compact`,
              timeout: 10,
            },
          ],
        },
      ],
      UserPromptSubmit: [
        {
          matcher: "*",
          hooks: [
            {
              type: "command",
              command: `${hookPrefix} skill-injector`,
              timeout: 5,
              statusMessage: "Matching aide skills",
            },
            {
              type: "command",
              command: `${hookPrefix} usage-catchup`,
              timeout: 3,
            },
          ],
        },
      ],
      PreToolUse: [
        {
          matcher: "*",
          hooks: [
            {
              type: "command",
              command: `${hookPrefix} tool-tracker`,
              timeout: 2,
            },
            {
              type: "command",
              command: `${hookPrefix} write-guard`,
              timeout: 3,
            },
            {
              type: "command",
              command: `${hookPrefix} pre-tool-enforcer`,
              timeout: 3,
            },
            {
              type: "command",
              command: `${hookPrefix} context-guard`,
              timeout: 2,
            },
            {
              type: "command",
              command: `${hookPrefix} search-enrichment`,
              timeout: 3,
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
              command: `${hookPrefix} tool-observe`,
              timeout: 3,
            },
            {
              type: "command",
              command: `${hookPrefix} hud-updater`,
              timeout: 3,
            },
            {
              type: "command",
              command: `${hookPrefix} comment-checker`,
              timeout: 3,
            },
            {
              type: "command",
              command: `${hookPrefix} context-pruning`,
              timeout: 3,
            },
          ],
        },
      ],
      // Failed tool calls arrive on a separate event (PostToolUse fires on
      // success only); route them to tool-observe so the friction detector
      // sees the failure. Same script — it reads the top-level error fields.
      PostToolUseFailure: [
        {
          matcher: "*",
          hooks: [
            {
              type: "command",
              command: `${hookPrefix} tool-observe`,
              timeout: 3,
            },
          ],
        },
      ],
      Stop: [
        {
          matcher: "*",
          hooks: [
            {
              type: "command",
              command: `${hookPrefix} persistence`,
              timeout: 5,
            },
            {
              type: "command",
              command: `${hookPrefix} session-summary`,
              timeout: 10,
            },
            {
              type: "command",
              command: `${hookPrefix} agent-cleanup`,
              timeout: 5,
            },
            {
              type: "command",
              command: `${hookPrefix} session-end`,
              timeout: 10,
            },
          ],
        },
      ],
    },
  };
  for (const matchers of Object.values(config.hooks)) {
    for (const matcher of matchers) {
      for (const hook of matcher.hooks) {
        if (BACKGROUND_HOOKS.has(hook.command.slice(hookPrefix.length + 1))) {
          hook.async = true;
          hook.timeout = BACKGROUND_HOOK_TIMEOUT_SECONDS;
        }
      }
    }
  }
  return config;
}

// =============================================================================
// Skills
// =============================================================================

/**
 * Codex discovers skills natively from its skills/ directory (SKILL.md
 * format — the same format aide's bundled skills already use). We copy the
 * bundled skills there and track what we copied in a manifest, so uninstall
 * and re-sync never touch skills the user created themselves.
 */
const SKILLS_MANIFEST = ".aide-skills.json";

export interface CodexSkillsResult {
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

/** Deep-compare two directories by structure and file content. */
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

/**
 * Sync bundled skills into the Codex skills directory.
 * Skills we previously copied (per the manifest) are updated or removed to
 * match the bundle; directories we don't own are skipped, never overwritten.
 */
export function installCodexSkills(
  scope: "user" | "project",
  paths: { source?: string; destination?: string } = {},
): CodexSkillsResult {
  const result: CodexSkillsResult = {
    installed: [],
    updated: [],
    removed: [],
    skipped: [],
  };
  const src = paths.source ?? getBundledSkillsDir();
  if (!src) return result;

  const dest = paths.destination ?? getCodexSkillsDir(scope);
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

  // Skills we own that no longer ship in the bundle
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

/** Remove every skill listed in the manifest, plus the manifest itself. */
export function uninstallCodexSkills(scope: "user" | "project"): string[] {
  const dest = getCodexSkillsDir(scope);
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
// Install / uninstall
// =============================================================================

// Dev mode keeps plugin skills enabled while a direct launcher replaces
// just the bundled MCP server. Multiple marketplaces may supply either.
export function codexPluginOwnership(): { skills: boolean; mcp: boolean } {
  const { plugins } = readCodexToml(getCodexConfigTomlPath("user"));
  let skills = false;
  for (const [key, plugin] of Object.entries(isTable(plugins) ? plugins : {})) {
    if (!key.startsWith("aide@") || !isTable(plugin) || plugin.enabled === false) continue;
    skills = true;
    const servers = plugin.mcp_servers;
    if (servers !== undefined && !isTable(servers)) continue;
    const server = servers?.aide;
    if (server === undefined || (isTable(server) && server.enabled !== false)) {
      return { skills, mcp: true };
    }
  }
  return { skills, mcp: false };
}

export function isCodexPluginManaged(): boolean {
  return codexPluginOwnership().skills;
}

export function installCodex(scope: "user" | "project"): {
  configWritten: boolean;
  hooksWritten: boolean;
  mcpRepaired: boolean;
  hooksRepaired: boolean;
  pluginManaged: boolean;
  mcpManaged: boolean;
  skills: CodexSkillsResult;
} {
  const configPath = getCodexConfigTomlPath(scope);
  const hooksPath = getCodexHooksJsonPath(scope);
  let configWritten = false;
  let hooksWritten = false;

  const config = readCodexToml(configPath);
  const resolved = resolvePluginCommand();
  let configChanged = false;

  // Enable hooks feature flag (required for Codex to process hooks.json).
  // Codex renamed [features].codex_hooks to [features].hooks and warns on
  // the old name, so migrate it away if present.
  const features = (config.features || {}) as Record<string, unknown>;
  if ("codex_hooks" in features) {
    delete features.codex_hooks;
    config.features = features;
    configChanged = true;
  }
  if (!features.hooks) {
    features.hooks = true;
    config.features = features;
    configChanged = true;
  }

  // Add aide MCP server — or repair an entry whose command no longer runs
  // (e.g. a globally-installed aide-plugin that has since been removed).
  // When the Codex plugin manages aide, the plugin provides the MCP server,
  // so an entry here would collide with it by name — remove instead.
  const { skills: pluginManaged, mcp: mcpManaged } = codexPluginOwnership();
  const mcpServers = (config.mcp_servers || {}) as Record<
    string,
    Record<string, unknown>
  >;

  let mcpRepaired = false;
  const existingMcp = mcpServers[MCP_SERVER_NAME];

  if (mcpManaged) {
    if (existingMcp) {
      delete mcpServers[MCP_SERVER_NAME];
      if (Object.keys(mcpServers).length === 0) {
        delete config.mcp_servers;
      } else {
        config.mcp_servers = mcpServers;
      }
      configChanged = true;
    }
  } else {
    const existingMcpRunnable =
      existingMcp &&
      (existingMcp.command !== AIDE_PLUGIN_BIN_NAME || resolved.mcpCommand === AIDE_PLUGIN_BIN_NAME) &&
      commandIsRunnable(
        typeof existingMcp.command === "string" ? existingMcp.command : "",
        Array.isArray(existingMcp.args) ? (existingMcp.args as string[]) : [],
      );

    if (!existingMcp || !existingMcpRunnable) {
      mcpRepaired = Boolean(existingMcp);
      mcpServers[MCP_SERVER_NAME] = {
        ...(existingMcp?.command === AIDE_PLUGIN_BIN_NAME ? existingMcp : {}),
        command: resolved.mcpCommand,
        args: resolved.mcpArgs,
        ...(resolved.wrapperEnv ? { env: resolved.wrapperEnv } : {}),
      };
      config.mcp_servers = mcpServers;
      configChanged = true;
    }
  }

  const existingHooks = readCodexHooks(hooksPath);

  // If any existing aide hook command no longer runs, strip all aide hooks
  // so the block below regenerates them with the freshly resolved prefix.
  let hooksRepaired = false;
  // Repair the launcher in place so custom matchers and timeouts survive.
  if (resolved.mcpCommand !== AIDE_PLUGIN_BIN_NAME) {
    for (const matcher of Object.values(existingHooks.hooks).flat()) {
      for (const hook of matcher.hooks ?? []) {
        if (hook.command?.startsWith("aide-plugin hook ")) {
          hook.command = hook.command.replace("aide-plugin hook", () => resolved.hookPrefix);
          hooksRepaired = true;
        }
      }
    }
  }
  const aideCommands = Object.values(existingHooks.hooks)
    .flat()
    .flatMap((m) => m.hooks ?? [])
    .map((h) => h.command)
    .filter(isAideHookCommand);
  if (
    aideCommands.length > 0 &&
    aideCommands.some((c) => !isHookCommandRunnable(c))
  ) {
    hooksRepaired = true;
    removeAideHooks(existingHooks);
  }

  const hasAideHook = (event: string) =>
    existingHooks.hooks[event]?.some((m) =>
      m.hooks?.some((h) => isAideHookCommand(h.command)),
    ) ?? false;
  const missingEvents = Object.entries(
    generateHooksJson(resolved.hookPrefix).hooks,
  ).filter(([event]) => !hasAideHook(event));

  // Existing installations already have these events, so merely adding missing
  // groups leaves their observation handlers blocking forever. Upgrade only
  // aide's observation entries and preserve commands, matchers and user hooks.
  let backgroundHooksChanged = false;
  for (const matchers of Object.values(existingHooks.hooks)) {
    for (const matcher of matchers) {
      for (const hook of matcher.hooks ?? []) {
        const name = hook.command?.trim().split(/\s+/).at(-1) ?? "";
        if (!isAideHookCommand(hook.command) || !BACKGROUND_HOOKS.has(name)) continue;
        if (hook.async !== true || (hook.timeout ?? 0) < BACKGROUND_HOOK_TIMEOUT_SECONDS) {
          hook.async = true;
          hook.timeout = Math.max(hook.timeout ?? 0, BACKGROUND_HOOK_TIMEOUT_SECONDS);
          backgroundHooksChanged = true;
        }
      }
    }
  }

  if (configChanged) {
    writeCodexToml(configPath, config);
    configWritten = true;
  }

  if (missingEvents.length > 0 || backgroundHooksChanged || hooksRepaired) {
    const dir = dirname(hooksPath);
    mkdirSync(dir, { recursive: true });

    for (const [event, matchers] of missingEvents) {
      (existingHooks.hooks[event] ??= []).push(...matchers);
    }
    writeFileSync(hooksPath, JSON.stringify(existingHooks, null, 2) + "\n");
    hooksWritten = true;
  }

  // Plugin-managed installs get skills from the plugin cache (namespaced
  // aide:<name>); loose copies in .agents/skills would duplicate them.
  const skills: CodexSkillsResult = pluginManaged
    ? {
        installed: [],
        updated: [],
        removed: uninstallCodexSkills(scope),
        skipped: [],
      }
    : installCodexSkills(scope);

  return {
    configWritten,
    hooksWritten,
    mcpRepaired,
    hooksRepaired,
    pluginManaged,
    mcpManaged,
    skills,
  };
}

export function uninstallCodex(scope: "user" | "project"): {
  configRemoved: boolean;
  hooksRemoved: boolean;
  skillsRemoved: string[];
} {
  const configPath = getCodexConfigTomlPath(scope);
  const hooksPath = getCodexHooksJsonPath(scope);
  let configRemoved = false;

  const hooks = readCodexHooks(hooksPath);

  // Remove aide MCP server from config.toml
  if (existsSync(configPath)) {
    const config = readCodexToml(configPath);
    const mcpServers = (config.mcp_servers || {}) as Record<
      string,
      Record<string, unknown>
    >;

    if (mcpServers[MCP_SERVER_NAME]) {
      delete mcpServers[MCP_SERVER_NAME];
      if (Object.keys(mcpServers).length === 0) {
        delete config.mcp_servers;
      } else {
        config.mcp_servers = mcpServers;
      }
      writeCodexToml(configPath, config);
      configRemoved = true;
    }
  }

  const hooksRemoved = removeAideHooks(hooks);
  if (hooksRemoved) {
    writeFileSync(hooksPath, JSON.stringify(hooks, null, 2) + "\n");
  }

  const skillsRemoved = uninstallCodexSkills(scope);

  return { configRemoved, hooksRemoved, skillsRemoved };
}

export function isCodexConfigured(scope: "user" | "project"): {
  mcp: boolean;
  hooks: boolean;
} {
  const configPath = getCodexConfigTomlPath(scope);
  const hooksPath = getCodexHooksJsonPath(scope);

  let mcp = false;
  if (existsSync(configPath)) {
    const config = readCodexToml(configPath);
    const mcpServers = (config.mcp_servers || {}) as Record<string, unknown>;
    mcp = MCP_SERVER_NAME in mcpServers;
  }

  const hooks = readCodexHooks(hooksPath).hooks.SessionStart?.some((group) =>
    group.hooks.some((hook) => isAideHookCommand(hook.command)),
  ) ?? false;

  return { mcp, hooks };
}
