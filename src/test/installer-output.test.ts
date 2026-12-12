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
  writeFileSync(config, enabled + '[mcp_servers.aide]\ncommand = "aide"\n');
  expect(run("status", "codex")).toContain("duplicate");
  expect(run("install", "codex")).toContain("Removed redundant");
  writeFileSync(config, '[plugins."aide@aide"]\nenabled = false\n');
  expect(run("status", "codex")).toMatch(/mcp:\s+not found/);
});
