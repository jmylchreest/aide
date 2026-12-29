import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { spawnSync } from "child_process";
import {
  chmodSync,
  copyFileSync,
  cpSync,
  readFileSync,
  mkdirSync,
  mkdtempSync,
  realpathSync,
  rmSync,
  writeFileSync,
} from "fs";
import { tmpdir } from "os";
import { join } from "path";

import {
  getArchPackageSuffix,
  getBinaryPackageName,
} from "../lib/binary-resolve.js";
let dir: string;
let root: string;
let stale: string;

// These executable fixtures use /bin/sh. The installer and process-lock tests
// exercise the platform-independent implementation on Windows too.
describe.skipIf(process.platform === "win32")("MCP wrapper startup", () => {
  beforeEach(() => {
    dir = mkdtempSync(join(tmpdir(), "aide-wrapper-"));
    root = join(dir, "new plugin");
    stale = join(dir, "old plugin");
    for (const [path, version] of [
      [root, "0.2.1"],
      [stale, "0.1.18"],
    ]) {
      mkdirSync(join(path, "bin"), { recursive: true });
      writeFileSync(join(path, "package.json"), JSON.stringify({ version }));
    }
    const repo = join(import.meta.dirname, "../..");
    copyFileSync(
      join(repo, "bin/aide-wrapper.ts"),
      join(root, "bin/aide-wrapper.ts"),
    );
    cpSync(join(repo, "src/lib"), join(root, "src/lib"), { recursive: true });
    // Never fetch real releases during an offline fixture test.
    writeFileSync(join(dir, "bunfig.toml"), 'preload = ["./no-network.ts"]');
    writeFileSync(
      join(dir, "no-network.ts"),
      'globalThis.fetch=async()=>{throw new Error("fixture is offline")}',
    );
  });

  afterEach(() => {
    try {
      chmodSync(join(root, "bin"), 0o755);
    } catch {
      // ignore if directory was not created
    }
    rmSync(dir, { recursive: true, force: true });
  });

  function binary(path: string, version: string) {
    writeFileSync(
      path,
      `#!/bin/sh\nif [ "$1" = version ]; then\n  echo 'aide version ${version}'\nelse\n  printf '%s' "$AIDE_PLUGIN_ROOT"\nfi\n`,
      { mode: 0o755 },
    );
  }

  function run() {
    return spawnSync("bun", [join(root, "bin/aide-wrapper.ts"), "mcp"], {
      cwd: dir,
      env: {
        ...process.env,
        AIDE_PLUGIN_ROOT: stale,
        CLAUDE_PLUGIN_ROOT: stale,
      },
      encoding: "utf8",
      timeout: 10000,
    });
  }

  it("starts the current package's executable despite inherited stale roots", () => {
    binary(join(root, "bin/aide"), "0.2.1");
    binary(join(stale, "bin/aide"), "0.1.18");
    const result = run();
    expect(result.status, result.stderr).toBe(0);
    // The wrapper resolves physical paths, including macOS's /var symlink.
    expect(result.stdout).toBe(realpathSync(root));
  });

  it.each(["0.2.2", "0.1.18", "0.2.1-dev.1"])(
    "does not start a mismatched release %s when offline",
    (version) => {
      binary(join(root, "bin/aide"), version);
      const result = run();
      expect(result.status).toBe(1);
      expect(result.stderr).toContain("fixture is offline");
      expect(result.stdout).toBe("");
    },
  );

  it.each(["PLUGIN_DATA", "CLAUDE_PLUGIN_DATA"])(
    "uses the exact cached release from %s with a stale root",
    (key) => {
      const pluginData = join(dir, "plugin data");
      const cache = join(pluginData, "bin", "0.2.1", getArchPackageSuffix()!);
      mkdirSync(cache, { recursive: true });
      binary(join(cache, "aide"), "0.2.1");
      binary(join(root, "bin/aide"), "0.2.2");
      chmodSync(join(root, "bin"), 0o555);
      const result = spawnSync(
        "bun",
        [join(root, "bin/aide-wrapper.ts"), "mcp"],
        {
          cwd: dir,
          env: { ...process.env, [key]: pluginData },
          encoding: "utf8",
          timeout: 10000,
        },
      );
      expect(result.status, result.stderr).toBe(0);
      expect(result.stdout).toBe(realpathSync(root));
      expect(
        readFileSync(join(pluginData, "_logs", "wrapper.log"), "utf8"),
      ).toContain("Executing: " + join(cache, "aide"));
    },
  );

  it("uses the hoisted release before an inconsistent local binary", () => {
    const bundled = join(root, "node_modules", getBinaryPackageName()!, "bin");
    mkdirSync(bundled, { recursive: true });
    binary(join(bundled, "aide"), "0.2.1");
    binary(join(root, "bin/aide"), "0.2.3");
    const result = run();
    expect(result.status, result.stderr).toBe(0);
    expect(result.stdout).toBe(realpathSync(root));
  });
});
