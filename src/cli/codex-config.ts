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
  writeFileSync,
} from "fs";
import { dirname, join, resolve } from "path";
import { fileURLToPath } from "url";
import { getCodexGlobalConfigDir, isAideHookCommand } from "../lib/codex-home.js";
import { getRunningPluginVersion } from "../lib/plugin-version.js";
import { homedir } from "os";
import * as TOML from "smol-toml";
import whichSync from "which";
import { BACKGROUND_HOOKS, BACKGROUND_HOOK_TIMEOUT_SECONDS, CODEX_TOOL_MATCHERS } from "../lib/hook-policy.js";
import {
  configuredContextBudget,
  DEFAULT_CONTEXT_BUDGET,
} from "../core/context-budget.js";
import {
  commandIsRunnable,
  isPackageRunnerShim,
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
  if (version && /^\d+\.\d+\.\d+$/.test(version)) {
    const args = ["--bun", "--package", `@jmylchreest/aide-plugin@${version}`, AIDE_PLUGIN_BIN_NAME];
    return { hookPrefix: `bunx ${args.join(" ")} hook`, mcpArgs: [...args, "mcp"] };
  }
}

// Match argv boundaries exactly. Arguments following "mcp" belong to the user.
function refreshPackageMcp(server: Record<string, unknown>, next: string[]): boolean {
  const args = server.args;
  if (server.command !== "bunx" || !Array.isArray(args)) return false;
  const offset = args[0] === "-y" ? 1 : 0;
  if (args[offset] === "@jmylchreest/aide-plugin" && args[offset + 1] === "mcp") {
    server.args = [...next, ...args.slice(offset + 2)];
    return true;
  }
  if (
    args[0] === "--bun" && args[1] === "--package" &&
    typeof args[2] === "string" && /^@jmylchreest\/aide-plugin@\d+\.\d+\.\d+$/.test(args[2]) &&
    args[3] === AIDE_PLUGIN_BIN_NAME && args[4] === "mcp" && args[2] !== next[2]
  ) {
    args[2] = next[2];
    return true;
  }
  return false;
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
function resolvePluginCommand(launcher: ReturnType<typeof managedPackageLauncher>): { bin: string; hookPrefix: string; mcpCommand: string; mcpArgs: string[]; wrapperEnv?: Record<string, string> } {
  try {
    const resolved = whichSync.sync(AIDE_PLUGIN_BIN_NAME, { nothrow: true });
    if (resolved && isPackageRunnerShim(resolved) && launcher) {
      return { bin: "bunx", mcpCommand: "bunx", ...launcher };
    }
    if (resolved && !isPackageRunnerShim(resolved)) {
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

// Compare installed commands without changing a working launcher or package pin.
function policyCommand(command: string, prefix: string): string {
  if (MANAGED_HOOK.test(command)) return command.replace(MANAGED_HOOK, () => prefix + " ");
  return command?.replace(
    /^bunx (?:-y )?@jmylchreest\/aide-plugin(?:@\S+)? hook /,
    () => prefix + " ",
  );
}

// Split only AIDE's wildcard registrations. Keep the order of commands in
// shared groups, as well as any user-assigned matchers or timeout overrides.
function narrowToolHooks(config: CodexHooksJson, prefix: string): boolean {
  let changed = false;
  for (const event of ["PreToolUse", "PostToolUse"]) {
    const groups = config.hooks[event];
    if (!groups) continue;
    config.hooks[event] = groups.flatMap((group) => {
      if (group.matcher !== "*" || !group.hooks.length) return [group];
      const split: CodexHookMatcher[] = [];
      for (const hook of group.hooks) {
        const command = policyCommand(hook.command, prefix);
        const name = command?.startsWith(prefix + " ") ? command.slice(prefix.length + 1) : "";
        // 0.4.3 ran this synchronous no-op on every tool completion.
        if (event === "PostToolUse" && hook.type === "command" && name === "context-pruning") {
          changed = true;
          continue;
        }
        const matcher = CODEX_TOOL_MATCHERS.get(name)?.source ?? "*";
        if (matcher !== "*") changed = true;
        const last = split.at(-1);
        if (last?.matcher === matcher) last.hooks.push(hook);
        else split.push({ ...group, matcher, hooks: [hook] });
      }
      return split;
    });
  }
  return changed;
}

export function generateHooksJson(hookPrefix: string, cwd?: string): CodexHooksJson {
  // Codex applies this per command. Zero disables its safety limit entirely,
  // so keep a finite ceiling even when memory selection is unbounded.
  const additionalContextLimit =
    configuredContextBudget(cwd) || DEFAULT_CONTEXT_BUDGET;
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
  const launcher = managedPackageLauncher();
  const packagePrefix = launcher?.hookPrefix;
  const resolved = resolvePluginCommand(launcher);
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
  const generated = generateHooksJson(
    resolved.hookPrefix,
    scope === "project" ? process.cwd() : undefined,
  ).hooks;
  let policyChanged = narrowToolHooks(existingHooks, resolved.hookPrefix);
  const missingEvents = Object.entries(generated).filter(
    ([event]) => !hasAideHook(event),
  );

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

  if (configChanged) {
    writeCodexToml(configPath, config);
    configWritten = true;
  }

  if (missingEvents.length > 0 || policyChanged || hooksRepaired) {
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
