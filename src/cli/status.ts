/**
 * Status command — shows current aide installation status for OpenCode or Codex CLI.
 */

import { existsSync } from "fs";
import { spawnSync } from "cross-spawn";
import { dirname } from "node:path";
import {
  configuredPluginVersion,
  getGlobalConfigPath,
  getProjectConfigPath,
  isAideConfigured,
  isMcpCommandCurrent,
  readConfig,
} from "./config.js";
import {
  isCodexConfigured,
  codexPluginOwnership,
  getCodexConfigTomlPath,
  getCodexHooksJsonPath,
} from "./codex-config.js";
import {
  getAntigravityHooksJsonPath,
  getAntigravityMcpConfigPath,
  getInstalledAntigravityPluginDir,
  isAntigravityConfigured,
} from "./antigravity-config.js";
import { getRunningPluginVersion } from "../lib/plugin-version.js";

export interface StatusFlags {
  platform?: "opencode" | "codex" | "antigravity";
}

/**
 * Describe the plugin pin, flagging anything that leaves OpenCode stuck on
 * an old version: no pin at all (OpenCode caches the first install forever)
 * or a pin behind the package this command runs from.
 */
function describePin(pinned: string | null, running: string | null): string {
  if (pinned === null) return "not found";
  if (pinned === "") return "registered (unpinned — run install to pin a version)";
  if (pinned.startsWith("local:")) return `local development build (${pinned.slice("local:".length)})`;
  if (running && pinned !== running) {
    return `v${pinned} (stale — this package is v${running}, run install to re-pin)`;
  }
  return `v${pinned}`;
}

function showOpenCodeConfig(path: string, running: string | null): void {
  if (!existsSync(path)) {
    console.log("  (file does not exist)");
    return;
  }
  const config = readConfig(path);
  const s = isAideConfigured(config, dirname(path));
  const pinned = configuredPluginVersion(config, dirname(path));
  console.log(`  plugin: ${describePin(pinned, running)}`);
  if (!s.mcp) {
    console.log("  mcp:    not found");
  } else if (pinned?.startsWith("local:")) {
    console.log("  mcp:    registered (custom command; install would switch to the release)");
  } else if (isMcpCommandCurrent(config, running)) {
    console.log("  mcp:    registered");
  } else {
    console.log("  mcp:    registered (command out of date — run install)");
  }
}

/**
 * Installed OpenCode version and API generation. aide supports both: V1
 * (1.x, `server` hooks) and V2 (2.x, `Plugin.define` domains).
 */
export function openCodeVersion(): string | null {
  const r = spawnSync("opencode", ["--version"], { encoding: "utf8", timeout: 10000 });
  return r.status === 0 ? r.stdout : null;
}

export function describeOpenCodeHost(
  run: () => string | null = openCodeVersion,
): string {
  const out = run();
  const match = out?.match(/(\d+)\.(\d+)\.(\d+)[^\s]*/);
  if (!match) return "not found on PATH";
  const [version, majorText, minorText, patchText] = match;
  const major = Number(majorText);
  if (major >= 2) return `${version} (V2 plugin API)`;
  const minor = Number(minorText);
  const patch = Number(patchText);
  // V1 >= 1.18.29 loads the { setup, server } default export via `server`.
  const dualExport = minor > 18 || (minor === 18 && patch >= 29);
  return `${version} (V1 plugin API${dualExport ? "" : "; older than 1.18.29: not supported, upgrade OpenCode"})`;
}

function showOpenCodeStatus(): void {
  console.log("aide plugin status (OpenCode)\n");
  console.log(`OpenCode: ${describeOpenCodeHost()}\n`);

  const running = getRunningPluginVersion();
  const globalPath = getGlobalConfigPath();
  const projectPath = getProjectConfigPath();

  console.log(`Global config: ${globalPath}`);
  showOpenCodeConfig(globalPath, running);

  console.log();

  console.log(`Project config: ${projectPath}`);
  showOpenCodeConfig(projectPath, running);
}

function describeCodexMcp(registered: boolean, managed: boolean, project = false): string {
  if (!managed) return registered ? "registered" : "not found";
  if (registered) return "plugin-managed (duplicate in config.toml)";
  return project ? "using user plugin" : "plugin-managed";
}

function showCodexStatus(): void {
  console.log("aide plugin status (Codex CLI)\n");

  const managed = codexPluginOwnership().mcp;
  const userConfig = getCodexConfigTomlPath("user");
  const userHooks = getCodexHooksJsonPath("user");
  const userStatus = isCodexConfigured("user");

  console.log(`User config:  ${userConfig}`);
  console.log(`User hooks:   ${userHooks}`);
  console.log(`  mcp:   ${describeCodexMcp(userStatus.mcp, managed)}`);
  console.log(`  hooks: ${userStatus.hooks ? "registered" : "not found"}`);

  console.log();

  const projectConfig = getCodexConfigTomlPath("project");
  const projectHooks = getCodexHooksJsonPath("project");
  const projectStatus = isCodexConfigured("project");

  console.log(`Project config: ${projectConfig}`);
  console.log(`Project hooks:  ${projectHooks}`);
  console.log(`  mcp:   ${projectStatus.overlayProblem ?? describeCodexMcp(projectStatus.mcp, managed, true)}`);
  console.log(`  hooks: ${projectStatus.hooks ? "registered" : "not found"}`);
}

function showAntigravityStatus(): void {
  console.log("aide plugin status (Google Antigravity)\n");

  const userPlugin = getInstalledAntigravityPluginDir("user");
  const projectPlugin = getInstalledAntigravityPluginDir("project");
  const userStatus = isAntigravityConfigured("user");
  const projectStatus = isAntigravityConfigured("project");

  console.log(`User MCP:     ${getAntigravityMcpConfigPath()}`);
  console.log(`User hooks:   ${getAntigravityHooksJsonPath("user")}`);
  if (userPlugin) {
    console.log(`  plugin: installed (${userPlugin})`);
  }
  console.log(
    `  mcp:    ${userPlugin ? (userStatus.mcp ? "plugin-managed (duplicate in mcp_config.json)" : "plugin-managed") : userStatus.mcp ? "registered" : "not found"}`,
  );
  console.log(
    `  hooks:  ${userPlugin ? (userStatus.hooks ? "plugin-managed (duplicate in hooks.json)" : "plugin-managed") : userStatus.hooks ? "registered" : "not found"}`,
  );

  console.log();

  console.log(`Project MCP:   ${getAntigravityMcpConfigPath("project")}`);
  console.log(`  mcp:    ${projectPlugin ? "plugin-managed" : projectStatus.mcp ? "registered" : "not found"}`);
  console.log(`Project hooks: ${getAntigravityHooksJsonPath("project")}`);
  if (projectPlugin) {
    console.log(`  plugin: installed (${projectPlugin})`);
  }
  console.log(
    `  hooks:  ${projectPlugin ? "plugin-managed" : projectStatus.hooks ? "registered" : "not found"}`,
  );
}

export async function status(flags?: StatusFlags): Promise<void> {
  if (flags?.platform === "codex") {
    showCodexStatus();
  } else if (flags?.platform === "antigravity") {
    showAntigravityStatus();
  } else {
    showOpenCodeStatus();
  }
}
