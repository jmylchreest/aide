/**
 * Codex CLI configuration generator.
 *
 * Generates .codex/config.toml (MCP server) and .codex/hooks.json
 * for integrating aide with Codex CLI.
 */

import {
  existsSync,
  mkdirSync,
  readFileSync,
} from "fs";
import { execFileSync } from "node:child_process";
import { dirname, join, resolve } from "path";
import { fileURLToPath } from "url";
import { codexEnvOverlay, codexOverlayProblem, getCodexGlobalConfigDir, isAideHookCommand } from "../lib/codex-home.js";
import { getRunningPluginVersion } from "../lib/plugin-version.js";
import { homedir } from "os";
import * as TOML from "smol-toml";
import { packageLauncher, quoteArgument } from "../lib/release-launcher.js";
import { writeSetting } from "./dev-settings.js";
import { BACKGROUND_HOOKS, BACKGROUND_HOOK_TIMEOUT_SECONDS, CODEX_TOOL_MATCHERS, PREVIOUS_PATCH_MATCHERS } from "../lib/hook-policy.js";
import {
  configuredContextBudget,
  DEFAULT_CONTEXT_BUDGET,
} from "../core/context-budget.js";
import {
  commandIsRunnable,
  isTable,
  removeSyncedSkills,
  syncSkillsDir,
  type SkillsSyncResult,
} from "./skills-sync.js";

const MCP_SERVER_NAME = "aide";
const AIDE_PLUGIN_BIN_NAME = "aide-plugin";

// A bare bunx cache can outlive the installer and lack new hooks or MCP tools.
// The explicit package-and-binary form identifies pins we own on the next
// upgrade. Keep users' direct @version commands pinned to their chosen version.
const MANAGED_HOOK = /^bunx --bun --package @jmylchreest\/aide-plugin@\d+\.\d+\.\d+ aide-plugin hook /;
const BARE_HOOK = /^bunx (?:-y )?@jmylchreest\/aide-plugin hook /;

function managedPackageLauncher() {
  const version = getRunningPluginVersion();
  if (version && /^\d+\.\d+\.\d+$/.test(version)) return packageLauncher(version);
}

export function managedCodexServer(server: Record<string, unknown>): boolean {
  const args = server.args;
  if (server.url) return false;
  if (!Array.isArray(args)) return false;
  if (server.command === "aide-plugin") return args[0] === "mcp";
  if (server.command === "bun" && args[1] === "mcp")
    return args[0] === resolve(dirname(fileURLToPath(import.meta.url)), "../../bin/aide-wrapper.ts");
  return managedMcpIndex(server) !== undefined;
}

function managedMcpIndex(server: Record<string, unknown>): number | undefined {
  const args = server.args;
  if (server.command !== "bunx" || !Array.isArray(args)) return;
  const offset = args[0] === "-y" ? 1 : 0;
  if (args[offset] === "@jmylchreest/aide-plugin" && args[offset+1] === "mcp") return offset;
  if (args[0] === "--bun" && args[1] === "--package" &&
      /^@jmylchreest\/aide-plugin@\d+\.\d+\.\d+$/.test(args[2]) &&
      args[3] === "aide-plugin" && args[4] === "mcp") return 2;
}

// Match argv boundaries exactly. Arguments following "mcp" belong to the user.
export function refreshPackageMcp(server: Record<string, unknown>, next: string[]): boolean {
  const index = managedMcpIndex(server);
  if (index === undefined || !Array.isArray(server.args)) return false;
  if (index === 2 && server.args[index] === next[2]) return false;
  server.args = [...next, ...server.args.slice(index === 2 ? 5 : index+2)];
  return true;
}

/** Runnability check for a hooks.json command string (space-separated). */
function isHookCommandRunnable(command: string): boolean {
  const parts = command.split(" ").filter(Boolean);
  return commandIsRunnable(parts[0] ?? "", parts.slice(1));
}

