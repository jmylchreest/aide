/** Reversible standalone settings. Native bundles are owned by Antigravity. */
import { existsSync, readFileSync } from "node:fs";
import { join } from "node:path";
import { isDeepStrictEqual } from "node:util";
import {
  antigravityRelease,
  collectBundleCommands,
  commitAntigravitySettings,
  generateAntigravityHookBundle,
  hasAntigravityPlugin,
  managedAntigravityHooks,
  managedAntigravityMcp,
  readAntigravityHooksJson,
  readAntigravityMcpConfig,
  type AntigravityNamedHookBundle,
} from "./antigravity-config.js";
import { checkDevOwner, sameLocalFile } from "./dev-settings.js";
import { quoteArgument } from "../lib/release-launcher.js";

export interface AntigravityDevPaths {
  repo: string;
  configDir: string;
  isUserScope?: boolean;
}

interface Snapshot {
  version: 1 | 2;
  repo: string;
  standaloneMcp?: Record<string, unknown>;
  standaloneHookBundle?: AntigravityNamedHookBundle;
  hadPluginDir?: boolean;
  inherit?: boolean;
}

const BINARY = process.platform === "win32" ? "aide.exe" : "aide";

export function antigravityDevCommands(repo: string) {
  const cli = quoteArgument(join(repo, "src", "cli", "index.ts"));
  const preload = quoteArgument(
    join(repo, "src", "cli", "antigravity-dev-root.ts"),
  );
  return {
    mcp: { command: join(repo, "bin", BINARY), args: ["mcp"] },
    hooks: generateAntigravityHookBundle(
      `bun --preload ${preload} ${cli} hook --platform antigravity`,
    ),
  };
}

function snapshotFile(paths: AntigravityDevPaths): string {
  return join(paths.configDir, "aide-dev-toggle", "antigravity-prod.json");
}

function readSnapshot(paths: AntigravityDevPaths): Snapshot | undefined {
  const file = snapshotFile(paths);
  if (!existsSync(file)) return;
  const snap = JSON.parse(readFileSync(file, "utf8")) as Snapshot;
  if (snap.version !== 1 && snap.version !== 2)
    throw new Error("Invalid Antigravity dev snapshot");
  checkDevOwner("Antigravity", snap.repo, paths.repo);
  return snap;
}

function localMcp(server: Record<string, unknown> | undefined, repo: string) {
  return (
    typeof server?.command === "string" &&
    sameLocalFile(server.command, join(repo, "bin", BINARY))
  );
}

function localHooks(
  bundle: AntigravityNamedHookBundle | undefined,
  repo: string,
) {
  const cmd = bundle?.SessionStart?.[0]?.command ?? "";
  const cli = join(repo, "src", "cli", "index.ts");
  return cmd.includes(cli) || cmd.includes(quoteArgument(cli));
}

export function antigravityDevMode(
  paths: AntigravityDevPaths,
): "dev" | "prod" | "not-installed" | "native" | "mixed" {
  const snap = readSnapshot(paths);
  if (hasAntigravityPlugin(paths.configDir)) return "native";
  const hooks = readAntigravityHooksJson(
    join(paths.configDir, "hooks.json"),
  ).aide;
  const mcp = readAntigravityMcpConfig(join(paths.configDir, "mcp_config.json"))
    .mcpServers?.aide;
  if (snap?.inherit && !mcp && !hooks) return "dev";
  if (!mcp && !hooks) return snap ? "mixed" : "not-installed";
  const repo = snap?.repo ?? paths.repo;
  const devMcp = localMcp(mcp, repo);
  const devHooks = localHooks(hooks, repo);
  if (
    devHooks &&
    (devMcp || (snap?.version === 1 && !paths.isUserScope && !mcp))
  )
    return "dev";
  if (devMcp || devHooks || snap) return "mixed";
  return "prod";
}

