// Shared by the first hook and MCP, even before hook dependencies are installed.
import {
  chmodSync,
  mkdirSync,
  renameSync,
  createWriteStream,
  mkdtempSync,
  rmSync,
} from "fs";
import { join } from "path";
import { createHash } from "crypto";
import { Readable, Transform } from "stream";
import { pipeline } from "stream/promises";
import { acquireBinaryDownloadLock } from "./binary-download-lock.js";
import { exactRelease } from "./release-launcher.js";
import {
  getBinaryVersion,
  releaseVersion,
  isBinaryCurrent,
} from "./binary-runtime.js";
import { getArchPackageSuffix, getBinaryFileName } from "./binary-resolve.js";
import { getRunningPluginRoot } from "./plugin-version.js";

export interface DownloadResult {
  success: boolean;
  path: string | null;
  message: string;
  cached: boolean;
}

export function getBinaryName(): string {
  const suffix = getArchPackageSuffix();
  if (!suffix)
    throw new Error(
      "AIDE does not publish binaries for " +
        process.platform +
        "/" +
        process.arch,
    );
  return "aide-" + suffix + (process.platform === "win32" ? ".exe" : "");
}

export function getDownloadUrls(
  opts: { pluginVersion?: string } = {},
): string[] {
  const version = opts.pluginVersion ?? releaseVersion(getRunningPluginRoot());
  if (!version) throw new Error("An exact release version is required");
  exactRelease(version);
  return [
    "https://github.com/jmylchreest/aide/releases/download/v" +
      version +
      "/" +
      getBinaryName(),
  ];
}

async function fetchAsset(url: string, signal: AbortSignal) {
  const response = await fetch(url, {
    headers: { "User-Agent": "aide-plugin" },
    signal,
  });
  if (!response.ok) {
    await response.body?.cancel();
    throw new Error(url + ": HTTP " + response.status);
  }
  return response;
}

async function expectedDigest(url: string, signal: AbortSignal) {
  const checksums = await fetchAsset(
    new URL("checksums.txt", url).href,
    signal,
  );
  const sums = (await checksums.text())
    .split(/\r?\n/)
    .map((line) => /^([0-9a-f]{64}) [ *](.+)$/i.exec(line))
    .filter((m) => m?.[2] === getBinaryName());
  if (sums.length !== 1)
    throw new Error(
      "Expected a single release checksum for " + getBinaryName(),
    );
  return sums[0]![1].toLowerCase();
}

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

  const destPath = join(destDir, getBinaryFileName());
  const requiredVersion =
    options.pluginVersion ?? releaseVersion(getRunningPluginRoot());
  let releaseLock: (() => void) | undefined;
  let stagingDir: string | undefined;
  try {
    if (!requiredVersion)
      throw new Error("An exact release version is required");
    const [url] = getDownloadUrls({ pluginVersion: requiredVersion });
    mkdirSync(destDir, { recursive: true });
    const signal = AbortSignal.timeout(45000);
    releaseLock = await acquireBinaryDownloadLock(destDir, 45000);
    // A second caller can arrive while its peer is still downloading.
    const installed = getBinaryVersion(destPath);
    if (!force && installed && isBinaryCurrent(installed, requiredVersion)) {
      return {
        success: true,
        path: destPath,
        message: "Using existing aide v" + installed,
        cached: true,
      };
    }
    const expected = await expectedDigest(url, signal);
    if (!quiet) log("[aide] Downloading " + url);
    const response = await fetchAsset(url, signal);
    const hash = createHash("sha256");
    if (!response.body) {
      throw new Error("Response body is null");
    }

    const totalBytes = Number(response.headers.get("content-length") || 0);
    let downloadedBytes = 0;
    let lastPercent = -1;

    // Stream to a temp file, then atomic rename into place.
    // destPath is never opened for writing, so exec() cannot hit ETXTBSY.
    stagingDir = mkdtempSync(join(destDir, ".aide-staging-"));
    const tmpPath = join(stagingDir, getBinaryFileName());
    const nodeStream = Readable.fromWeb(
      response.body as import("stream/web").ReadableStream,
    );
    const fileStream = createWriteStream(tmpPath, { mode: 0o600 });

    const progress = new Transform({
      transform(chunk: Buffer, _encoding, callback) {
        hash.update(chunk);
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
    if (hash.digest("hex") !== expected)
      throw new Error("Release checksum mismatch for " + getBinaryName());
    chmodSync(tmpPath, 0o755);
    const downloadedVersion = getBinaryVersion(tmpPath);
    if (
      !downloadedVersion ||
      !isBinaryCurrent(downloadedVersion, requiredVersion)
    )
      throw new Error(
        "Downloaded binary did not report required version " + requiredVersion,
      );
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