/** Always use the exact installer release, independent of the caller's PATH. */
function resolvePluginCommand(launcher: ReturnType<typeof managedPackageLauncher>): { bin: string; hookPrefix: string; mcpCommand: string; mcpArgs: string[]; wrapperEnv?: Record<string, string> } {
  if (launcher) return { bin: "bunx", ...launcher };

  // Fallback: use bun with full path to the wrapper/CLI
  const thisDir = dirname(fileURLToPath(import.meta.url));
  const pluginRoot = resolve(thisDir, "..", "..");
  const cliPath = join(pluginRoot, "src", "cli", "index.ts");
  const wrapperPath = join(pluginRoot, "bin", "aide-wrapper.ts");

  return {
    bin: `bun ${cliPath}`,
    hookPrefix: "bun " + quoteArgument(cliPath) + " hook",
    mcpCommand: "bun",
    mcpArgs: [wrapperPath, "mcp"],
    wrapperEnv: { AIDE_PLUGIN_ROOT: pluginRoot },
  };
}

// =============================================================================
// Config paths
// =============================================================================

export { getCodexGlobalConfigDir, isAideHookCommand };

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

function checkCodexOverlay(scope: "user" | "project", proposed: CodexTomlConfig): void {
  const project = scope === "project" ? proposed : readCodexToml(getCodexConfigTomlPath("project"));
  if (!codexEnvOverlay(project.mcp_servers?.aide)) return;
  const user = scope === "user" ? proposed : readCodexToml(getCodexConfigTomlPath("user"));
  const problem = codexOverlayProblem(project.mcp_servers?.aide, user.mcp_servers?.aide);
  if (problem) throw new Error(problem);
}

