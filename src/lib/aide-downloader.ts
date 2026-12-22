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

import {
  closeSync,
  constants,
  existsSync,
  mkdirSync,
  openSync,
  readFileSync,
  renameSync,
  realpathSync,
  createWriteStream,
  mkdtempSync,
  rmSync,
  unlinkSync,
} from "fs";
import { join, dirname } from "path";
import { execFileSync } from "child_process";
import { fileURLToPath } from "url";
import { Readable, Transform } from "stream";
import { acquireBinaryDownloadLock } from "./binary-download-lock.js";
import { pipeline } from "stream/promises";
// Canonical binary finder — import for local use, re-export for backward compat
import { findAideBinary } from "./hook-utils.js";
import { findProjectRoot } from "./project-root.js";
import { loadGlobalConfig } from "../core/session-init.js";
export { findAideBinary };

export interface DownloadResult {
  success: boolean;
  path: string | null;
  message: string;
  cached: boolean;
}

export interface EnsureResult {
  binary: string | null;
  error: string | null; // Critical error (can't use AIDE)
  warning: string | null; // Soft warning (update available, etc.)
  downloaded: boolean; // Whether we downloaded the binary this time
}

/**
 * Get the plugin version from package.json
 *
 * Accepts an optional explicit `pluginRoot` to bypass the env-var lookup
 * (AIDE_PLUGIN_ROOT / CLAUDE_PLUGIN_ROOT). Callers that know better than
 * the env — e.g. install.ts running from `bunx` while a parent OpenCode
 * session has set the env to a stale cache — should pass an explicit root.
 */
export function getPluginVersion(
  opts: { pluginRoot?: string } = {},
): string | null {
  const root = opts.pluginRoot ?? getPluginRoot();
  if (!root) return null;

  try {
    const pkgPath = join(root, "package.json");
    if (existsSync(pkgPath)) {
      const pkg = JSON.parse(readFileSync(pkgPath, "utf-8"));
      if (pkg.version && pkg.version !== "0.0.0") {
        return pkg.version;
      }
    }
  } catch {
    // skip invalid files
  }

  return null;
}

/**
 * Get the version of an installed aide binary
 * Returns full semver including prerelease (e.g., "0.0.5-dev.21+abc1234")
 */
export function getBinaryVersion(binaryPath: string): string | null {
  try {
    const output = execFileSync(binaryPath, ["version"], {
      stdio: "pipe",
      timeout: 5000,
    })
      .toString()
      .trim();
    // Match full semver: 0.0.5-dev.21+abc1234 or plain 0.0.4
    const match = output.match(
      /(\d+\.\d+\.\d+(?:-[a-zA-Z0-9.]+)?(?:\+[a-zA-Z0-9.]+)?)/,
    );
    return match ? match[1] : null;
  } catch {
    return null;
  }
}

/**
 * Check if a version string is a dev/prerelease build
 */
export function isDevBuild(version: string): boolean {
  return version.includes("-dev.");
}

/**
 * Extract the base semver (major.minor.patch) from a full version string
 * e.g., "0.0.5-dev.21+abc1234" → "0.0.5"
 */
export function getBaseVersion(version: string): string {
  return version.split(/[+-]/)[0];
}

/**
 * Check the latest release version from GitHub API
 * Returns null if check fails (network error, rate limit, etc.)
 */
export async function getLatestGitHubVersion(): Promise<string | null> {
  try {
    const controller = new AbortController();
    const timeout = setTimeout(() => controller.abort(), 5000);

    const response = await fetch(
      "https://api.github.com/repos/jmylchreest/aide/releases/latest",
      {
        headers: {
          Accept: "application/vnd.github.v3+json",
          "User-Agent": "aide-plugin",
        },
        signal: controller.signal,
      },
    );

    clearTimeout(timeout);

    if (!response.ok) {
      return null;
    }

    const data = (await response.json()) as { tag_name?: string };
    // tag_name is typically "v0.0.4", strip the "v"
    const tagName = data.tag_name;
    if (tagName && tagName.startsWith("v")) {
      return tagName.slice(1);
    }
    return tagName || null;
  } catch {
    // Network error, timeout, etc. - don't block on this
    return null;
  }
}

/**
 * Compare semantic versions
 * Returns: -1 if a < b, 0 if a == b, 1 if a > b
 */
export function compareVersions(a: string, b: string): number {
  const partsA = a.split(".").map(Number);
  const partsB = b.split(".").map(Number);

  for (let i = 0; i < 3; i++) {
    const numA = partsA[i] || 0;
    const numB = partsB[i] || 0;
    if (numA < numB) return -1;
    if (numA > numB) return 1;
  }
  return 0;
}

