/**
 * OpenCode config file utilities.
 *
 * Handles reading, merging, and writing opencode.json at both
 * global ($XDG_CONFIG_HOME/opencode/opencode.json) and project (./opencode.json) scopes.
 *
 * OpenCode V1 and V2 both accept the shape aide writes (`plugin: [...]`,
 * `mcp.aide {type, command, enabled}`; verified live on V2 2.4.3). V2's own
 * shape (`plugins: [...]`, `mcp.servers.aide`) is also recognised, so status,
 * re-pinning and uninstall work on configs migrated to it.
 */

import { existsSync, mkdirSync, readFileSync, writeFileSync } from "fs";
import { dirname, isAbsolute, join } from "path";
import { homedir } from "os";

export interface McpServerConfig {
  type?: string;
  command?: string[];
  environment?: Record<string, string>;
  enabled?: boolean;
  /** V2 shape */
  disabled?: boolean;
}

export interface OpenCodeConfig {
  $schema?: string;
  plugin?: string[];
  /** V2 shape */
  plugins?: unknown[];
  /** V1 shape `mcp.<name>`; V2 shape `mcp.servers.<name>` (see v2Servers). */
  mcp?: Record<string, McpServerConfig>;
  [key: string]: unknown;
}

const PLUGIN_NAME = "@jmylchreest/aide-plugin";
const MCP_SERVER_NAME = "aide";
const SCHEMA_URL = "https://opencode.ai/config.json";

/**
 * Get the path to the global OpenCode config file.
 */
export function getGlobalConfigPath(): string {
  // V2 resolves config from XDG_CONFIG_HOME and ignores $HOME.
  const base = process.env.XDG_CONFIG_HOME || join(homedir(), ".config");
  return join(base, "opencode", "opencode.json");
}

/**
 * Get the path to the project-level OpenCode config file.
 */
export function getProjectConfigPath(): string {
  return join(process.cwd(), "opencode.json");
}

/**
 * Read and parse an opencode.json file. Returns an empty config if
 * the file doesn't exist or can't be parsed.
 */
export function readConfig(configPath: string): OpenCodeConfig {
  if (!existsSync(configPath)) {
    return {};
  }
  try {
    const raw = readFileSync(configPath, "utf-8");
    const parsed: unknown = JSON.parse(raw);
    if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed))
      return {};
    return parsed as OpenCodeConfig;
  } catch {
    return {};
  }
}

/**
 * Write a config object to an opencode.json file, creating
 * parent directories as needed.
 */
export function writeConfig(configPath: string, config: OpenCodeConfig): void {
  const dir = dirname(configPath);
  mkdirSync(dir, { recursive: true });
  writeFileSync(configPath, JSON.stringify(config, null, 2) + "\n");
}

/**
 * Is this plugin-array entry ours? Matches the bare name and any pin
 * (`@jmylchreest/aide-plugin@0.1.13`, `...@latest`, `...@^0.1.0`).
 */
export function isAidePluginEntry(entry: unknown): boolean {
  return (
    typeof entry === "string" &&
    (entry === PLUGIN_NAME ||
      entry.startsWith(`${PLUGIN_NAME}@`) ||
      localAidePluginPath(entry) !== null)
  );
}

/**
 * A local development install: an absolute path (or file:// URL) to the
 * plugin package directory (V2 loads directories) or to a file inside it
 * (V1 loads files). Returns the package directory, or null.
 */
export function localAidePluginPath(entry: string): string | null {
  const path = entry.startsWith("file://") ? entry.slice("file://".length) : entry;
  if (!isAbsolute(path)) return null;
  let dir = path;
  for (let i = 0; i < 5; i++) {
    const pkg = join(dir, "package.json");
    if (existsSync(pkg)) {
      try {
        if (JSON.parse(readFileSync(pkg, "utf-8")).name === PLUGIN_NAME) return dir;
      } catch {
        /* unreadable package.json: keep walking */
      }
    }
    const parent = dirname(dir);
    if (parent === dir) break;
    dir = parent;
  }
  return null;
}

/** Plugin entries from both V1 (`plugin`) and V2 (`plugins`) arrays. */
function pluginEntries(config: OpenCodeConfig): unknown[] {
  return [...(config.plugin ?? []), ...(config.plugins ?? [])];
}

/** V2's `mcp.servers` map, if present. */
function v2Servers(config: OpenCodeConfig): Record<string, McpServerConfig> | undefined {
  const servers = (config.mcp as { servers?: unknown } | undefined)?.servers;
  return servers && typeof servers === "object"
    ? (servers as Record<string, McpServerConfig>)
    : undefined;
}

/** The aide MCP entry, V1 (`mcp.aide`) or V2 (`mcp.servers.aide`) shape. */
function aideMcpEntry(config: OpenCodeConfig): McpServerConfig | undefined {
  return config.mcp?.[MCP_SERVER_NAME] ?? v2Servers(config)?.[MCP_SERVER_NAME];
}

