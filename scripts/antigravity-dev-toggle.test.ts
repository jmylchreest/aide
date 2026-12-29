import { spawnSync } from "node:child_process";
import { existsSync, mkdtempSync, readFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import which from "which";
import { it, expect } from "vitest";

const agy = which.sync("agy", { nothrow: true });
const binary = resolve(
  "bin",
  process.platform === "win32" ? "aide.exe" : "aide",
);

// Optional host smoke. CI exercises the release artifact separately in the
// offline host image. This covers the dev CLI using a real installed agy.
it.skipIf(!agy || !existsSync(binary))(
  "installs a local native Antigravity build into a fresh profile",
  () => {
    const temp = mkdtempSync(join(tmpdir(), "aide-agy-dev-"));
    const home = join(temp, "dev home");
    const env = {
      HOME: temp,
      USERPROFILE: temp,
      PATH: process.env.PATH,
      AGY_CLI_DISABLE_AUTO_UPDATE: "1",
    };
    try {
      const result = spawnSync(
        "bun",
        [
          "scripts/dev-toggle.ts",
          "dev",
          "--skip-build",
          "--platform",
          "antigravity",
          "--profile",
          home,
        ],
        { env, encoding: "utf8", timeout: 30000 },
      );
      expect(result.status, result.stderr).toBe(0);
      const list = spawnSync(agy!, ["plugin", "list", "--json"], {
        env: { ...env, HOME: home, USERPROFILE: home },
        cwd: home,
        encoding: "utf8",
        timeout: 15000,
      });
      expect(list.status, list.stderr).toBe(0);
      const entries = JSON.parse(list.stdout);
      expect(entries).toMatchObject([
        { name: "aide", enabled: true, hooks: ["aide"], mcpServers: ["aide"] },
      ]);
      const path = join(home, ".gemini/config/plugins/aide");
      expect(
        JSON.parse(readFileSync(join(path, "mcp_config.json"), "utf8"))
          .mcpServers.aide.command,
      ).toBe(binary);
      expect(readFileSync(join(path, "hooks.json"), "utf8")).toContain(
        "antigravity-dev-root.ts",
      );
      expect(existsSync(join(temp, ".gemini"))).toBe(false);
    } finally {
      rmSync(temp, { recursive: true, force: true });
    }
  },
  60000,
);