function writeCodexToml(path: string, config: CodexTomlConfig): void {
  const dir = dirname(path);
  mkdirSync(dir, { recursive: true });
  writeSetting(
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
  additionalContextLimit?: number;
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
  const owned = new Set(Object.values(generateHooksJson("aide-plugin hook").hooks)
    .flatMap(groups => groups.flatMap(group => group.hooks.map(hook => hook.command.split(" ").at(-1)))));
  const remove = (command:string) => {
    if (!isAideHookCommand(command) || !owned.has(command.split(" ").at(-1))) return false;
    if (command.startsWith("bun ")) {
      const cli = resolve(dirname(fileURLToPath(import.meta.url)), "../cli/index.ts");
      return [cli,quoteArgument(cli)].some(path => command.startsWith("bun " + path + " hook "));
    }
    return /^(?:aide-plugin hook |bunx (?:-y )?@jmylchreest\/aide-plugin hook |bunx --bun --package )/.test(command);
  };
  let changed = false;
  for (const [event, groups] of Object.entries(config.hooks)) {
    const remaining = groups.flatMap((group) => {
      const hooks = group.hooks.filter((hook) => !remove(hook.command));
      if (hooks.length === group.hooks.length) return [group];
      changed = true;
      return hooks.length ? [{ ...group, hooks }] : [];
    });
    if (groups.length && !remaining.length) delete config.hooks[event];
    else config.hooks[event] = remaining;
  }
  return changed;
}

// Compare installed commands without changing a working launcher or package pin.
function policyCommand(command: string, prefix: string): string {
  if (MANAGED_HOOK.test(command)) return command.replace(MANAGED_HOOK, () => prefix + " ");
  return command?.replace(
    /^bunx (?:-y )?@jmylchreest\/aide-plugin(?:@\S+)? hook /,
    () => prefix + " ",
  );
}

// Upgrade only known AIDE matchers. Keep the order of commands in
// shared groups, as well as any user-assigned matchers or timeout overrides.
function narrowToolHooks(config: CodexHooksJson, prefix: string): boolean {
  let changed = false;
  for (const event of ["PreToolUse", "PostToolUse"]) {
    const groups = config.hooks[event];
    if (!groups) continue;
    config.hooks[event] = groups.flatMap((group) => {
      if (!group.hooks.length) return [group];
      const split: CodexHookMatcher[] = [];
      for (const hook of group.hooks) {
        const command = policyCommand(hook.command, prefix);
        const name = command?.startsWith(prefix + " ") ? command.slice(prefix.length + 1) : "";
        const old = PREVIOUS_PATCH_MATCHERS.get(name);
        if (group.matcher !== "*" && (!old || group.matcher !== old.source)) {
          split.push({ ...group, hooks: [hook] });
          continue;
        }
        // 0.4.3 ran this synchronous no-op on every tool completion.
        if (event === "PostToolUse" && hook.type === "command" && name === "context-pruning") {
          changed = true;
          continue;
        }
        const matcher = CODEX_TOOL_MATCHERS.get(name)?.source ?? "*";
        if (matcher !== group.matcher) changed = true;
        const last = split.at(-1);
        if (last?.matcher === matcher) last.hooks.push(hook);
        else split.push({ ...group, matcher, hooks: [hook] });
      }
      return split.every(g => g.matcher === group.matcher) ? [group] : split;
    });
  }
  return changed;
}

export function generateHooksJson(hookPrefix: string, cwd?: string, ceiling?: number): CodexHooksJson {
  // Codex applies this per command. Zero disables its safety limit entirely,
  // so keep a finite ceiling even when memory selection is unbounded.
  const additionalContextLimit =
    ceiling || configuredContextBudget(cwd) || DEFAULT_CONTEXT_BUDGET;
  const config: CodexHooksJson = {
    hooks: {
      SessionStart: [
        {
          matcher: "*",
          hooks: [
            {
              type: "command",
              command: `${hookPrefix} session-start`,
              additionalContextLimit,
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
              additionalContextLimit,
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
              additionalContextLimit,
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
              additionalContextLimit,
              timeout: 3,
            },
            {
              type: "command",
              command: `${hookPrefix} pre-tool-enforcer`,
              additionalContextLimit,
              timeout: 3,
            },
            {
              type: "command",
              command: `${hookPrefix} context-guard`,
              additionalContextLimit,
              timeout: 2,
            },
            {
              type: "command",
              command: `${hookPrefix} search-enrichment`,
              additionalContextLimit,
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
              command: `${hookPrefix} post-tool-tracker`,
              timeout: 3,
            },
            {
              type: "command",
              command: `${hookPrefix} comment-checker`,
              additionalContextLimit,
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
  narrowToolHooks(config, hookPrefix);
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
export type CodexSkillsResult = SkillsSyncResult;

/**
 * Sync bundled skills into the Codex skills directory.
 * Skills we previously copied (per the manifest) are updated or removed to
 * match the bundle; directories we don't own are skipped, never overwritten.
 */
export function installCodexSkills(
  scope: "user" | "project",
  paths: { source?: string; destination?: string } = {},
): CodexSkillsResult {
  const dest = paths.destination ?? getCodexSkillsDir(scope);
  return syncSkillsDir(dest, paths.source);
}

/** Remove every skill listed in the manifest, plus the manifest itself. */
export function uninstallCodexSkills(scope: "user" | "project"): string[] {
  return removeSyncedSkills(getCodexSkillsDir(scope));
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

// Consult the host for the enabled version. Scanning cache directories can
// accidentally pick an older or a disabled installation after an upgrade.
export function bundledCodexHooks(home = getCodexGlobalConfigDir()): boolean {
  try {
    const { installed } = JSON.parse(execFileSync("codex", ["plugin", "list", "--json"], {
      env: { ...process.env, CODEX_HOME: home }, encoding: "utf8",
      timeout: 10_000, stdio: ["ignore", "pipe", "pipe"],
    }));
    return installed.some((p: Record<string, string | boolean>) =>
      p.name === "aide" && p.enabled && typeof p.marketplaceName === "string" &&
      typeof p.version === "string" && existsSync(join(home, "plugins", "cache",
        p.marketplaceName, "aide", p.version, "hooks", "hooks.json")));
  } catch {
    return false;
  }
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
  if (existsSync(join(dirname(configPath), "aide-dev-toggle", "state.json")))
    throw new Error("Restore Codex production settings before installing a release.");
  const launcher = managedPackageLauncher();
  const packagePrefix = launcher?.hookPrefix;
  const resolved = resolvePluginCommand(launcher);
  let configChanged = false;

  // Enable hooks feature flag (required for Codex to process hooks.json).
  // Codex renamed [features].codex_hooks to [features].hooks and warns on
  // the old name, so migrate it away if present.
  const features = (config.features || {}) as Record<string, unknown>;
  if ("codex_hooks" in features) {
    features.hooks ??= features.codex_hooks;
    delete features.codex_hooks;
    config.features = features;
    configChanged = true;
  }
  if (features.hooks === undefined) {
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
    if (existingMcp && existingMcp.enabled !== false && managedCodexServer(existingMcp)) {
      delete mcpServers[MCP_SERVER_NAME];
      if (Object.keys(mcpServers).length === 0) {
        delete config.mcp_servers;
      } else {
        config.mcp_servers = mcpServers;
      }
      configChanged = true;
    }
  } else if (existingMcp && launcher && refreshPackageMcp(existingMcp, launcher.mcpArgs)) {
    mcpRepaired = true;
    configChanged = true;
  } else {
    const existingMcpRunnable =
      existingMcp &&
      (existingMcp.command !== AIDE_PLUGIN_BIN_NAME || resolved.mcpCommand === AIDE_PLUGIN_BIN_NAME) &&
      commandIsRunnable(
        typeof existingMcp.command === "string" ? existingMcp.command : "",
        Array.isArray(existingMcp.args) ? (existingMcp.args as string[]) : [],
      );

    if (!existingMcp || (!existingMcpRunnable && managedCodexServer(existingMcp))) {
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

  // Check the proposed state before probing Codex. A bootstrap failure looks
  // like absent bundled hooks and would otherwise install duplicates.
  checkCodexOverlay(scope, config);

  const existingHooks = readCodexHooks(hooksPath);
  const inline = config.hooks as CodexHooksJson["hooks"] | undefined;
  if (inline && Object.values(inline).some(groups => Array.isArray(groups) &&
      groups.some(group => group.hooks?.some((hook: {command?: string}) => isAideHookCommand(hook.command))))) {
    throw new Error("Inline AIDE hooks already exist in config.toml. Choose one hook source before installing.");
  }
  if (pluginManaged && bundledCodexHooks()) {
    const loose = Object.values(existingHooks.hooks).flat().some(g => g.hooks.some(h => isAideHookCommand(h.command)));
    if (loose || existingMcp) throw new Error(
      "Codex supplies bundled AIDE hooks. Review /hooks, remove the standalone installation and trust the plugin hooks once. No changes made.");
    return { configWritten: false, hooksWritten: false, mcpRepaired: false, hooksRepaired: false,
      pluginManaged, mcpManaged, skills: {installed: [], updated: [], removed: [], skipped: []} };
  }

  // Drop only broken managed commands. Preserve unrelated handlers and pins.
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
  for (const [event, groups] of Object.entries(existingHooks.hooks)) {
    existingHooks.hooks[event] = groups.filter(group => {
      group.hooks = group.hooks.filter(hook => {
        // Codex reports failed tool calls through PostToolUse. Remove only
        // our old wildcard registration for the unsupported event.
        if (event === "PostToolUseFailure" && (group.matcher ?? "*") === "*" &&
            (BARE_HOOK.test(hook.command) || MANAGED_HOOK.test(hook.command) ||
              hook.command === "aide-plugin hook tool-observe") &&
            hook.command.endsWith(" hook tool-observe")) {
          hooksRepaired = true;
          return false;
        }
        if (!isAideHookCommand(hook.command) || isHookCommandRunnable(hook.command)) return true;
        hooksRepaired = true;
        return false;
      });
      return group.hooks.length > 0;
    });
  }

  if (existingHooks.hooks.PostToolUseFailure?.length === 0 && hooksRepaired)
    delete existingHooks.hooks.PostToolUseFailure;
  const generated = generateHooksJson(
    resolved.hookPrefix,
    scope === "project" ? process.cwd() : undefined,
  ).hooks;
  let policyChanged = narrowToolHooks(existingHooks, resolved.hookPrefix);
  // Refresh policies in place so user commands, matchers and timeouts survive.
  for (const [event, matchers] of Object.entries(existingHooks.hooks)) {
    const handlers = generated[event]?.flatMap((group) => group.hooks);
    for (const matcher of matchers) {
      for (const hook of matcher.hooks ?? []) {
        const current = policyCommand(hook.command, resolved.hookPrefix);
        const command = current === `${resolved.hookPrefix} hud-updater`
          ? `${resolved.hookPrefix} post-tool-tracker`
          : current;
        const handler = handlers?.find((entry) => entry.command === command);
        const limit = handler?.additionalContextLimit;
        if (
          hook.type === "command" &&
          limit !== undefined &&
          hook.additionalContextLimit !== limit
        ) {
          hook.additionalContextLimit = limit;
          policyChanged = true;
        }
        if (hook.type === "command" && handler) {
          const managed = MANAGED_HOOK.test(hook.command) || BARE_HOOK.test(hook.command);
          const next = managed && packagePrefix
            ? packagePrefix + command.slice(resolved.hookPrefix.length)
            : hook.command === current ? command : hook.command;
          if (next !== hook.command) {
            hook.command = next;
            hooksRepaired = true;
          }
        }
        const name = hook.command?.trim().split(/\s+/).at(-1) ?? "";
        if (!isAideHookCommand(hook.command) || !BACKGROUND_HOOKS.has(name)) continue;
        if (hook.async !== true || (hook.timeout ?? 0) < BACKGROUND_HOOK_TIMEOUT_SECONDS) {
          hook.async = true;
          hook.timeout = Math.max(hook.timeout ?? 0, BACKGROUND_HOOK_TIMEOUT_SECONDS);
          policyChanged = true;
        }
      }
    }
  }

  // An older installation may already have the event, but only some
  // of its handlers. Treat user matchers as covering their chosen command.
  for (const [event, groups] of Object.entries(generated)) {
    const existing = new Set((existingHooks.hooks[event] ?? []).flatMap(group =>
      group.hooks.filter(hook => isAideHookCommand(hook.command))
        .map(hook => hook.command.split(" ").at(-1))));
    for (const group of groups) {
      const missing = group.hooks.filter(hook => !existing.has(hook.command.split(" ").at(-1)));
      if (!missing.length) continue;
      (existingHooks.hooks[event] ??= []).push({...group,hooks:missing});
      policyChanged = true;
    }
  }
  if (configChanged) {
    writeCodexToml(configPath, config);
    configWritten = true;
  }

  if (policyChanged || hooksRepaired) {
    const dir = dirname(hooksPath);
    mkdirSync(dir, { recursive: true });
    writeSetting(hooksPath, JSON.stringify(existingHooks, null, 2) + "\n");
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
  if (existsSync(join(dirname(configPath), "aide-dev-toggle", "state.json")))
    throw new Error("Restore Codex production settings before uninstalling.");
  let configRemoved = false;

  const hooks = readCodexHooks(hooksPath);

  // Remove aide MCP server from config.toml
  if (existsSync(configPath)) {
    const config = readCodexToml(configPath);
    const mcpServers = (config.mcp_servers || {}) as Record<
      string,
      Record<string, unknown>
    >;

    if (mcpServers[MCP_SERVER_NAME] && mcpServers[MCP_SERVER_NAME].enabled !== false && managedCodexServer(mcpServers[MCP_SERVER_NAME])) {
      delete mcpServers[MCP_SERVER_NAME];
      if (Object.keys(mcpServers).length === 0) {
        delete config.mcp_servers;
      } else {
        config.mcp_servers = mcpServers;
      }
      if (scope === "user") checkCodexOverlay(scope, config);
      writeCodexToml(configPath, config);
      configRemoved = true;
    }
  }

  const hooksRemoved = removeAideHooks(hooks);
  if (hooksRemoved) {
    writeSetting(hooksPath, JSON.stringify(hooks, null, 2) + "\n");
  }

  const skillsRemoved = uninstallCodexSkills(scope);

  return { configRemoved, hooksRemoved, skillsRemoved };
}

export function isCodexConfigured(scope: "user" | "project"): {
  mcp: boolean;
  hooks: boolean;
  overlayProblem?: string;
} {
  const configPath = getCodexConfigTomlPath(scope);
  const hooksPath = getCodexHooksJsonPath(scope);

  const server = readCodexToml(configPath).mcp_servers?.aide;
  const overlay = scope === "project" && codexEnvOverlay(server);
  const mcp = server !== undefined && !overlay;
  const overlayProblem = overlay
    ? codexOverlayProblem(server, readCodexToml(getCodexConfigTomlPath("user")).mcp_servers?.aide)
    : undefined;

  const hooks = readCodexHooks(hooksPath).hooks.SessionStart?.some((group) =>
    group.hooks.some((hook) => isAideHookCommand(hook.command)),
  ) ?? false;

  return overlayProblem ? { mcp, hooks, overlayProblem } : { mcp, hooks };
}
