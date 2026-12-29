/** Shared by hooks, the OpenCode plugin and MCP before npm dependencies exist. */
import { exactRelease } from "./release-launcher.js";
import { execFileSync } from "child_process";
import { existsSync, readFileSync, realpathSync, statSync } from "fs";
import { join, resolve } from "path";
import {
  getArchPackageSuffix,
  getBinaryFileName,
  resolveBundledBinary,
} from "./binary-resolve.js";

export function pluginDataDirectory(): string | undefined {
  return (
    process.env.PLUGIN_DATA?.trim() ||
    process.env.CLAUDE_PLUGIN_DATA?.trim() ||
    undefined
  );
}

export function releaseVersion(root: string): string | null {
  try {
    const { version } = JSON.parse(
      readFileSync(join(root, "package.json"), "utf8"),
    );
    return typeof version === "string" ? exactRelease(version) : null;
  } catch {
    return null;
  }
}

export function getBinaryVersion(binaryPath: string): string | null {
  try {
    const output = execFileSync(binaryPath, ["version"], {
      stdio: "pipe",
      timeout: 5000,
    }).toString();
    return (
      output.match(
        /\bversion\s+v?(\d+\.\d+\.\d+(?:-[\w.-]+)?(?:\+[\w.-]+)?)(?=\s|$)/i,
      )?.[1] ?? null
    );
  } catch {
    return null;
  }
}

// Avoid launching another process on every lookup in a long-lived host.
// Replacement or mutation invalidates the old result, including failures.
const versions = new Map<string, { identity: string; version: string }>();
function matches(binary: string, required: string): boolean {
  try {
    const s = statSync(binary, { bigint: true });
    const identity = [s.dev, s.ino, s.size, s.ctimeNs, s.mtimeNs].join("/");
    const cached = versions.get(binary);
    if (cached?.identity === identity)
      return isBinaryCurrent(cached.version, required);
    const version = getBinaryVersion(binary);
    if (!version) return false;
    versions.set(binary, { identity, version });
    return isBinaryCurrent(version, required);
  } catch {
    return false;
  }
}

export function isBinaryCurrent(binaryVersion: string, pluginVersion: string) {
  return binaryVersion.split("+")[0] === pluginVersion;
}

function localBuildRoot(root: string): string | null {
  const dev = process.env.AIDE_DEV_ROOT;
  if (
    dev &&
    existsSync(dev) &&
    existsSync(root) &&
    realpathSync(dev) === realpathSync(root)
  )
    return root;
  // Match the AIDE source layout, independent of the consuming project's
  // VCS markers. Packaged releases never include the developer entry point.
  const checkout = (path: string) =>
    existsSync(join(path, "scripts", "dev-toggle.ts")) &&
    existsSync(join(path, "aide", "go.mod"));
  if (
    checkout(root) &&
    !process.env.CLAUDE_PLUGIN_ROOT &&
    !process.env.PLUGIN_ROOT
  )
    return root;
  const source = resolve(root, "../..");
  if (
    root === join(source, "packages", "opencode-plugin") &&
    (checkout(source) || (dev && resolve(dev) === source))
  )
    return source;
  return null;
}

export function binaryLocation(root: string, data = pluginDataDirectory()) {
  const name = getBinaryFileName();
  const local = join(root, "bin", name);
  const version = releaseVersion(root);
  const source = localBuildRoot(root);
  const dev = source !== null;
  const dest =
    data && version
      ? join(data, "bin", version, getArchPackageSuffix() ?? "unsupported")
      : join(root, "bin");
  if (source) {
    const build = join(source, "bin", name);
    return { version, dev, dest, binary: existsSync(build) ? build : null };
  }
  if (!version && existsSync(join(root, "package.json")))
    return { version, dev, dest, binary: null };
  const bundled = resolveBundledBinary({
    pluginRoot: root,
    from: join(root, "package.json"),
  });
  const candidates = [
    bundled,
    join(dest, name),
    local,
    data && join(data, "bin", name),
  ];
  for (const candidate of new Set(candidates)) {
    if (
      candidate &&
      existsSync(candidate) &&
      (!version || matches(candidate, version))
    ) {
      return { version, dev, dest, binary: candidate };
    }
  }
  return { version, dev, dest, binary: null };
}