export function switchAntigravityDev(
  paths: AntigravityDevPaths,
  target: "dev" | "prod",
  hookOwnership: "local" | "inherit" = "local",
  version?: string,
): ReturnType<typeof antigravityDevMode> {
  const mode = antigravityDevMode(paths);
  if (mode === "native" || mode === "not-installed") return mode;
  const snapPath = snapshotFile(paths);
  const saved = readSnapshot(paths);
  if (saved?.hadPluginDir)
    throw new Error(
      "Reinstall the native Antigravity plugin before switching modes.",
    );
  const hooksPath = join(paths.configDir, "hooks.json");
  const mcpPath = join(paths.configDir, "mcp_config.json");
  const hooks = readAntigravityHooksJson(hooksPath);
  const mcp = readAntigravityMcpConfig(mcpPath);
  const server = mcp.mcpServers?.aide;
  const bundle = hooks.aide;
  const changes: [string, unknown][] = [];
  const releaseMcp = saved ? saved.standaloneMcp : server;
  const releaseHooks = saved ? saved.standaloneHookBundle : bundle;
  if (target === "prod" && !saved && !version) {
    if (mode !== "prod") throw new Error("No saved Antigravity release. Use prod --version or restore the standalone installation.");
    return mode;
  }
  if (
    !saved &&
    ((server && !managedAntigravityMcp(server)) ||
      (bundle && !managedAntigravityHooks(bundle)))
  ) {
    throw new Error(
      "Antigravity uses a custom AIDE launcher. Use the isolated stage command for development.",
    );
  }
  if (target === "dev") {
    const inherit = hookOwnership === "inherit";
    const dev = antigravityDevCommands(paths.repo);
    if (saved && mode === "mixed")
      throw new Error(
        "Antigravity settings changed during development. Restore prod first.",
      );
    const snapshot: Snapshot = {
      version: 2,
      repo: paths.repo,
      standaloneMcp: releaseMcp,
      standaloneHookBundle: releaseHooks,
      inherit,
    };
    changes.push([snapPath, snapshot]);
    if (inherit) {
      if (mcp.mcpServers) delete mcp.mcpServers.aide;
      delete hooks.aide;
    } else {
      (mcp.mcpServers ??= {}).aide = { ...releaseMcp, ...dev.mcp };
      hooks.aide = dev.hooks;
    }
  } else {
    const prior = antigravityDevCommands(saved?.repo ?? paths.repo);
    // Only replace fields still owned by our dev launchers. A user may have
    // changed servers or removed settings while the snapshot was active.
    const restoreMcp =
      !saved || (saved.inherit ? !server : localMcp(server, saved.repo));
    const restoreHooks =
      !saved ||
      (saved.inherit || (saved.version === 1 && !paths.isUserScope && !bundle)
        ? !bundle
        : saved.version === 1
          ? localHooks(bundle, saved.repo)
          : isDeepStrictEqual(bundle, prior.hooks));
    // A legacy snapshot may contain bare bunx commands. Repair from the
    // other saved component's pin or require explicit release selection.
    const launchers = [];
    if (managedAntigravityMcp(releaseMcp) && Array.isArray(releaseMcp?.args))
      launchers.push(
        releaseMcp.args.slice(0, releaseMcp.args.indexOf("mcp")).join(" "),
      );
    if (managedAntigravityHooks(releaseHooks))
      launchers.push(...collectBundleCommands(releaseHooks));
    const pins = new Set(
      launchers
        .map(
          (command) =>
            command.match(/@jmylchreest\/aide-plugin@(\d+\.\d+\.\d+) /)?.[1],
        )
        .filter(Boolean),
    );
    if (!version && launchers.length && pins.size !== 1)
      throw new Error(
        "No consistent saved Antigravity release. Select prod --version latest or an exact version.",
      );
    const needsPin = launchers.some(
      (command) => !command.includes("@jmylchreest/aide-plugin@"),
    );
    const selected = version ?? (needsPin ? [...pins][0] : undefined);
    const desired = selected
      ? antigravityRelease(
          selected,
          managedAntigravityMcp(releaseMcp) ? releaseMcp : undefined,
          managedAntigravityHooks(releaseHooks) ? releaseHooks : undefined,
        )
      : undefined;
    if (restoreMcp) {
      if (releaseMcp) {
        const next =
          desired && managedAntigravityMcp(releaseMcp)
            ? desired.mcp
            : releaseMcp;
        (mcp.mcpServers ??= {}).aide = server
          ? { ...server, command: next.command, args: next.args }
          : next;
      } else if (mcp.mcpServers) delete mcp.mcpServers.aide;
    }
    if (restoreHooks) {
      if (releaseHooks)
        hooks.aide =
          desired && managedAntigravityHooks(releaseHooks)
            ? desired.hooks
            : releaseHooks;
      else delete hooks.aide;
    }
  }
  if (mcp.mcpServers && !Object.keys(mcp.mcpServers).length)
    delete mcp.mcpServers;
  if (!isDeepStrictEqual(server, mcp.mcpServers?.aide))
    changes.push([mcpPath, Object.keys(mcp).length ? mcp : undefined]);
  if (!isDeepStrictEqual(bundle, hooks.aide))
    changes.push([hooksPath, Object.keys(hooks).length ? hooks : undefined]);
  if (target === "prod" && saved) changes.push([snapPath, undefined]);
  return commitAntigravitySettings(changes, () => antigravityDevMode(paths));
}
