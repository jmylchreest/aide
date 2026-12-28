/**
 * Tests for Codex CLI integration.
 *
 * Covers: TOML config reader/writer in mcp-sync, hook input normalization,
 * and Codex config generator.
 */

import { describe, it, expect, beforeEach, afterEach, vi } from "vitest";
import { isolatedTmpFs } from "./helpers/isolated-tmp-fs.js";
import {
  actualOs,
  resetModules,
} from "./helpers/runner-compat.js";
import {
  mkdtempSync,
  rmSync,
  writeFileSync,
  readFileSync,
  mkdirSync,
  existsSync,
} from "fs";
import { delimiter, join } from "path";
import { tmpdir } from "os";

vi.mock("fs", () => isolatedTmpFs());

let tempHome = "";

vi.mock("os", () => ({
  ...actualOs(),
  homedir: () => tempHome,
}));

function readJson(path: string): any {
  return JSON.parse(readFileSync(path, "utf-8"));
}

describe("Codex TOML MCP sync", () => {
  let projectDir: string;

  beforeEach(() => {
    vi.stubEnv("CODEX_HOME", undefined);
    projectDir = mkdtempSync(join(tmpdir(), "aide-codex-project-"));
    tempHome = mkdtempSync(join(tmpdir(), "aide-codex-home-"));
    resetModules();
  });

  afterEach(() => {
    vi.unstubAllEnvs();
    rmSync(projectDir, { recursive: true, force: true });
    rmSync(tempHome, { recursive: true, force: true });
  });

  it("reads Codex TOML config and syncs to canonical format", async () => {
    const { syncMcpServers } = await import("../core/mcp-sync.js");

    const codexDir = join(projectDir, ".codex");
    mkdirSync(codexDir, { recursive: true });

    writeFileSync(
      join(codexDir, "config.toml"),
      `[mcp_servers.localTool]
command = "npx"
args = ["some-tool"]

[mcp_servers.localTool.env]
TOOL_KEY = "abc"
`,
    );

    syncMcpServers("codex", projectDir);

    const canonical = readJson(
      join(projectDir, ".aide", "config", "mcp.json"),
    );
    expect(canonical.mcpServers.localTool).toBeDefined();
    expect(canonical.mcpServers.localTool.type).toBe("local");
    expect(canonical.mcpServers.localTool.command).toBe("npx");
    expect(canonical.mcpServers.localTool.args).toEqual(["some-tool"]);
    expect(canonical.mcpServers.localTool.env).toEqual({ TOOL_KEY: "abc" });
  });

  it("writes Codex TOML config preserving non-MCP content", async () => {
    const { syncMcpServers } = await import("../core/mcp-sync.js");

    const codexDir = join(projectDir, ".codex");
    mkdirSync(codexDir, { recursive: true });

    // Existing config with model settings
    writeFileSync(
      join(codexDir, "config.toml"),
      `model = "gpt-5.4"
model_provider = "openai"
`,
    );

    // Add a server via Claude Code config (will sync to Codex)
    writeFileSync(
      join(projectDir, ".mcp.json"),
      JSON.stringify({
        mcpServers: {
          myTool: {
            type: "stdio",
            command: "npx",
            args: ["my-tool"],
            env: {},
          },
        },
      }) + "\n",
    );

    syncMcpServers("codex", projectDir);

    const tomlContent = readFileSync(
      join(codexDir, "config.toml"),
      "utf-8",
    );

    // Non-MCP content preserved
    expect(tomlContent).toContain('model = "gpt-5.4"');
    expect(tomlContent).toContain('model_provider = "openai"');

    // MCP server written
    expect(tomlContent).toContain("[mcp_servers.myTool]");
    expect(tomlContent).toContain('command = "npx"');
  });

  it("syncs servers from Codex TOML to Claude Code JSON", async () => {
    const { syncMcpServers } = await import("../core/mcp-sync.js");

    const codexDir = join(projectDir, ".codex");
    mkdirSync(codexDir, { recursive: true });

    writeFileSync(
      join(codexDir, "config.toml"),
      `[mcp_servers.codexTool]
command = "bun"
args = ["run", "tool"]
`,
    );

    // Sync as Claude Code — should import from Codex
    syncMcpServers("claude-code", projectDir);

    const claudeConfig = readJson(join(projectDir, ".mcp.json"));
    expect(claudeConfig.mcpServers.codexTool).toBeDefined();
    expect(claudeConfig.mcpServers.codexTool.command).toBe("bun");
    expect(claudeConfig.mcpServers.codexTool.args).toEqual(["run", "tool"]);
  });

  it("handles remote Codex MCP servers with URL", async () => {
    const { syncMcpServers } = await import("../core/mcp-sync.js");

    const codexDir = join(projectDir, ".codex");
    mkdirSync(codexDir, { recursive: true });

    writeFileSync(
      join(codexDir, "config.toml"),
      `[mcp_servers.remoteTool]
url = "https://mcp.example.com/sse"

[mcp_servers.remoteTool.headers]
Authorization = "Bearer test-token"
`,
    );

    syncMcpServers("codex", projectDir);

    const canonical = readJson(
      join(projectDir, ".aide", "config", "mcp.json"),
    );
    expect(canonical.mcpServers.remoteTool).toBeDefined();
    expect(canonical.mcpServers.remoteTool.type).toBe("remote");
    expect(canonical.mcpServers.remoteTool.url).toBe(
      "https://mcp.example.com/sse",
    );
    expect(canonical.mcpServers.remoteTool.headers).toEqual({
      Authorization: "Bearer test-token",
    });
  });

  it("includes codex platform in gatherSources", async () => {
    const { syncMcpServers } = await import("../core/mcp-sync.js");

    // Create configs for multiple platforms
    writeFileSync(
      join(projectDir, ".mcp.json"),
      JSON.stringify({
        mcpServers: {
          claudeTool: {
            type: "stdio",
            command: "npx",
            args: ["claude-tool"],
            env: {},
          },
        },
      }) + "\n",
    );

    const codexDir = join(projectDir, ".codex");
    mkdirSync(codexDir, { recursive: true });
    writeFileSync(
      join(codexDir, "config.toml"),
      `[mcp_servers.codexTool]
command = "npx"
args = ["codex-tool"]
`,
    );

    // Sync as codex — should see both sources
    syncMcpServers("codex", projectDir);

    const toml = readFileSync(join(codexDir, "config.toml"), "utf-8");
    expect(toml).toContain("[mcp_servers.claudeTool]");
    expect(toml).toContain("[mcp_servers.codexTool]");
  });
});

