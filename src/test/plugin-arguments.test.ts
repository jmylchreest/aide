import { spawnSync } from "node:child_process";
import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, beforeEach, expect, it } from "vitest";
import { addAideToConfig, removeAideFromConfig } from "../cli/config.js";
import { localPlugin } from "../cli/install.js";

let home: string;
beforeEach(() => {
  home = mkdtempSync(join(tmpdir(), "aide plugin "));
});
afterEach(() => rmSync(home, { recursive: true, force: true }));

function run(...args: string[]) {
  return spawnSync("bun", [join(__dirname, "../cli/index.ts"), ...args], {
    cwd: home,
    encoding: "utf8",
    env: {
      ...process.env,
      HOME: home,
      USERPROFILE: home,
      CODEX_HOME: join(home, "custom"),
      XDG_CONFIG_HOME: home,
    },
  });
}

it("keeps help and invalid options read-only for both install and uninstall", () => {
  const config = join(home, "opencode.json");
  const original = '{"plugin":["@jmylchreest/aide-plugin"]}';
  writeFileSync(config, original);
  for (const command of ["install", "uninstall"]) {
    for (const flag of ["--help", "-h", "--projet", "--platform"]) {
      const result = run(command, "opencode", "--project", flag);
      if (flag === "--help" || flag === "-h") {
        expect(result.status).toBe(0);
        expect(result.stdout).toContain("Usage:");
      } else {
        expect(result.status).toBe(1);
      }
      expect(readFileSync(config, "utf8")).toBe(original);
    }
  }
});

it("resolves the built package and local MCP launcher for both host APIs", () => {
  const dir = join(home, "packages/opencode-plugin");
  for (const path of ["src/opencode", "src/cli", "bin"]) {
    mkdirSync(join(dir, path), { recursive: true });
  }
  writeFileSync(
    join(dir, "package.json"),
    '{"name":"@jmylchreest/aide-plugin"}',
  );
  expect(() => localPlugin(home, "2.0.0")).toThrow("copy-src");
  for (const path of [
    "src/opencode/index.ts",
    "src/cli/index.ts",
    "bin/aide-wrapper.ts",
  ]) {
    writeFileSync(join(dir, path), "");
  }
  expect(localPlugin(home, "1.19.6").entry).toBe(
    join(dir, "src/opencode/index.ts"),
  );
  const local = localPlugin(dir, "2.4.3");
  const config = addAideToConfig({}, { local });
  expect(config.plugin).toEqual([dir]);
  expect(config.mcp?.aide?.command).toEqual(local.command);
  expect(removeAideFromConfig(config).plugin).toBeUndefined();
  expect(local).toMatchObject({
    entry: dir,
    command: ["bun", join(dir, "src/cli/index.ts"), "mcp"],
  });
});

it("uses CODEX_HOME for install, status and uninstall without redirecting project config", () => {
  const custom = join(home, "custom");
  mkdirSync(custom);
  writeFileSync(
    join(custom, "config.toml"),
    '[plugins."aide@aide"]\nenabled = true\n',
  );
  expect(run("install", "codex").status).toBe(0);
  expect(existsSync(join(custom, "hooks.json"))).toBe(true);
  const status = run("status", "codex");
  expect(status.stdout).toContain(join(custom, "config.toml"));
  expect(status.stdout).toContain(join(home, ".codex", "config.toml"));
  expect(run("uninstall", "codex").status).toBe(0);
  expect(run("status", "codex").stdout).not.toContain("hooks: registered");
  expect(existsSync(join(home, ".codex"))).toBe(false);
});
