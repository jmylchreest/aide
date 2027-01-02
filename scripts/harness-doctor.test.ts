import { afterEach, beforeEach, expect, it } from "vitest";
import { spawnSync } from "node:child_process";
import {
  mkdirSync,
  mkdtempSync,
  rmSync,
  writeFileSync,
  existsSync,
} from "node:fs";
import { join, dirname, resolve } from "node:path";
import { tmpdir } from "node:os";
import { createHash } from "node:crypto";

let home: string;
let repo: string;
const secret = "PRIVATE_TEST_VALUE";
const pkg = "@jmylchreest/aide-plugin";
const argv = (v: string) => [
  "bunx",
  "--bun",
  "--package",
  pkg + "@" + v,
  "aide-plugin",
];
const runner = resolve("scripts/harness-doctor.ts");
beforeEach(() => {
  home = mkdtempSync(join(tmpdir(), "aide-doctor-"));
  repo = join(home, "work");
  mkdirSync(repo);
});
afterEach(() => rmSync(home, { recursive: true, force: true }));
function put(path: string, value: unknown) {
  const file = join(home, path);
  mkdirSync(dirname(file), { recursive: true });
  writeFileSync(
    file,
    typeof value === "string" ? value : JSON.stringify(value),
  );
}
function run(host: string, expected: number) {
  const result = spawnSync("bun", ["--no-install", runner, repo, host], {
    encoding: "utf8",
    cwd: repo,
    env: {
      PATH: process.env.PATH,
      HOME: home,
      USERPROFILE: home,
      CODEX_HOME: join(home, ".codex"),
      XDG_CONFIG_HOME: join(home, ".config"),
    },
  });
  const output = result.stdout + result.stderr;
  expect(output).not.toContain(secret);
  expect(result.status, output).toBe(expected);
  return output;
}
function codexHook(v: string, limit?: number) {
  return {
    hooks: {
      SessionStart: [
        {
          matcher: "*",
          hooks: [
            {
              command: argv(v).join(" ") + " hook session-start",
              additionalContextLimit: limit,
            },
          ],
        },
      ],
    },
  };
}

it("separates project and user registrations and reports limits, duplicate hooks, version skew and dev owner", () => {
  put(
    ".codex/config.toml",
    '[mcp_servers.aide]\ncommand="bunx"\nargs=["@jmylchreest/aide-plugin@1.2.3","mcp"]\n',
  );
  put(".codex/hooks.json", codexHook("1.2.3", 8000));
  expect(run("codex", 0)).toContain("hook limits 8000");
  put("work/.codex/hooks.json", codexHook("1.1.1"));
  put(".codex/aide-dev-toggle/state.json", { repo: join(home, secret) });
  const output = run("codex", 1);
  for (const text of [
    "duplicate hooks",
    "version mismatch",
    "additionalContextLimit",
    "dev owner",
  ])
    expect(output).toContain(text);
});
it("reports floating native MCP and duplicate standalone registration without printing secrets", () => {
  put(
    ".codex/config.toml",
    '[plugins."aide@aide"]\nenabled=true\n[mcp_servers.aide]\ncommand="bunx"\nargs=["@jmylchreest/aide-plugin@1.0.0","mcp","' +
      secret +
      '"]\n',
  );
  put(".codex/plugins/cache/aide/aide/1.2.3/.codex-plugin/plugin.json", {
    version: "1.2.3",
    mcpServers: { aide: { command: "bunx", args: [pkg + "@latest", "mcp"] } },
  });
  const output = run("codex", 1);
  expect(output).toContain("duplicate MCP");
  expect(output).toContain("floating");
  expect(output).toContain("version mismatch");
});
it("allows matching v1 and v2 registrations, detects a second layer and ignores disabled servers", () => {
  const spec = pkg + "@1.2.3";
  put(".config/opencode/opencode.json", {
    plugin: [[spec, { key: secret }]],
    plugins: [{ package: spec }],
    mcp: {
      aide: { command: ["bunx", spec, "mcp"] },
      servers: { aide: { command: ["bunx", spec, "mcp"] } },
    },
  });
  put("work/opencode.json", {
    mcp: { aide: { enabled: false, command: ["bunx", pkg, "mcp"] } },
  });
  expect(run("opencode", 0)).toContain("v2 plugin 1.2.3");
  put("work/opencode.jsonc", '{// comment\n"plugin":["' + pkg + '@latest"]}');
  const output = run("opencode", 1);
  expect(output).toContain("duplicate plugin");
  expect(output).toContain("floating");
});
it("distinguishes a blank Antigravity MCP file from malformed settings", () => {
  const file = ".gemini/config/mcp_config.json";
  put(file, "");
  expect(run("antigravity", 0)).toContain("antigravity no detected registrations");
  put(file, `{${secret}`);
  expect(run("antigravity", 1)).toContain("malformed settings");
});