describe("normalizeHookInput", () => {
  it("maps camelCase to snake_case", async () => {
    const { normalizeHookInput } = await import("../lib/hook-utils.js");

    const input = JSON.stringify({
      hookEventName: "PreToolUse",
      sessionId: "abc123",
      toolName: "Bash",
      agentId: "agent-1",
    });

    const result = JSON.parse(normalizeHookInput(input));
    expect(result.hook_event_name).toBe("PreToolUse");
    expect(result.session_id).toBe("abc123");
    expect(result.tool_name).toBe("Bash");
    expect(result.agent_id).toBe("agent-1");

    // camelCase keys removed
    expect(result.hookEventName).toBeUndefined();
    expect(result.sessionId).toBeUndefined();
  });

  it("preserves existing snake_case fields", async () => {
    const { normalizeHookInput } = await import("../lib/hook-utils.js");

    const input = JSON.stringify({
      hook_event_name: "SessionStart",
      session_id: "xyz",
      cwd: "/tmp",
    });

    const result = normalizeHookInput(input);
    // Should return original string unchanged (no normalization needed)
    expect(result).toBe(input);
  });

  it("does not overwrite existing snake_case with camelCase", async () => {
    const { normalizeHookInput } = await import("../lib/hook-utils.js");

    const input = JSON.stringify({
      hook_event_name: "correct",
      hookEventName: "wrong",
      session_id: "real-id",
    });

    const result = JSON.parse(normalizeHookInput(input));
    expect(result.hook_event_name).toBe("correct");
  });

  it("handles invalid JSON gracefully", async () => {
    const { normalizeHookInput } = await import("../lib/hook-utils.js");

    const result = normalizeHookInput("not json");
    expect(result).toBe("not json");
  });

  it("handles empty input", async () => {
    const { normalizeHookInput } = await import("../lib/hook-utils.js");

    const result = normalizeHookInput("{}");
    expect(result).toBe("{}");
  });
});

