/**
 * OpenCode config file utilities.
 *
 * Handles reading, merging, and writing opencode.json at both
 * global ($XDG_CONFIG_HOME/opencode/opencode.json) and project (./opencode.json) scopes.
 *
 * Use the shape shared by both hosts for fresh installs. Existing native or
 * mixed V2 entries retain their shape and options when re-pinned.
 */

import { existsSync, mkdirSync, readFileSync, writeFileSync } from "fs";
import { dirname, isAbsolute, join, resolve } from "path";
import { fileURLToPath } from "node:url";
import {
  configRecord,
  nativeMcpServers,
  type OpenCodeMcpConfig,
  type OpenCodeMcpServer,
} from "../lib/opencode-config.js";

export { getGlobalConfigPath } from "../lib/opencode-config.js";

type LegacyPluginEntry = string | [string, options: Record<string, unknown>];
type NativePluginEntry = string | { package: string; options?: Record<string, unknown> };

export interface OpenCodeConfig {
  $schema?: string;
  plugin?: LegacyPluginEntry[];
  plugins?: NativePluginEntry[];
  mcp?: OpenCodeMcpConfig;
  [key: string]: unknown;
}

const PLUGIN_NAME = "@jmylchreest/aide-plugin";
const MCP_SERVER_NAME = "aide";
const SCHEMA_URL = "https://opencode.ai/config.json";

/**
 * Get the path to the project-level OpenCode config file.
 */
export function getProjectConfigPath(): string {
  return join(process.cwd(), "opencode.json");
}

/**
 * Treat a missing config as empty. Refuse to overwrite one we cannot parse.
 */
