#!/usr/bin/env bun
/**
 * aide CLI — install/uninstall the aide plugin for OpenCode, Codex CLI, and Google Antigravity.
 *
 * Usage:
 *   aide-plugin install [--platform codex|opencode|antigravity]   # Install for detected platform
 *   aide-plugin uninstall [--platform codex|opencode|antigravity] # Remove from platform config
 *   aide-plugin status [--platform codex|opencode|antigravity]    # Show installation status
 *   aide-plugin mcp                                               # Start MCP server
 *   aide-plugin hook [--platform codex|antigravity] <name>        # Dispatch hook
 */

import { parseArgs } from "node:util";
import { dispatchHook, listHooks } from "./hook.js";

const args = process.argv.slice(2);
const command = args[0];

function parseConfigFlags() {
  const { values, positionals } = parseArgs({
    args: args.slice(1),
    allowPositionals: true,
    options: {
      platform: { type: "string", multiple: true },
      project: { type: "boolean" },
      "no-mcp": { type: "boolean" },
      "plugin-path": { type: "string" },
    },
  });
  if (positionals.length + (values.platform?.length ?? 0) > 1) {
    throw new Error(
      "Specify one platform, either positionally or with --platform.",
    );
  }
  const platform =
    values.platform?.[0] ??
    positionals[0] ??
    (process.env.ANTIGRAVITY_CLI || process.env.ANTIGRAVITY_LS_ADDRESS
      ? "antigravity"
      : process.env.CODEX_HOME || process.env.CODEX_SANDBOX_TYPE
        ? "codex"
        : "opencode");
  if (
    platform !== "opencode" &&
    platform !== "codex" &&
    platform !== "antigravity"
  ) {
    throw new Error(
      'Use "opencode", "codex", or "antigravity" as the platform.',
    );
  }
  const pluginPath = values["plugin-path"];
  const noMcp = values["no-mcp"];
  if (
    pluginPath !== undefined &&
    (command !== "install" || platform !== "opencode")
  ) {
    throw new Error("--plugin-path is only supported by install opencode.");
  }
  if (
    noMcp &&
    (command !== "install" ||
      (platform !== "opencode" && platform !== "antigravity"))
  ) {
    throw new Error(
      "--no-mcp is only supported by install opencode or antigravity.",
    );
  }
  if (pluginPath !== undefined && !pluginPath.trim()) {
    throw new Error("--plugin-path requires a directory.");
  }
  return { platform, project: values.project, noMcp, pluginPath } as const;
}

function printUsage(): void {
  console.log(`aide - AI Development Environment plugin for OpenCode, Codex CLI, and Google Antigravity

Usage:
  aide-plugin install     Install aide plugin (auto-detects platform)
  aide-plugin uninstall   Remove aide plugin from platform config
  aide-plugin status      Show current installation status
  aide-plugin mcp         Start MCP server (delegates to aide-wrapper)
  aide-plugin hook <name> Dispatch a hook by name (Codex / Antigravity hooks.json)
  aide-plugin --help      Show this help message

Options:
  --platform codex|opencode|antigravity
                              Target platform (also accepted positionally,
                              e.g. \`install antigravity\`; auto-detected if omitted)
  --project                   Apply to project-level config instead of global
  --no-mcp                    Skip MCP registration (OpenCode / Antigravity install)
  --plugin-path <directory>   Use a local Aide build (OpenCode install)

Available hooks:
  ${listHooks().join(", ")}

Examples:
  bunx @jmylchreest/aide-plugin install
  aide-plugin install --platform codex
  aide-plugin install --platform antigravity
  aide-plugin install --project
  aide-plugin hook session-start`);
}

async function main(): Promise<void> {
  if (
    ["install", "uninstall", "status"].includes(command ?? "") &&
    args.slice(1).some((arg) => arg === "--help" || arg === "-h")
  ) {
    printUsage();
    return;
  }

  switch (command) {
    case "install":
      await (await import("./install.js")).install(parseConfigFlags());
      break;
    case "uninstall":
      await (await import("./uninstall.js")).uninstall(parseConfigFlags());
      break;
    case "status":
      await (await import("./status.js")).status(parseConfigFlags());
      break;
    case "mcp":
      await (await import("./mcp.js")).mcp(args.slice(1));
      break;
    case "hook": {
      const parsedHook = parseArgs({
        args: args.slice(1),
        allowPositionals: true,
        options: {
          platform: { type: "string" },
        },
      });
      const hookName = parsedHook.positionals[0];
      if (!hookName) {
        console.error(
          `Missing hook name.\nAvailable hooks: ${listHooks().join(", ")}`,
        );
        process.exit(1);
      }
      const hookPlatform =
        parsedHook.values.platform ??
        (process.env.AIDE_PLATFORM === "antigravity" ? "antigravity" : "codex");
      if (hookPlatform !== "codex" && hookPlatform !== "antigravity") {
        throw new Error('Hook platform must be "codex" or "antigravity".');
      }
      await dispatchHook(hookName, hookPlatform);
      break;
    }
    case "--help":
    case "-h":
    case "help":
      printUsage();
      break;
    default:
      if (command) {
        console.error(`Unknown command: ${command}\n`);
      }
      printUsage();
      process.exit(command ? 1 : 0);
  }
}

main().catch((err) => {
  console.error(`Error: ${err instanceof Error ? err.message : String(err)}`);
  process.exit(1);
});
