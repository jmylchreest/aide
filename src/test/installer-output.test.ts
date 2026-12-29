import { execFileSync } from "node:child_process";
import {
  mkdirSync,
  mkdtempSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, beforeEach, expect, it } from "vitest";

let home: string;
beforeEach(() => {
  home = mkdtempSync(join(tmpdir(), "aide-status-"));
  mkdirSync(join(home, "project"));
  mkdirSync(join(home, ".codex"));
});
afterEach(() => rmSync(home, { recursive: true, force: true }));

function run(...args: string[]) {
  return execFileSync("bun", [join(__dirname, "../cli/index.ts"), ...args], {
    cwd: join(home, "project"),
    encoding: "utf8",
    env: {
      ...process.env,
      HOME: home,
      USERPROFILE: home,
      CODEX_HOME: join(home, ".codex"),
      XDG_CONFIG_HOME: home,
    },
  });
}

it("distinguishes a skipped OpenCode server from an existing server on reinstall", () => {
  const install = ["install", "opencode", "--project"];
  run(...install, "--no-mcp");
  expect(run(...install, "--no-mcp")).toContain("skipped (--no-mcp)");
  run(...install);
  const config = join(home, "project", "opencode.json");
  const original = readFileSync(config, "utf8");
  expect(run(...install, "--no-mcp")).toMatch(/mcp:\s+registered/);
  expect(readFileSync(config, "utf8")).toBe(original);
});

it("recognizes plugin-managed MCP and reports actual duplicate removal", () => {
  const config = join(home, ".codex", "config.toml");
  const enabled = '[plugins."aide@aide"]\nenabled = true\n';
  writeFileSync(config, enabled);
  expect(run("install", "codex")).not.toContain("Removed redundant");
  const output = run("status", "codex");
  expect(output).toContain("plugin-managed");
  expect(output).not.toMatch(/mcp:\s+not found/);
  writeFileSync(config, enabled + '[mcp_servers.aide]\ncommand = "aide-plugin"\nargs = ["mcp"]\n');
  expect(run("status", "codex")).toContain("duplicate");
  expect(run("install", "codex")).toContain("Removed redundant");
  writeFileSync(config, '[plugins."aide@aide"]\nenabled = false\n');
  expect(run("status", "codex").split("Project config:")[0]).toMatch(/mcp:\s+not found/);
});

it("preserves a direct launcher when only plugin skills are enabled", () => {
  const config = join(home, ".codex", "config.toml");
  writeFileSync(config, [
    '[plugins."aide@aide"]',
    'enabled = true',
    '[plugins."aide@aide".mcp_servers.aide]',
    'enabled = false',
    '[mcp_servers.aide]',
    'command = "bun"',
    'args = ["mcp"]',
  ].join("\n"));
  const status = run("status", "codex");
  expect(status).toMatch(/mcp:\s+registered/);
  expect(status).not.toContain("plugin-managed");
  const install = run("install", "codex");
  expect(install).toContain("already registered");
  expect(readFileSync(config, "utf8")).toContain("[mcp_servers.aide]");
});

it("distinguishes a project duplicate from an inherited user plugin", () => {
  writeFileSync(join(home, ".codex", "config.toml"), '[plugins."aide@aide"]\nenabled = true\n');
  const dir = join(home, "project", ".codex");
  mkdirSync(dir);
  writeFileSync(join(dir, "config.toml"), '[mcp_servers.aide]\ncommand = "aide-plugin"\nargs = ["mcp"]\n');
  expect(run("status", "codex").split("Project config:")[1]).toContain("duplicate");
  expect(run("install", "codex", "--project")).toContain("Removed redundant");
  expect(run("status", "codex").split("Project config:")[1]).toContain("using user plugin");
});
