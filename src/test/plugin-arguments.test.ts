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
  const binary = process.platform === "win32" ? "aide.exe" : "aide";
  expect(() => localPlugin(home, "1.19.6")).toThrow("binary");
  mkdirSync(join(home,"bin"),{recursive:true});
  for (const root of [home,dir]) writeFileSync(join(root,"bin",binary),"test");
  expect(localPlugin(home, "1.19.6").entry).toBe(
    join(dir, "src/opencode/index.ts"),
  );
  expect(() => localPlugin(dir, null)).toThrow("opencode --version");
  expect(() => localPlugin(dir, "0.9.0")).toThrow("opencode --version");
  const local = localPlugin(dir, "2.4.3");
  const config = addAideToConfig({}, { local });
  expect(config.plugin).toEqual([dir]);
  expect(config.mcp?.aide?.command).toEqual(local.command);
  expect(removeAideFromConfig(config).plugin).toBeUndefined();
  expect(local).toMatchObject({
    entry: dir,
    command: [join(dir, "bin", binary), "mcp"],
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

it("refuses to change either Codex file when the other is malformed", () => {
  const dir = join(home, "custom");
  mkdirSync(dir);
  const config = join(dir, "config.toml");
  const hooks = join(dir, "hooks.json");
  const valid = '[mcp_servers.aide]\ncommand = "aide-plugin"\nargs = ["mcp"]\n';
  for (const [toml, json] of [
    ["[broken-private", "{}"],
    [valid, '{"private":'],
    [valid, '{"hooks":{"SessionStart":{}}}'],
  ] as const) {
    writeFileSync(config, toml);
    writeFileSync(hooks, json);
    for (const command of ["install", "uninstall"]) {
      const result = run(command, "codex");
      expect(result.status).toBe(1);
      expect(result.stderr).toContain("Cannot read Codex");
      expect(result.stderr).not.toContain("private");
      expect(readFileSync(config, "utf8")).toBe(toml);
      expect(readFileSync(hooks, "utf8")).toBe(json);
    }
  }
});

it("preserves other commands in a shared Codex hook group on uninstall", () => {
  const dir = join(home, "custom");
  mkdirSync(dir);
  const path = join(dir, "hooks.json");
  const userHook = { type: "command", command: "custom-hook" };
  const aideHook = {
    type: "command",
    command: "aide-plugin hook session-start",
  };
  writeFileSync(
    path,
    JSON.stringify({
      hooks: { SessionStart: [{ hooks: [userHook, aideHook] }] },
    }),
  );
  expect(run("uninstall", "codex").status).toBe(0);
  expect(JSON.parse(readFileSync(path, "utf8")).hooks.SessionStart).toEqual([
    { hooks: [userHook] },
  ]);
});

it("finishes project uninstall when the user plugin check fails", () => {
  const user = join(home, "custom");
  const project = join(home, ".codex");
  mkdirSync(user);
  mkdirSync(project);
  writeFileSync(join(user, "config.toml"), "[broken-private");
  const config = join(project, "config.toml");
  writeFileSync(config, '[mcp_servers.aide]\ncommand = "aide-plugin"\nargs = ["mcp"]\n');
  const result = run("uninstall", "codex", "--project");
  expect(result.status).toBe(0);
  expect(result.stderr).toContain("Could not check");
  expect(result.stderr).not.toContain("private");
  expect(readFileSync(config, "utf8")).not.toContain("mcp_servers.aide");
  expect(readFileSync(join(user, "config.toml"), "utf8")).toBe("[broken-private");
});