export function readConfig(configPath: string): OpenCodeConfig {
  if (!existsSync(configPath)) {
    return {};
  }
  try {
    const raw = readFileSync(configPath, "utf-8");
    const parsed = configRecord(JSON.parse(raw));
    if (!parsed) throw new Error("expected a config object");
    return parsed as OpenCodeConfig;
  } catch (error) {
    throw new Error(
      `Cannot read OpenCode config ${configPath}: ${error instanceof Error ? error.message : String(error)}`,
      { cause: error },
    );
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
function pluginPackage(entry: LegacyPluginEntry | NativePluginEntry): string | undefined {
  if (typeof entry === "string") return entry;
  return Array.isArray(entry) ? entry[0] : entry?.package;
}

export function isAidePluginEntry(
  entry: LegacyPluginEntry | NativePluginEntry,
  configDirectory?: string,
): boolean {
  const spec = pluginPackage(entry);
  return (
    typeof spec === "string" &&
    (spec === PLUGIN_NAME ||
      spec.startsWith(`${PLUGIN_NAME}@`) ||
      localAidePluginPath(spec, configDirectory) !== null)
  );
}

/**
 * A local development install: a path (or file URL) to the
 * plugin package directory (V2 loads directories) or to a file inside it
 * (V1 loads files). Returns the package directory, or null.
 */
export function localAidePluginPath(entry: string, configDirectory?: string): string | null {
  let path = entry;
  try {
    if (entry.startsWith("file:")) path = fileURLToPath(entry);
    else if (configDirectory && /^\.\.?[/\\]/.test(entry)) {
      path = resolve(configDirectory, entry);
    }
  } catch {
    return null;
  }
  if (!isAbsolute(path)) return null;
  let dir = path;
  for (let i = 0; i < 5; i++) {
    const pkg = join(dir, "package.json");
    if (existsSync(pkg)) {
      try {
        const manifest: unknown = JSON.parse(readFileSync(pkg, "utf-8"));
        return configRecord(manifest)?.name === PLUGIN_NAME ? dir : null;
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

function pluginEntries(config: OpenCodeConfig): (LegacyPluginEntry | NativePluginEntry)[] {
  // Native entries take precedence in a mixed config.
  return [...(config.plugins ?? []), ...(config.plugin ?? [])];
}

function aideMcpEntries(config: OpenCodeConfig): OpenCodeMcpServer[] {
  return [nativeMcpServers(config.mcp?.servers)?.aide, config.mcp?.aide].filter(
    (entry): entry is OpenCodeMcpServer => entry != null,
  );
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
export function configuredPluginVersion(
  config: OpenCodeConfig,
  configDirectory?: string,
): string | null {
  const entry = pluginEntries(config).find((item) => isAidePluginEntry(item, configDirectory));
  if (entry === undefined) return null;
  const spec = pluginPackage(entry);
  if (spec === undefined) return null;
  const local = localAidePluginPath(spec, configDirectory);
  if (local) return `local:${local}`;
  return spec === PLUGIN_NAME ? "" : spec.slice(PLUGIN_NAME.length + 1);
}

/** Does the configured MCP command already launch the wanted version? */
export function isMcpCommandCurrent(
  config: OpenCodeConfig,
  version?: string | null,
): boolean {
  const entries = aideMcpEntries(config);
  const wanted = mcpCommand(version);
  return entries.length > 0 && entries.every(({ command }) =>
    Array.isArray(command) &&
    command.length === wanted.length &&
    command.every((part, i) => part === wanted[i]),
  );
}

function repinPlugin<T extends LegacyPluginEntry | NativePluginEntry>(
  entries: T[],
  replacement: (entry?: T) => T,
  configDirectory?: string,
): T[] {
  const index = entries.findIndex((entry) => isAidePluginEntry(entry, configDirectory));
  if (index === -1) return [...entries, replacement()];
  return entries.flatMap((entry, i) => {
    if (i === index) return [replacement(entry)];
    return isAidePluginEntry(entry, configDirectory) ? [] : [entry];
  });
}

/**
 * Add (or re-pin) the aide plugin and MCP server in a config object.
 * Preserves all existing config keys, and any user customisation of the
 * MCP entry other than the command itself.
 */
export function addAideToConfig(
  config: OpenCodeConfig,
  options: {
    noMcp?: boolean;
    version?: string | null;
    configDirectory?: string;
    local?: { entry: string; command: string[] };
  } = {},
): OpenCodeConfig {
  const result = { ...config };
  const spec = options.local?.entry ?? pluginSpec(options.version);

  // Ensure schema
  if (!result.$schema) {
    result.$schema = SCHEMA_URL;
  }

  const hasAide = (entry: LegacyPluginEntry | NativePluginEntry) =>
    isAidePluginEntry(entry, options.configDirectory);
  const hasLegacy = config.plugin?.some(hasAide);
  const hasNative = config.plugins?.some(hasAide);
  // Keep both pins current if a mixed config already has both spellings.
  if (hasLegacy || (!hasNative && !config.plugins)) {
    result.plugin = repinPlugin(config.plugin ?? [], (entry) =>
      Array.isArray(entry) ? [spec, entry[1]] : spec,
      options.configDirectory,
    );
  }
  if (hasNative || (config.plugins && !hasLegacy)) {
    result.plugins = repinPlugin(config.plugins ?? [], (entry) =>
      entry && typeof entry !== "string" ? { ...entry, package: spec } : spec,
      options.configDirectory,
    );
  }

  if (!options.noMcp) {
    const command = options.local?.command ?? mcpCommand(options.version);
    const mcp = { ...config.mcp };
    const legacy = mcp.aide;
    const servers = nativeMcpServers(mcp.servers);
    const native = servers?.aide;
    const useNative = servers != null || (mcp.servers == null && config.plugins != null);
    if (legacy || (!native && !useNative)) {
      mcp.aide = { ...(legacy ?? { type: "local", enabled: true }), command };
    }
    if (native || (!legacy && useNative)) {
      mcp.servers = {
        ...servers,
        aide: { ...(native ?? { type: "local", disabled: false }), command },
      };
    }
    result.mcp = mcp;
  }

  return result;
}

/**
 * Remove the aide plugin and MCP server from a config object.
 */
export function removeAideFromConfig(
  config: OpenCodeConfig,
  configDirectory?: string,
): OpenCodeConfig {
  const result = { ...config };

  // Remove plugin from arrays (bare or pinned; V1 `plugin`, V2 `plugins`)
  if (result.plugin) {
    result.plugin = result.plugin.filter((p) => !isAidePluginEntry(p, configDirectory));
    if (result.plugin.length === 0) {
      delete result.plugin;
    }
  }
  if (result.plugins) {
    result.plugins = result.plugins.filter((p) => !isAidePluginEntry(p, configDirectory));
    if (result.plugins.length === 0) {
      delete result.plugins;
    }
  }

  // Remove MCP server (both shapes)
  if (result.mcp) {
    const mcp = { ...result.mcp };
    delete mcp[MCP_SERVER_NAME];
    const v2 = nativeMcpServers(mcp.servers);
    if (v2) {
      const servers = { ...v2 };
      delete servers[MCP_SERVER_NAME];
      if (Object.keys(servers).length === 0) delete mcp.servers;
      else mcp.servers = servers;
    }
    if (Object.keys(mcp).length === 0) delete result.mcp;
    else result.mcp = mcp;
  }

  return result;
}

/**
 * Check if aide is configured in a config object.
 */
export function isAideConfigured(config: OpenCodeConfig, configDirectory?: string): {
  plugin: boolean;
  mcp: boolean;
} {
  return {
    plugin: pluginEntries(config).some((entry) => isAidePluginEntry(entry, configDirectory)),
    mcp: aideMcpEntries(config).length > 0,
  };
}

export { PLUGIN_NAME, MCP_SERVER_NAME };