/**
 * Get the platform-specific binary name
 */
export function getBinaryName(): string {
  const platform = process.platform;
  const arch = process.arch;
  const goos = platform === "win32" ? "windows" : platform;
  const goarch = arch === "x64" ? "amd64" : arch;
  const ext = platform === "win32" ? ".exe" : "";
  return `aide-${goos}-${goarch}${ext}`;
}

/**
 * Get download URLs for the current platform, in priority order.
 * Returns the versioned URL first (exact match), then the latest release
 * URL as a fallback. The fallback handles the race condition where the
 * marketplace pulls the new plugin version before the release action
 * has finished publishing binary artifacts.
 */
/**
 * Build GitHub release URLs to download the aide binary from.
 *
 * Pass `pluginVersion` to pin the URL to a specific release tag (skips
 * env-var lookup). When omitted, falls back to `getPluginVersion()` which
 * reads from `AIDE_PLUGIN_ROOT` / `CLAUDE_PLUGIN_ROOT` env or the script's
 * own package.json.
 */
export function getDownloadUrls(
  opts: { pluginVersion?: string } = {},
): string[] {
  const binaryName = getBinaryName();
  const version = opts.pluginVersion ?? getPluginVersion();

  if (version) {
    return [
      `https://github.com/jmylchreest/aide/releases/download/v${version}/${binaryName}`,
      `https://github.com/jmylchreest/aide/releases/latest/download/${binaryName}`,
    ];
  }

  return [
    `https://github.com/jmylchreest/aide/releases/latest/download/${binaryName}`,
  ];
}

/**
 * Get the plugin root directory (where package.json lives)
 */
export function getPluginRoot(): string | null {
  // Check AIDE_PLUGIN_ROOT, CLAUDE_PLUGIN_ROOT, or Antigravity PLUGIN_ROOT env var
  const envRoot =
    process.env.AIDE_PLUGIN_ROOT ||
    process.env.CLAUDE_PLUGIN_ROOT ||
    process.env.PLUGIN_ROOT;
  if (envRoot && existsSync(join(envRoot, "package.json"))) {
    return envRoot;
  }

  // Calculate from this script's location: dist/lib/aide-downloader.js -> ../../
  try {
    const scriptPath = fileURLToPath(import.meta.url);
    const pluginRoot = join(dirname(scriptPath), "..", "..");
    if (existsSync(join(pluginRoot, "package.json"))) {
      return pluginRoot;
    }
  } catch {
    // import.meta.url not available
  }

  return null;
}

// findAideBinary is imported from hook-utils.ts and re-exported at the top.
// See hook-utils.ts for the canonical implementation.

/**
 * Download aide binary
 *
 * @param destDir - Directory to install the binary (e.g., plugin's bin/ or project's .aide/bin/)
 * @param options - Download options
 */