it("detects a native and standalone Antigravity collision", () => {
  const root = ".gemini/config/plugins/aide/";
  put(root + "plugin.json", { name: "aide", version: "1.2.3" });
  put(root + "mcp_config.json", {
    mcpServers: { aide: { command: "bun", args: ["wrapper", "mcp"] } },
  });
  put("work/.agents/mcp_config.json", {
    mcpServers: { aide: { command: "bunx", args: [pkg + "@1.2.3", "mcp"] } },
  });
  expect(run("antigravity", 1)).toContain("duplicate MCP");
});
it("checks Claude marketplace records and reads the local daemon registration without launching anything", () => {
  const path = join(home, "plugin");
  put(".claude/plugins/installed_plugins.json", {
    plugins: { "aide@aide": [{ installPath: path, version: "1.2.3" }] },
  });
  put("plugin/.claude-plugin/plugin.json", {
    version: "1.2.4",
    mcpServers: { aide: { command: secret } },
  });
  const id = createHash("sha256").update(repo).digest("hex");
  put(".aide/instances/" + id + ".json", {
    project_root: repo,
    version: "1.0.0",
  });
  const output = run("claude", 1);
  expect(output).toContain("registration 1.0.0");
  expect(output).toContain("registered version differs");
});
it("redacts malformed settings and never runs custom commands", () => {
  const marker = join(repo, secret);
  put("work/.mcp.json", {
    mcpServers: { aide: { command: "touch", args: [marker] } },
  });
  put(".codex/config.toml", secret + " = {");
  expect(run("all", 1)).toContain("unreadable or malformed settings");
  expect(existsSync(marker)).toBe(false);
});

it("reports the exact workspace shadow without executing the package", () => {
  put(
    ".codex/config.toml",
    '[mcp_servers.aide]\ncommand="bunx"\nargs=["-y","@jmylchreest/aide-plugin","mcp"]\n',
  );
  put("work/node_modules/@jmylchreest/aide-plugin/package.json", {
    name: pkg,
    version: "0.4.3",
  });
  const output = run("codex", 1);
  expect(output).toContain("local workspace may shadow bunx (0.4.3)");
  expect(output).toContain("entry point missing or non-executable");
});

it("rejects project env without a bootstrap command even with a cached marketplace server", () => {
  put("work/.codex/config.toml", `[mcp_servers.aide.env]\nTOKEN = "${secret}"\n`);
  put(".codex/config.toml", '[plugins."aide@aide"]\nenabled=true\n');
  put(".codex/plugins/cache/aide/aide/0.4.6/.codex-plugin/plugin.json", {
    version: "0.4.6", mcpServers: { aide: { command: "bunx", args: argv("0.4.6").slice(1).concat("mcp") } },
  });
  const result = run("codex", 1);
  expect(result).toContain("marketplace MCP 0.4.6");
  expect(result).toContain("[mcp_servers.aide.env]");
  expect(result).not.toContain("inherits user MCP");
  put(".codex/config.toml", '[mcp_servers.aide]\nurl="https://example.org"\n');
  expect(run("codex", 1)).toContain("[mcp_servers.aide.env]");
});

it("recognises a project environment override without counting a second Codex server", () => {
  put("work/.codex/config.toml", '[mcp_servers.aide.env]\nAIDE_CODE_WATCH = "1"\n');
  expect(run("codex", 1)).toContain("no user server");
  put(".codex/config.toml", '[mcp_servers.aide]\ncommand = "bunx"\nargs = ["--bun", "--package", "@jmylchreest/aide-plugin@0.4.4", "aide-plugin", "mcp"]\n');
  expect(run("codex", 0)).toContain("project inherits user MCP");
});
