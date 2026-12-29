/**
 * Uninstall command — removes aide plugin and MCP server from OpenCode or Codex CLI config.
 */

import { dirname } from "node:path";
import {
  getGlobalConfigPath,
  getProjectConfigPath,
  isAideConfigured,
  readConfig,
  removeAideFromConfig,
  writeConfig,
} from "./config.js";
import { uninstallCodex, isCodexPluginManaged } from "./codex-config.js";
import {
  uninstallAntigravity,
  isAntigravityPluginManaged,
} from "./antigravity-config.js";

export interface UninstallFlags {
  project?: boolean;
  platform?: "opencode" | "codex" | "antigravity";
}

async function uninstallOpenCode(flags: UninstallFlags): Promise<void> {
  const configPath = flags.project
    ? getProjectConfigPath()
    : getGlobalConfigPath();

  const scope = flags.project ? "project" : "global";
  console.log(`Uninstalling aide plugin from OpenCode (${scope})...\n`);

  const existing = readConfig(configPath);
  const before = isAideConfigured(existing, dirname(configPath));

  if (!before.plugin && !before.mcp) {
    console.log(`aide is not configured in ${configPath}`);
    console.log("\nNothing to do.");
    return;
  }

  const updated = removeAideFromConfig(existing, dirname(configPath));
  writeConfig(configPath, updated);

  console.log(`Updated: ${configPath}\n`);
  if (before.plugin) console.log(`  - Removed aide plugin from plugin array`);
  if (before.mcp) {
    const retained = isAideConfigured(updated, dirname(configPath)).mcp;
    console.log(retained ? "  - Preserved custom aide MCP server" : "  - Removed aide MCP server");
  }
  console.log("\nUninstallation complete.");
}

async function uninstallFromCodex(flags: UninstallFlags): Promise<void> {
  const scope = flags.project ? "project" : "user";
  console.log(`Uninstalling aide from Codex CLI (${scope})...\n`);

  const result = uninstallCodex(scope);
  if (result.configRemoved) console.log("  - Removed aide MCP server from config.toml");
  if (result.hooksRemoved) console.log("  - Removed aide hooks from hooks.json");
  if (result.skillsRemoved.length) {
    console.log(`  - Removed ${result.skillsRemoved.length} aide skills`);
  }

  if (!result.configRemoved && !result.hooksRemoved && !result.skillsRemoved.length) {
    console.log("aide is not configured for Codex CLI.");
    console.log("\nNothing to do.");
  } else {
    console.log("\nUninstallation complete.");
  }

  // The user profile is only needed for an advisory after project removal.
  try {
    if (!isCodexPluginManaged()) return;
  } catch {
    console.warn("Could not check whether the Codex plugin is still installed.");
    return;
  }

  console.log(
    "\nNote: the aide Codex plugin is still installed (MCP server + skills).",
  );
  console.log("Remove it with: codex plugin remove aide@aide");
}

async function uninstallFromAntigravity(flags: UninstallFlags): Promise<void> {
  const scope = flags.project ? "project" : "user";
  console.log(`Uninstalling aide from Google Antigravity (${scope})...\n`);

  const result = uninstallAntigravity(scope);
  if (result.mcpRemoved) {
    console.log("  - Removed aide MCP server from mcp_config.json");
  }
  if (result.hooksRemoved) {
    console.log("  - Removed aide hooks from hooks.json");
  }
  if (result.skillsRemoved.length) {
    console.log(`  - Removed ${result.skillsRemoved.length} aide skills`);
  }

  if (
    !result.mcpRemoved &&
    !result.hooksRemoved &&
    !result.skillsRemoved.length
  ) {
    console.log("aide standalone config is not registered for Google Antigravity.");
    console.log("\nNothing to do.");
  } else {
    console.log("\nUninstallation complete.");
  }

  if (isAntigravityPluginManaged()) {
    console.log(
      "\nNote: the native aide Antigravity plugin is still installed (MCP + hooks + skills).",
    );
    console.log("Remove it with: agy plugin uninstall aide");
  }
}

export async function uninstall(flags: UninstallFlags): Promise<void> {
  if (flags.platform === "codex") {
    await uninstallFromCodex(flags);
  } else if (flags.platform === "antigravity") {
    await uninstallFromAntigravity(flags);
  } else {
    await uninstallOpenCode(flags);
  }
}