describe("Codex config generator", () => {
  let projectDir: string;

  beforeEach(() => {
    vi.stubEnv("CODEX_HOME", undefined);
    projectDir = mkdtempSync(join(tmpdir(), "aide-codex-gen-"));
    tempHome = mkdtempSync(join(tmpdir(), "aide-codex-gen-home-"));
    resetModules();
  });

  afterEach(() => {
    vi.unstubAllEnvs();
    rmSync(projectDir, { recursive: true, force: true });
    rmSync(tempHome, { recursive: true, force: true });
  });

  it("registers only handlers available through the hook dispatcher", async () => {
    const { generateHooksJson } = await import("../cli/codex-config.js");
    const { listHooks } = await import("../cli/hook.js");
    const generated = Object.values(generateHooksJson("aide-plugin hook").hooks)
      .flatMap((groups) => groups.flatMap((group) => group.hooks))
      .map((hook) => hook.command.replace("aide-plugin hook ", ""));
    expect(generated).toEqual(
      expect.arrayContaining([
        "subagent-tracker",
        "pre-compact",
        "post-compact",
      ]),
    );
    expect(listHooks()).toEqual(expect.arrayContaining(generated));
  });

  it("installs MCP config and hooks for Codex", async () => {
    const { installCodex, isCodexConfigured, getCodexConfigTomlPath, getCodexHooksJsonPath } =
      await import("../cli/codex-config.js");

    const result = installCodex("user");

    expect(result.configWritten).toBe(true);
    expect(result.hooksWritten).toBe(true);

    const status = isCodexConfigured("user");
    expect(status.mcp).toBe(true);
    expect(status.hooks).toBe(true);

    // The launcher depends on how the installer was invoked.
    const toml = readFileSync(getCodexConfigTomlPath("user"), "utf-8");
    expect(toml).toContain("[mcp_servers.aide]");
    expect(toml).toMatch(/command = "(aide-plugin|bunx?)"/);

    // Verify hooks.json
    const hooks = readJson(getCodexHooksJsonPath("user"));
    expect(hooks.hooks.SessionStart).toBeDefined();
    expect(hooks.hooks.PreToolUse).toBeDefined();
    expect(hooks.hooks.PostToolUse).toBeDefined();
    expect(hooks.hooks.UserPromptSubmit).toBeDefined();
    expect(hooks.hooks.Stop).toBeDefined();
    for (const [event, handler] of [
      ["SubagentStart", "subagent-tracker"],
      ["PreCompact", "pre-compact"],
      ["PostCompact", "post-compact"],
    ]) {
      expect(hooks.hooks[event]).toEqual([
        expect.objectContaining({
          matcher: "*",
          hooks: [
            expect.objectContaining({
              command: expect.stringMatching(new RegExp(` hook ${handler}$`)),
            }),
          ],
        }),
      ]);
    }

    // Verify Stop includes session-end
    const stopHooks = hooks.hooks.Stop[0].hooks;
    const hasSessionEnd = stopHooks.some(
      (h: any) => h.command.includes("session-end"),
    );
    expect(hasSessionEnd).toBe(true);
  });

  it("keeps a package runner's temporary PATH out of new and upgraded configs", async () => {
    const { installCodex, getCodexConfigTomlPath, getCodexHooksJsonPath } =
      await import("../cli/codex-config.js");
    const bin = join(projectDir, "node_modules", ".bin");
    mkdirSync(bin, { recursive: true });
    const exe = process.platform === "win32" ? "aide-plugin.cmd" : "aide-plugin";
    writeFileSync(join(bin, exe), "", { mode: 0o755 });
    const path = process.env.PATH ?? "";
    process.env.PATH = bin + delimiter + path;
    try {
      installCodex("user");
      const hooksPath = getCodexHooksJsonPath("user");
      const configPath = getCodexConfigTomlPath("user");
      const hooks = readJson(hooksPath);
      const hook = hooks.hooks.PreCompact[0].hooks[0];
      const expected = "bunx -y @jmylchreest/aide-plugin hook pre-compact";
      expect(hook.command).toBe(expected);
      expect(readFileSync(configPath, "utf8")).toContain('command = "bunx"');

      hook.command = "aide-plugin hook pre-compact";
      hook.timeout = 77;
      delete hooks.hooks.PostCompact;
      writeFileSync(hooksPath, JSON.stringify(hooks));
      writeFileSync(configPath, '[mcp_servers.aide]\ncommand = "aide-plugin"\nargs = ["mcp"]\nstartup_timeout_sec = 45\n');
      expect(installCodex("user")).toMatchObject({ hooksRepaired: true, mcpRepaired: true });
      expect(readFileSync(configPath, "utf8")).toContain("startup_timeout_sec = 45");
      const repaired = readJson(hooksPath);
      expect(repaired.hooks.PreCompact[0].hooks[0]).toEqual({ ...hook, command: expected });
      expect(repaired.hooks.PostCompact[0].hooks[0].command).toBe(
        "bunx -y @jmylchreest/aide-plugin hook post-compact",
      );
      process.env.PATH = path;
      expect(installCodex("user")).toMatchObject({ hooksWritten: false, configWritten: false });
    } finally {
      process.env.PATH = path;
    }
  });

  it("does not overwrite existing config on reinstall", async () => {
    const { installCodex, isCodexConfigured } =
      await import("../cli/codex-config.js");

    const first = installCodex("user");
    expect(first.configWritten).toBe(true);
    expect(first.hooksWritten).toBe(true);

    const second = installCodex("user");
    expect(second.configWritten).toBe(false);
    expect(second.hooksWritten).toBe(false);

    const status = isCodexConfigured("user");
    expect(status.mcp).toBe(true);
    expect(status.hooks).toBe(true);
  });

  it("migrates the legacy tracker in place without duplicating observations", async () => {
    const { installCodex, getCodexHooksJsonPath } = await import("../cli/codex-config.js");
    installCodex("user");
    const path = getCodexHooksJsonPath("user");
    const before = readJson(path);
    const entries = before.hooks.PostToolUse[0].hooks;
    const tracker = entries.find((h: { command: string }) => h.command.endsWith(" post-tool-tracker"));
    tracker.timeout = 24;
    entries.push({ type: "command", command: "echo aide-plugin hook hud-updater" });
    const expected = JSON.stringify(before);
    tracker.command = tracker.command.replace("post-tool-tracker", "hud-updater");
    writeFileSync(path, JSON.stringify(before));
    expect(installCodex("user").hooksWritten).toBe(true);
    expect(readJson(path)).toEqual(JSON.parse(expected));
    expect(installCodex("user").hooksWritten).toBe(false);
  });

  it("upgrades existing observation hooks to async while preserving control hooks and user commands", async () => {
    const { installCodex, getCodexHooksJsonPath } = await import("../cli/codex-config.js");
    installCodex("user");
    const path = getCodexHooksJsonPath("user");
    const before = readJson(path);
    const tracker = before.hooks.PreToolUse[0].hooks[0];
    delete tracker.async;
    tracker.timeout = 2;
    const user = { type: "command", command: "my-tool-tracker", timeout: 1 };
    before.hooks.PreToolUse[0].hooks.push(user);
    const controls = before.hooks.PreToolUse[0].hooks.slice(1);
    writeFileSync(path, JSON.stringify(before));

    expect(installCodex("user").hooksWritten).toBe(true);
    const after = readJson(path);
    expect(after.hooks.PreToolUse[0].hooks[0]).toEqual({ ...tracker, async: true, timeout: 15 });
    expect(after.hooks.PreToolUse[0].hooks.slice(1)).toEqual(controls);
    expect(installCodex("user").hooksWritten).toBe(false);
  });

  it("upgrades missing lifecycle events without duplicating or replacing existing hooks", async () => {
    const { installCodex, getCodexHooksJsonPath } =
      await import("../cli/codex-config.js");
    installCodex("user");
    const path = getCodexHooksJsonPath("user");
    const before = readJson(path);
    before.description = "User-owned metadata";
    before.hooks.SessionStart[0].hooks[0].timeout = 90;
    const user = {
      matcher: "worker",
      hooks: [{ type: "command", command: "user-subagent-hook", timeout: 11 }],
    };
    before.hooks.SubagentStart = [user];
    delete before.hooks.PreCompact;
    delete before.hooks.PostCompact;
    writeFileSync(path, JSON.stringify(before));

    expect(installCodex("user").hooksWritten).toBe(true);
    const after = readJson(path);
    expect(after.description).toBe(before.description);
    expect(after.hooks.SessionStart).toEqual(before.hooks.SessionStart);
    expect(after.hooks.Stop).toEqual(before.hooks.Stop);
    expect(after.hooks.SubagentStart[0]).toEqual(user);
    expect(after.hooks.SubagentStart).toHaveLength(2);
    expect(after.hooks.SubagentStart[1].hooks[0].command).toMatch(
      / hook subagent-tracker$/,
    );
    expect(after.hooks.PreCompact).toHaveLength(1);
    expect(after.hooks.PostCompact).toHaveLength(1);
    expect(installCodex("user").hooksWritten).toBe(false);
    expect(readJson(path)).toEqual(after);
  });

  it("preserves user commands sharing a matcher when repairing obsolete aide hooks", async () => {
    const { installCodex, getCodexHooksJsonPath } =
      await import("../cli/codex-config.js");
    installCodex("user");
    const path = getCodexHooksJsonPath("user");
    const hooks = readJson(path);
    const user = { type: "command", command: "user-start-hook", timeout: 17 };
    hooks.hooks.SubagentStart = [
      {
        matcher: "worker",
        hooks: [
          {
            type: "command",
            command: `${join(tempHome, "missing", "aide-plugin")} hook subagent-tracker`,
          },
          user,
        ],
      },
    ];
    writeFileSync(path, JSON.stringify(hooks));
    const result = installCodex("user");
    expect(result.hooksRepaired).toBe(true);
    expect(readJson(path).hooks.SubagentStart).toContainEqual({
      matcher: "worker",
      hooks: [user],
    });
    expect(readJson(path).hooks.SubagentStart).toHaveLength(2);
  });

  it("uninstalls cleanly", async () => {
    const { installCodex, uninstallCodex, isCodexConfigured } =
      await import("../cli/codex-config.js");

    installCodex("user");
    const result = uninstallCodex("user");

    expect(result.configRemoved).toBe(true);
    expect(result.hooksRemoved).toBe(true);

    const status = isCodexConfigured("user");
    expect(status.mcp).toBe(false);
    expect(status.hooks).toBe(false);
  });

  it("merges hooks into existing hooks.json", async () => {
    const { installCodex, getCodexHooksJsonPath } =
      await import("../cli/codex-config.js");

    // Pre-existing hooks.json with custom hook
    const hooksDir = join(tempHome, ".codex");
    mkdirSync(hooksDir, { recursive: true });
    writeFileSync(
      join(hooksDir, "hooks.json"),
      JSON.stringify({
        hooks: {
          SessionStart: [
            {
              matcher: "*",
              hooks: [
                {
                  type: "command",
                  command: "python3 custom-hook.py",
                },
              ],
            },
          ],
        },
      }) + "\n",
    );

    installCodex("user");

    const hooks = readJson(getCodexHooksJsonPath("user"));
    // Should have both custom and aide SessionStart hooks
    expect(hooks.hooks.SessionStart.length).toBe(2);
    expect(hooks.hooks.SessionStart[0].hooks[0].command).toBe(
      "python3 custom-hook.py",
    );
    expect(hooks.hooks.SessionStart[1].hooks[0].command).toContain(
      "session-start",
    );
  });
});
