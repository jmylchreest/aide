import { execFileSync } from "node:child_process";

import { getBinaryPackageName } from "./binary-resolve.js";

export const PLUGIN = "@jmylchreest/aide-plugin";
export function exactRelease(value: string): string {
  if (
    !/^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)$/.test(value) ||
    value === "0.0.0"
  )
    throw new Error("Expected a published stable AIDE version (X.Y.Z)");
  return value;
}

/** Only explicit release selection performs a lookup. Restoration works offline. */
export function resolveRelease(request: string): string {
  const spec = request === "latest" ? request : exactRelease(request);
  const query = (name: string) =>
    execFileSync("bun", ["info", name, "version", "--no-cache"], {
      encoding: "utf8",
      timeout: 30_000,
      stdio: ["ignore", "pipe", "pipe"],
    }).trim();
  const version = exactRelease(query(PLUGIN + "@" + spec));
  if (spec !== "latest" && spec !== version)
    throw new Error("Registry returned another release");
  const target = getBinaryPackageName();
  if (!target) throw new Error("Unsupported AIDE platform");
  if (query(target + "@" + version) !== version)
    throw new Error("Missing matching platform package for " + target);
  return version;
}

export function packageLauncher(version: string) {
  const args = [
    "--bun",
    "--package",
    PLUGIN + "@" + exactRelease(version),
    "aide-plugin",
  ];
  return {
    hookPrefix: "bunx " + args.join(" ") + " hook",
    mcpCommand: "bunx",
    mcpArgs: [...args, "mcp"],
  };
}

export function quoteArgument(value: string): string {
  return process.platform === "win32"
    ? '"' + value.replace(/"/g, '\\"') + '"'
    : "'" + value.replace(/'/g, "'\\''") + "'";
}