/**
 * The npm spec to write into config.
 *
 * OpenCode's plugin loader and bunx's MCP launcher have independent caches
 * and update policies. Pinning both to the installer's own release keeps
 * them aligned, makes upgrades explicit, and permits deliberate rollback.
 * Older host caches also need a changed package spec to fetch new files.
 *
 * A cached exact pin can launch without resolving npm's latest tag. The npm
 * package separately pins its per-platform binary to the same release; that
 * dependency pin matters to every npm consumer, including Codex.
 */
export function pluginSpec(version?: string | null): string {
  if (!version || version === "0.0.0") return PLUGIN_NAME;
  return `${PLUGIN_NAME}@${version}`;
}

/** The MCP command for a given plugin version. */
export function mcpCommand(version?: string | null): string[] {
  return ["bunx", "-y", pluginSpec(version), "mcp"];
}

/**
 * Version pinned in a config's plugin array, "" when unpinned, null when
 * absent, `local:<dir>` for a local development install.
 */
export function configuredPluginVersion(config: OpenCodeConfig): string | null {
  const entry = pluginEntries(config).find(isAidePluginEntry) as string | undefined;
  if (entry === undefined) return null;
  const local = localAidePluginPath(entry);
  if (local) return `local:${local}`;
  return entry === PLUGIN_NAME ? "" : entry.slice(PLUGIN_NAME.length + 1);
}

/** Does the configured MCP command already launch the wanted version? */
export function isMcpCommandCurrent(
  config: OpenCodeConfig,
  version?: string | null,
): boolean {
  const command = aideMcpEntry(config)?.command;
  if (!command) return false;
  const wanted = mcpCommand(version);
  return (
    command.length === wanted.length && command.every((part, i) => part === wanted[i])
  );
}

/**
 * Add (or re-pin) the aide plugin and MCP server in a config object.
 * Preserves all existing config keys, and any user customisation of the
 * MCP entry other than the command itself.
 */
export function addAideToConfig(
  config: OpenCodeConfig,
  options: { noMcp?: boolean; version?: string | null } = {},
): OpenCodeConfig {
  const result = { ...config };
  const spec = pluginSpec(options.version);

  // Ensure schema
  if (!result.$schema) {
    result.$schema = SCHEMA_URL;
  }

  // Replace any existing aide entry (bare or differently pinned) in place,
  // so re-running install upgrades rather than accumulating duplicates.
  // A config already on V2's `plugins` array keeps using it.
  if (result.plugins && !result.plugin) {
    const plugins = result.plugins.filter((p) => !isAidePluginEntry(p));
    plugins.push(spec);
    result.plugins = plugins;
  } else {
    const plugins = (result.plugin ?? []).filter((p) => !isAidePluginEntry(p));
    plugins.push(spec);
    result.plugin = plugins;
    if (result.plugins) {
      result.plugins = result.plugins.filter((p) => !isAidePluginEntry(p));
    }
  }

  // Add or re-pin the MCP server config
  if (!options.noMcp) {
    const servers = v2Servers(result);
    const v2Existing = servers?.[MCP_SERVER_NAME];
    if (v2Existing && !result.mcp?.[MCP_SERVER_NAME]) {
      // Re-pin a V2-shaped entry where it is.
      const updated = {
        ...servers,
        [MCP_SERVER_NAME]: { ...v2Existing, command: mcpCommand(options.version) },
      };
      result.mcp = { ...result.mcp, servers: updated as McpServerConfig };
      return result;
    }
    const mcp = result.mcp ?? {};
    const existing = mcp[MCP_SERVER_NAME];
    mcp[MCP_SERVER_NAME] = existing
      ? { ...existing, command: mcpCommand(options.version) }
      : {
          type: "local",
          command: mcpCommand(options.version),
          enabled: true,
        };
    result.mcp = mcp;
  }

  return result;
}

/**
 * Remove the aide plugin and MCP server from a config object.
 */
export function removeAideFromConfig(config: OpenCodeConfig): OpenCodeConfig {
  const result = { ...config };

  // Remove plugin from arrays (bare or pinned; V1 `plugin`, V2 `plugins`)
  if (result.plugin) {
    result.plugin = result.plugin.filter((p) => !isAidePluginEntry(p));
    if (result.plugin.length === 0) {
      delete result.plugin;
    }
  }
  if (result.plugins) {
    result.plugins = result.plugins.filter((p) => !isAidePluginEntry(p));
    if (result.plugins.length === 0) {
      delete result.plugins;
    }
  }

  // Remove MCP server (both shapes)
  if (result.mcp) {
    const mcp = { ...result.mcp };
    delete mcp[MCP_SERVER_NAME];
    const v2 = v2Servers(result);
    if (v2) {
      const servers = { ...v2 };
      delete servers[MCP_SERVER_NAME];
      if (Object.keys(servers).length === 0) delete mcp.servers;
      else mcp.servers = servers as McpServerConfig;
    }
    if (Object.keys(mcp).length === 0) delete result.mcp;
    else result.mcp = mcp;
  }

  return result;
}

/**
 * Check if aide is configured in a config object.
 */
export function isAideConfigured(config: OpenCodeConfig): {
  plugin: boolean;
  mcp: boolean;
} {
  return {
    plugin: pluginEntries(config).some(isAidePluginEntry),
    mcp: aideMcpEntry(config) != null,
  };
}

export { PLUGIN_NAME, MCP_SERVER_NAME };
