#!/usr/bin/env node
// SessionStart uses Node to report a missing Bun installation. Other Claude
// hooks run this through Bun directly. Preserve the host's stdin for the hook.
import { spawnSync } from "node:child_process";
import { existsSync, readFileSync } from "node:fs";
import { homedir } from "node:os";
import { createRequire } from "node:module";
import { dirname, join, delimiter, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const [hook, ...rest] = process.argv.slice(2);
const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const exe = process.platform === "win32" ? "bun.exe" : "bun";
const bun = process.versions.bun
  ? process.execPath
  : (process.env.PATH || "")
      .split(delimiter)
      .filter(Boolean)
      .map((dir) => join(dir, exe))
      .find((path) => existsSync(path));
if (!bun) {
  process.stderr.write(
    "aide: Bun missing from PATH. Install it from https://bun.sh and restart Claude Code.\n",
  );
  process.exit(0);
}

function ready(at) {
  const req = createRequire(join(at, "package.json"));
  try {
    for (const name of ["which", "smol-toml", "cross-spawn"]) {
      if (!existsSync(join(at, "node_modules", name, "package.json")))
        return false;
      req.resolve(name);
    }
    return true;
  } catch {
    return false;
  }
}

const env = { ...process.env, AIDE_PLUGIN_ROOT: root };
// Antigravity guarantees PLUGIN_DATA to MCP servers. Hook processes also
// need a stable writable location if the host only supplies the plugin cwd.
if (rest.includes("antigravity")) {
  delete env.CLAUDE_PLUGIN_DATA;
  env.PLUGIN_DATA ||= join(
    homedir(),
    ".gemini",
    env.ANTIGRAVITY_CLI ? "antigravity-cli" : "antigravity",
    "plugin_data",
    "aide",
  );
}
if (!ready(root)) {
  const { version } = JSON.parse(
    readFileSync(join(root, "package.json"), "utf8"),
  );
  if (!/^\d+\.\d+\.\d+$/.test(version))
    throw new Error("Invalid AIDE plugin version");
  const data = env.CLAUDE_PLUGIN_DATA || env.PLUGIN_DATA || join(root, ".aide");
  const deps = join(data, "dependencies", version);
  if (!existsSync(join(deps, ".ready")) || !ready(deps)) {
    const install = spawnSync(
      bun,
      ["--no-install", join(root, "bin", "hook-dependencies.ts"), deps],
      {
        stdio: ["ignore", "ignore", "inherit"],
        timeout: 20000,
      },
    );
    if (install.status !== 0 || !existsSync(join(deps, ".ready"))) {
      process.stderr.write(
        "aide: Could not provision hook dependencies. Check Bun and registry availability.\n",
      );
      process.exit(1);
    }
  }
  env.NODE_PATH = [join(deps, "node_modules"), env.NODE_PATH]
    .filter(Boolean)
    .join(delimiter);
}
const result = spawnSync(bun, ["--no-install", hook, ...rest], {
  stdio: "inherit",
  env,
});
if (result.error) throw result.error;
process.exit(result.status ?? 1);