export async function downloadAideBinary(
  destDir: string,
  options: {
    force?: boolean;
    quiet?: boolean;
    useStderr?: boolean;
    pluginVersion?: string;
  } = {},
): Promise<DownloadResult> {
  const { force = false, quiet = false, useStderr = false } = options;

  // Use stderr for output when called from hooks (stdout reserved for JSON)
  const log = useStderr ? console.error : console.log;

  const ext = process.platform === "win32" ? ".exe" : "";
  const destPath = join(destDir, `aide${ext}`);

  const requiredVersion = options.pluginVersion ?? getPluginVersion();
  const urls = getDownloadUrls({ pluginVersion: requiredVersion ?? undefined });
  let releaseLock: (() => void) | undefined;
  let stagingDir: string | undefined;

  try {
    mkdirSync(destDir, { recursive: true });
    releaseLock = await acquireBinaryDownloadLock(destDir);

    // Recheck under the shared lock: a hook or another MCP startup may have
    // installed the required version while this caller waited. Never downgrade.
    const installed = getBinaryVersion(destPath);
    if (
      !force &&
      installed &&
      (!requiredVersion ||
        compareVersions(
          getBaseVersion(installed),
          getBaseVersion(requiredVersion),
        ) >= 0)
    ) {
      return {
        success: true,
        path: destPath,
        message: `Using existing aide v${installed} at ${destPath}`,
        cached: true,
      };
    }

    // Try each URL in priority order, falling back on HTTP 404.
    // This handles the race where the marketplace pulls a new plugin version
    // before the release action has finished publishing binaries.
    let response: Response | null = null;

    for (const url of urls) {
      if (!quiet) {
        log(`[aide] Downloading from: ${url}`);
      }
      const resp = await fetch(url, {
        headers: { "User-Agent": "aide-plugin" },
        signal: AbortSignal.timeout(60000),
      });
      if (resp.ok) {
        response = resp;
        break;
      }
      await resp.body?.cancel();
      if (resp.status === 404 && url !== urls[urls.length - 1]) {
        if (!quiet) {
          log(`[aide] Release not found (HTTP 404), trying fallback...`);
        }
        continue;
      }
      throw new Error(`HTTP ${resp.status}: ${resp.statusText}`);
    }

    if (!response || !response.ok) {
      throw new Error("All download URLs failed");
    }

    if (!response.body) {
      throw new Error("Response body is null");
    }

    const totalBytes = Number(response.headers.get("content-length") || 0);
    let downloadedBytes = 0;
    let lastPercent = -1;

    // Stream to a temp file, then atomic rename into place.
    // destPath is never opened for writing, so exec() cannot hit ETXTBSY.
    stagingDir = mkdtempSync(join(destDir, ".aide-staging-"));
    const tmpPath = join(stagingDir, `aide${ext}`);
    const nodeStream = Readable.fromWeb(
      response.body as import("stream/web").ReadableStream,
    );
    const fileStream = createWriteStream(tmpPath, { mode: 0o755 });

    const progress = new Transform({
      transform(chunk: Buffer, _encoding, callback) {
        downloadedBytes += chunk.length;
        if (downloadedBytes > 200 * 1024 * 1024) {
          callback(new Error("Binary download exceeds 200 MiB"));
          return;
        }
        if (!quiet && totalBytes > 0) {
          const percent = Math.floor((downloadedBytes / totalBytes) * 100);
          if (percent !== lastPercent) {
            lastPercent = percent;
            const mb = (downloadedBytes / 1024 / 1024).toFixed(1);
            const totalMb = (totalBytes / 1024 / 1024).toFixed(1);
            log(`[aide] Downloading... ${mb}/${totalMb} MB (${percent}%)`);
          }
        }
        callback(null, chunk);
      },
    });

    await pipeline(nodeStream, progress, fileStream);
    const downloadedVersion = getBinaryVersion(tmpPath);
    if (!downloadedVersion)
      throw new Error("Downloaded binary is not executable or has no version");
    if (
      requiredVersion &&
      compareVersions(
        getBaseVersion(downloadedVersion),
        getBaseVersion(requiredVersion),
      ) < 0
    ) {
      throw new Error(
        `Downloaded aide v${downloadedVersion} is older than required v${requiredVersion}; release assets may not be published yet`,
      );
    }
    // Keep the existing executable until its replacement has been validated.
    // If Windows refuses replacement of an in-use executable, leave it intact.
    renameSync(tmpPath, destPath);

    if (!quiet) {
      log(`[aide] ✓ Binary installed successfully`);
    }

    return {
      success: true,
      path: destPath,
      message: `Downloaded aide to ${destPath}`,
      cached: false,
    };
  } catch (err) {
    const errorMsg = err instanceof Error ? err.message : String(err);

    if (!quiet) {
      log(`[aide] ✗ Download failed: ${errorMsg}`);
    }

    return {
      success: false,
      path: null,
      message: `Failed to download aide: ${errorMsg}`,
      cached: false,
    };
  } finally {
    try {
      if (stagingDir) rmSync(stagingDir, { recursive: true, force: true });
    } finally {
      releaseLock?.();
    }
  }
}

/**
 * Ensure aide binary is present with version checking and auto-download
 *
 * This function:
 * 1. Checks if binary exists
 * 2. Verifies binary version matches plugin version
 * 3. Auto-downloads if missing or version mismatch
 * 4. Checks GitHub for newer releases (non-blocking)
 * 5. Returns warnings for plugin updates
 */
