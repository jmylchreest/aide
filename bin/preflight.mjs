#!/usr/bin/env node
// preflight.mjs — ensure Bun exists before running an aide hook.
//
// Invoked as: node preflight.mjs <hook.ts> [args...]
//   - Bun on PATH  → delegates to `bun <hook.ts> ...` (stdio inherited, so the
//     hook's stdin JSON and stdout response pass straight through).
//   - Bun missing  → prints one clear, aide-branded notice and exits 0, so the
//     situation is obvious and traceable instead of a cryptic hook failure.
//
// Runs on plain Node (no Bun) so it works as the bootstrap guard. It prefers the
// `which` package (the project's cross-platform lookup convention) but falls
// back to a manual PATH scan: on a fresh marketplace install node_modules may
// not be restored yet, and the guard must not crash on the very thing it checks.
import { spawnSync } from "node:child_process";
import { existsSync } from "node:fs";
import { createRequire } from "node:module";
import { dirname, join, delimiter, resolve } from "node:path";
import { fileURLToPath } from "node:url";

async function findBun() {
  try {
    const which = (await import("which")).default;
    return which.sync("bun", { nothrow: true });
  } catch {
    const exe = process.platform === "win32" ? "bun.exe" : "bun";
    for (const dir of (process.env.PATH || "").split(delimiter)) {
      if (dir && existsSync(join(dir, exe))) return join(dir, exe);
    }
    return null;
  }
}

const [hook, ...rest] = process.argv.slice(2);
const bun = await findBun();

if (!bun) {
  process.stderr.write(
    "\n⚠ aide: 'bun' was not found on your PATH.\n" +
      "  aide's lifecycle hooks run on the Bun runtime.\n" +
      "  Install it from https://bun.sh, then restart your assistant.\n\n",
  );
  process.exit(0);
}

// On a fresh git/marketplace plugin install, node_modules/ may not exist yet
// when SessionStart runs before the MCP wrapper finishes bootstrapping.
const pluginRoot = resolve(dirname(fileURLToPath(import.meta.url)), "..");
let depsReady = false;
try {
  createRequire(import.meta.url).resolve("which");
  depsReady = true;
} catch {
  depsReady = false;
}
if (!depsReady && existsSync(join(pluginRoot, "package.json")) && !existsSync(join(pluginRoot, "node_modules"))) {
  spawnSync(bun, ["install", "--frozen-lockfile"], {
    cwd: pluginRoot,
    stdio: ["ignore", "pipe", "pipe"],
    timeout: 60000,
  });
}

const res = spawnSync(bun, [hook, ...rest], { stdio: "inherit" });
process.exit(res.status ?? 0);
