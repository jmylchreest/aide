/** Reversible Google Antigravity configuration changes used by aide-dev-toggle.sh. */
import { existsSync, mkdirSync, readFileSync, rmSync } from "node:fs";
import { join } from "node:path";
import {
  generateAntigravityHookBundle,
  readAntigravityHooksJson,
  readAntigravityMcpConfig,
  type AntigravityNamedHookBundle,
} from "./antigravity-config.js";
import { checkDevOwner, sameLocalFile, writeSetting } from "./dev-settings.js";

export interface AntigravityDevPaths {
  repo: string;
  configDir: string;
  isUserScope?: boolean;
}

interface Snapshot {
  version: 1;
  repo: string;
  hadStandaloneMcp: boolean;
  standaloneMcp?: Record<string, unknown>;
  hadStandaloneHooks: boolean;
  standaloneHookBundle?: AntigravityNamedHookBundle;
  hadPluginDir: boolean;
  pluginMcpRaw?: string;
  pluginHooksRaw?: string;
}

const STATE_DIR = "aide-dev-toggle";
const BINARY = process.platform === "win32" ? "aide.exe" : "aide";

function quoteArg(value: string): string {
  return `"${value.replace(/"/g, '\\"')}"`;
}

function snapshotFile(paths: AntigravityDevPaths): string {
  return join(paths.configDir, STATE_DIR, "antigravity-prod.json");
}

function readSnapshot(paths: AntigravityDevPaths): Snapshot | undefined {
  const file = snapshotFile(paths);
  if (!existsSync(file)) return;
  const snap = JSON.parse(readFileSync(file, "utf8")) as Snapshot;
  checkDevOwner("Antigravity", snap.repo, paths.repo);
  return snap;
}

function pluginDir(paths: AntigravityDevPaths): string {
  return join(paths.configDir, "plugins", "aide");
}

function hasPlugin(paths: AntigravityDevPaths): boolean {
  const dir = pluginDir(paths);
  return (
    existsSync(join(dir, "plugin.json")) ||
    existsSync(join(dir, ".antigravity-plugin", "plugin.json")) ||
    existsSync(join(dir, ".gemini-plugin", "plugin.json"))
  );
}

function isLocalMcp(
  mcp: Record<string, unknown> | undefined,
  paths: AntigravityDevPaths,
): boolean {
  if (!mcp) return false;
  const cmd = typeof mcp.command === "string" ? mcp.command : "";
  const args = Array.isArray(mcp.args) ? (mcp.args as string[]) : [];
  return (
    sameLocalFile(cmd, join(paths.repo, "bin", BINARY)) ||
    args.some((a) =>
      [
        join(paths.repo, "bin", "aide-wrapper.ts"),
        join(paths.repo, "src", "cli", "index.ts"),
      ].some((expected) => sameLocalFile(a, expected)),
    )
  );
}

function isLocalHookBundle(
  bundle: AntigravityNamedHookBundle | undefined,
  paths: AntigravityDevPaths,
): boolean {
  if (!bundle) return false;
  const cli = join(paths.repo, "src", "cli", "index.ts");
  const first = bundle.SessionStart?.[0]?.command ?? "";
  return first.includes(cli);
}

export function antigravityDevMode(
  paths: AntigravityDevPaths,
): "dev" | "prod" | "not-installed" {
  if (readSnapshot(paths)) return "dev";

  if (hasPlugin(paths)) {
    const pDir = pluginDir(paths);
    const pMcp = readAntigravityMcpConfig(join(pDir, "mcp_config.json"));
    const pHooks = readAntigravityHooksJson(join(pDir, "hooks.json"));
    if (
      isLocalMcp(pMcp.mcpServers?.aide, paths) ||
      isLocalHookBundle(pHooks.aide, paths)
    ) {
      return "dev";
    }
    return "prod";
  }

  const hooksPath = join(paths.configDir, "hooks.json");
  const mcpPath = join(paths.configDir, "mcp_config.json");
  const hooks = readAntigravityHooksJson(hooksPath);
  const mcp = paths.isUserScope ? readAntigravityMcpConfig(mcpPath) : {};

  if (!hooks.aide && !mcp.mcpServers?.aide) return "not-installed";
  if (
    isLocalHookBundle(hooks.aide, paths) ||
    isLocalMcp(mcp.mcpServers?.aide, paths)
  ) {
    return "dev";
  }
  return "prod";
}

