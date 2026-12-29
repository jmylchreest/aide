#!/usr/bin/env node
/**
 * AIDE Binary Downloader
 *
 * Downloads the aide binary from GitHub releases.
 *
 * Usage:
 *   node dist/lib/aide-downloader.js --plugin    # Install to plugin's bin/ (postinstall)
 *   node dist/lib/aide-downloader.js --cwd /path # Install to project's .aide/bin/
 *
 * The binary is downloaded from the release matching the plugin version.
 */

import { realpathSync } from "fs";
import { join } from "path";
import { fileURLToPath } from "url";
import { findProjectRoot } from "./project-root.js";
import { loadGlobalConfig } from "../core/session-init.js";
import { getRunningPluginRoot } from "./plugin-version.js";
import { binaryLocation, releaseVersion } from "./binary-runtime.js";
import { downloadAideBinary } from "./binary-install.js";
export {
  downloadAideBinary,
  getBinaryName,
  getDownloadUrls,
  type DownloadResult,
} from "./binary-install.js";
export { getBinaryVersion } from "./binary-runtime.js";
export { findAideBinary } from "./hook-utils.js";

export interface EnsureResult {
  binary: string | null;
  error: string | null; // Critical error (can't use AIDE)
  warning: string | null; // Soft warning (update available, etc.)
  downloaded: boolean; // Whether we downloaded the binary this time
}

export const getPluginRoot = getRunningPluginRoot;

export function getPluginVersion(opts: { pluginRoot?: string } = {}) {
  return releaseVersion(opts.pluginRoot ?? getPluginRoot());
}

/** Use the same plugin root and release policy as the MCP wrapper. */
export async function ensureAideBinary(_cwd?: string): Promise<EnsureResult> {
  const location = binaryLocation(getPluginRoot());
  const result = {
    binary: location.binary,
    error: null,
    warning: null,
    downloaded: false,
  };
  if (location.binary) return result;
  if (location.dev || !location.version)
    return {
      ...result,
      error: location.dev
        ? "Build the local AIDE binary before starting a development session."
        : "No release version in the installed AIDE plugin.",
    };
  const install = await downloadAideBinary(location.dest, {
    pluginVersion: location.version,
    quiet: true,
  });
  return {
    ...result,
    binary: install.path,
    error: install.success ? null : install.message,
    downloaded: install.success && !install.cached,
  };
}

// --- CLI Mode ---
// Run as standalone script for postinstall or manual download

async function main() {
  const args = process.argv.slice(2);

  let destDir: string | null = null;
  let force = false;
  let pluginVersion: string | undefined;
  let pluginMode = false;

  for (let i = 0; i < args.length; i++) {
    if (args[i] === "--plugin") {
      pluginMode = true;
    } else if (args[i] === "--cwd" && args[i + 1]) {
      destDir = join(args[i + 1], ".aide", "bin");
      i++;
    } else if (args[i] === "--dest" && args[i + 1]) {
      destDir = args[i + 1];
      i++;
    } else if (args[i] === "--version" && args[i + 1]) {
      pluginVersion = args[++i];
    } else if (args[i] === "--force") {
      force = true;
    } else if (args[i] === "--help" || args[i] === "-h") {
      console.log(`AIDE Binary Downloader

Usage: node aide-downloader.js [options]

Options:
  --plugin      Install to plugin's bin/ directory (used by postinstall)
  --cwd <path>  Install to <path>/.aide/bin/
  --dest <path> Install to specific directory
  --version <v> Require this plugin version (ignores inherited plugin roots)
  --force       Download even if binary exists
  --help        Show this help

Downloads the aide binary from GitHub releases.
`);
      process.exit(0);
    }
  }

  // Determine destination
  if (pluginMode) {
    const pluginRoot = getPluginRoot();
    if (!pluginRoot) {
      console.error("Error: Could not determine plugin root directory");
      process.exit(1);
    }
    destDir = join(pluginRoot, "bin");
  } else if (!destDir) {
    // Default: resolve to the project root rather than blindly using cwd.
    // Matches the SessionStart hook so the CLI fallback never plants an
    // orphan .aide/bin/ in a subdirectory of a git repo.
    const { root, hasMarker } = findProjectRoot(process.cwd());
    if (!hasMarker) {
      const requireGit = loadGlobalConfig().requireGit ?? true;
      if (requireGit) {
        console.error(
          `[aide] No .git/ or .aide/ found walking up from ${process.cwd()}. ` +
            `Set \`requireGit\`: false in ~/.aide/config/aide.json or pass --cwd / --dest to install anyway.`,
        );
        process.exit(1);
      }
      console.error(
        `[aide] No project root found, installing into ${process.cwd()} (requireGit=false).`,
      );
    }
    destDir = join(hasMarker ? root : process.cwd(), ".aide", "bin");
  }

  // Progress goes to stderr: callers like aide-wrapper may be fronting an
  // MCP stdio server, where stdout is reserved for JSON-RPC.
  const result = await downloadAideBinary(destDir, {
    force,
    pluginVersion,
    quiet: false,
    useStderr: true,
  });

  if (result.success) {
    process.exit(0);
  } else {
    process.exit(1);
  }
}

// Run CLI if executed directly
// Use realpath to handle symlinks (e.g., src-office -> dtkr4-cnjjf)
const isMain = (() => {
  try {
    const scriptPath = realpathSync(fileURLToPath(import.meta.url));
    const argPath = realpathSync(process.argv[1]);
    return scriptPath === argPath;
  } catch {
    return false;
  }
})();

if (isMain) {
  main().catch((err) => {
    console.error("Error:", err);
    process.exit(1);
  });
}