export async function ensureAideBinary(cwd?: string): Promise<EnsureResult> {
  const pluginRoot = getPluginRoot();
  const pluginVersion = getPluginVersion();

  let downloaded = false;
  let warning: string | null = null;

  // Step 1: Check for existing binary
  let binaryPath = findAideBinary(cwd);
  const binaryVersion = binaryPath ? getBinaryVersion(binaryPath) : null;

  // Step 2: Check version match
  // Skip download if the binary is a dev build with base version >= plugin version
  // (i.e., a locally-built binary that's ahead of the released plugin)
  const isNewerDev =
    binaryVersion &&
    pluginVersion &&
    isDevBuild(binaryVersion) &&
    compareVersions(getBaseVersion(binaryVersion), pluginVersion) >= 0;

  const needsDownload =
    !binaryPath ||
    !binaryVersion ||
    (pluginVersion !== null &&
      compareVersions(
        getBaseVersion(binaryVersion),
        getBaseVersion(pluginVersion),
      ) < 0);

  if (isNewerDev) {
    console.error(
      `[aide] Dev build v${binaryVersion} (base ${getBaseVersion(binaryVersion!)} >= plugin v${pluginVersion}), skipping download`,
    );
  }

  if (needsDownload) {
    // Can't download without plugin root
    if (!pluginRoot) {
      return {
        binary: binaryPath,
        error: binaryPath
          ? null
          : "AIDE binary not found and plugin root could not be determined for download",
        warning: null,
        downloaded: false,
      };
    }

    const explicitPluginData = process.env.PLUGIN_DATA?.trim();
    const ext = process.platform === "win32" ? ".exe" : "";
    const rootBinDir = join(pluginRoot, "bin");
    const rootBin = join(rootBinDir, `aide${ext}`);
    const dataBinDir = explicitPluginData ? join(explicitPluginData, "bin") : "";
    const dataBin = dataBinDir ? join(dataBinDir, `aide${ext}`) : "";
    const isWritable = (dir: string): boolean => {
      const probe = join(
        dir,
        `.aide-write-probe-${process.pid}-${Date.now()}`,
      );
      try {
        const fd = openSync(
          probe,
          constants.O_CREAT | constants.O_EXCL | constants.O_WRONLY,
          0o600,
        );
        closeSync(fd);
        unlinkSync(probe);
        return true;
      } catch {
        return false;
      }
    };
    const isCurrent = (bin: string): boolean => {
      if (!existsSync(bin)) return false;
      const v = getBinaryVersion(bin);
      if (!v) return false;
      return (
        pluginVersion === null ||
        compareVersions(getBaseVersion(v), getBaseVersion(pluginVersion)) >= 0
      );
    };
    const destDir =
      explicitPluginData &&
      (!existsSync(rootBin) ||
        isCurrent(dataBin) ||
        (!isCurrent(rootBin) && !isWritable(rootBinDir)))
        ? dataBinDir
        : rootBinDir;
    const reason = !binaryPath
      ? "not found"
      : `outdated (v${binaryVersion} → v${pluginVersion})`;

    // Print to stderr so user sees progress (stdout is reserved for JSON hook response)
    console.error(
      `[aide] Binary ${reason}, downloading v${pluginVersion || "latest"}...`,
    );

    // Auto-download
    const result = await downloadAideBinary(destDir, {
      pluginVersion: pluginVersion ?? undefined,
      quiet: false,
      useStderr: true,
    });

    if (result.success && result.path) {
      binaryPath = result.path;
      downloaded = true;
    } else {
      // Download failed - return error with manual instructions
      const platform =
        process.platform === "win32" ? "windows" : process.platform;
      const arch = process.arch === "x64" ? "amd64" : process.arch;
      const ext = process.platform === "win32" ? ".exe" : "";
      const binaryName = `aide-${platform}-${arch}${ext}`;

      const errorMsg = `**AIDE Binary ${!binaryPath ? "Not Found" : "Outdated"}**

Auto-download failed: ${result.message}

**Manual fix:**
\`\`\`bash
# Download the binary
curl -fSL "https://github.com/jmylchreest/aide/releases/download/v${pluginVersion || "latest"}/${binaryName}" -o "${destDir}/aide${ext}"
chmod +x "${destDir}/aide${ext}"
\`\`\`

Or visit: https://github.com/jmylchreest/aide/releases`;

      return {
        binary: null,
        error: errorMsg,
        warning: null,
        downloaded: false,
      };
    }
  }

  // Step 3: Check for newer GitHub release (non-blocking)
  if (pluginVersion) {
    try {
      console.error(`[aide] Checking for updates...`);
      const latestVersion = await getLatestGitHubVersion();
      if (latestVersion && compareVersions(pluginVersion, latestVersion) < 0) {
        warning = `**AIDE Update Available**

A newer version of AIDE is available: **v${latestVersion}** (you have v${pluginVersion})

\`\`\`bash
claude plugin update aide
\`\`\`

Then restart Claude Code to use the new version.`;
      }
    } catch {
      // Ignore - version check is best-effort
    }
  }

  return {
    binary: binaryPath,
    error: null,
    warning,
    downloaded,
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