export function switchAntigravityDev(
  paths: AntigravityDevPaths,
  target: "dev" | "prod",
  hookOwnership: "local" | "inherit" = "local",
): "dev" | "prod" | "not-installed" {
  const snapPath = snapshotFile(paths);
  const hooksPath = join(paths.configDir, "hooks.json");
  const mcpPath = join(paths.configDir, "mcp_config.json");
  const pDir = pluginDir(paths);
  const pluginPresent = hasPlugin(paths);

  if (target === "dev") {
    const currentMode = antigravityDevMode(paths);
    if (currentMode === "not-installed") return "not-installed";

    const hooks = readAntigravityHooksJson(hooksPath);
    const mcp = paths.isUserScope ? readAntigravityMcpConfig(mcpPath) : {};

    const saved = readSnapshot(paths);
    if (saved && !existsSync(saved.repo)) {
      saved.repo = paths.repo;
      writeSetting(snapPath, JSON.stringify(saved, null, 2) + "\n");
    } else if (!saved) {
      const snap: Snapshot = {
        version: 1,
        repo: paths.repo,
        hadStandaloneMcp: Boolean(mcp.mcpServers?.aide),
        standaloneMcp: mcp.mcpServers?.aide,
        hadStandaloneHooks: Boolean(hooks.aide),
        standaloneHookBundle: hooks.aide,
        hadPluginDir: pluginPresent,
        pluginMcpRaw:
          pluginPresent && existsSync(join(pDir, "mcp_config.json"))
            ? readFileSync(join(pDir, "mcp_config.json"), "utf8")
            : undefined,
        pluginHooksRaw:
          pluginPresent && existsSync(join(pDir, "hooks.json"))
            ? readFileSync(join(pDir, "hooks.json"), "utf8")
            : undefined,
      };
      mkdirSync(join(paths.configDir, STATE_DIR), { recursive: true });
      writeSetting(snapPath, JSON.stringify(snap, null, 2) + "\n");
    }

    const cliPath = join(paths.repo, "src", "cli", "index.ts");
    const devHookPrefix = `bun ${quoteArg(cliPath)} hook --platform antigravity`;
    const devBundle = generateAntigravityHookBundle(devHookPrefix);
    const devMcpEntry = {
      command: join(paths.repo, "bin", BINARY),
      args: ["mcp"],
    };

    if (pluginPresent) {
      writeSetting(
        join(pDir, "mcp_config.json"),
        JSON.stringify({ mcpServers: { aide: devMcpEntry } }, null, 2) + "\n",
      );
      writeSetting(
        join(pDir, "hooks.json"),
        JSON.stringify({ aide: devBundle }, null, 2) + "\n",
      );
      return "dev";
    }

    if (paths.isUserScope) {
      const servers = { ...(mcp.mcpServers ?? {}), aide: devMcpEntry };
      writeSetting(
        mcpPath,
        JSON.stringify({ ...mcp, mcpServers: servers }, null, 2) + "\n",
      );
    }

    if (hookOwnership === "inherit") {
      delete hooks.aide;
    } else {
      hooks.aide = devBundle;
    }
    if (Object.keys(hooks).length === 0) {
      rmSync(hooksPath, { force: true });
    } else {
      writeSetting(hooksPath, JSON.stringify(hooks, null, 2) + "\n");
    }
    return "dev";
  }

  // target === "prod"
  const snap = readSnapshot(paths);
  if (!snap) {
    return antigravityDevMode(paths);
  }

  if (snap.hadPluginDir && pluginPresent) {
    if (snap.pluginMcpRaw !== undefined) {
      writeSetting(join(pDir, "mcp_config.json"), snap.pluginMcpRaw);
    }
    if (snap.pluginHooksRaw !== undefined) {
      writeSetting(join(pDir, "hooks.json"), snap.pluginHooksRaw);
    }
  }

  if (paths.isUserScope && existsSync(mcpPath)) {
    const mcp = readAntigravityMcpConfig(mcpPath);
    const servers = { ...(mcp.mcpServers ?? {}) };
    if (snap.hadStandaloneMcp && snap.standaloneMcp) {
      servers.aide = snap.standaloneMcp;
    } else {
      delete servers.aide;
    }
    if (Object.keys(servers).length === 0) {
      delete mcp.mcpServers;
    } else {
      mcp.mcpServers = servers;
    }
    writeSetting(mcpPath, JSON.stringify(mcp, null, 2) + "\n");
  }

  const hooks = readAntigravityHooksJson(hooksPath);
  if (snap.hadStandaloneHooks && snap.standaloneHookBundle) {
    hooks.aide = snap.standaloneHookBundle;
  } else {
    delete hooks.aide;
  }
  if (Object.keys(hooks).length === 0) {
    rmSync(hooksPath, { force: true });
  } else {
    writeSetting(hooksPath, JSON.stringify(hooks, null, 2) + "\n");
  }

  rmSync(snapPath, { force: true });
  try {
    rmSync(join(paths.configDir, STATE_DIR));
  } catch {
    // non-empty state dir
  }
  return antigravityDevMode(paths);
}
