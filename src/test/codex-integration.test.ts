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
import * as TOML from "smol-toml";

vi.mock("fs", () => isolatedTmpFs());

let tempHome = "";
let installerVersion = "0.4.4";

vi.mock("../lib/plugin-version.js", () => ({
  getRunningPluginVersion: () => installerVersion,
}));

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
    installerVersion = "0.4.4";
    projectDir = mkdtempSync(join(tmpdir(), "aide-codex-gen-"));
    tempHome = mkdtempSync(join(tmpdir(), "aide-codex-gen-home-"));
    resetModules();
  });

  afterEach(() => {
    vi.unstubAllEnvs();
    rmSync(projectDir, { recursive: true, force: true });
    rmSync(tempHome, { recursive: true, force: true });
  });

  it("does not install loose hooks or drop the only transport under a project overlay", async () => {
    const { installCodex, uninstallCodex, isCodexConfigured } = await import("../cli/codex-config.js");
    const cwd = vi.spyOn(process, "cwd").mockReturnValue(projectDir);
    try {
      const user = join(tempHome, ".codex/config.toml");
      const project = join(projectDir, ".codex/config.toml");
      for (const root of [tempHome, projectDir]) mkdirSync(join(root, ".codex"));
      const overlay = '[mcp_servers.aide.env]\nCUSTOM = "preserve"\n';
      const plugin = '[plugins."aide@aide"]\nenabled=true\n';
      writeFileSync(project, overlay);
      writeFileSync(user, plugin);
      expect(isCodexConfigured("project")).toMatchObject({ mcp: false, overlayProblem: expect.stringContaining("[mcp_servers.aide.env]") });
      for (const scope of ["user", "project"] as const)
        expect(() => installCodex(scope)).toThrow(/mcp_servers\.aide\.env/);
      const mixed = plugin + '[mcp_servers.aide]\ncommand="bunx"\nargs=["-y", "@jmylchreest/aide-plugin", "mcp"]\n';
      writeFileSync(user, mixed);
      expect(isCodexConfigured("project").overlayProblem).toBeUndefined();
      expect(() => installCodex("user")).toThrow(/mcp_servers\.aide\.env/);
      expect(() => uninstallCodex("user")).toThrow(/mcp_servers\.aide\.env/);
      expect(readFileSync(user, "utf8")).toBe(mixed);
      expect(readFileSync(project, "utf8")).toBe(overlay);
      for (const root of [tempHome, projectDir]) expect(existsSync(join(root, ".codex/hooks.json"))).toBe(false);
    } finally { cwd.mockRestore(); }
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

  it("sets the default limit only on handlers that emit additional context", async () => {
    vi.stubEnv("AIDE_CONTEXT_INJECTION_TOKEN_BUDGET", undefined);
    vi.stubEnv("AIDE_MEMORY_INJECTION_TOKEN_BUDGET", undefined);
    const { generateHooksJson } = await import("../cli/codex-config.js");
    const { hooks } = generateHooksJson("aide-plugin hook");
    const emitters = new Set([
      "session-start",
      "subagent-tracker",
      "skill-injector",
      "write-guard",
      "pre-tool-enforcer",
      "context-guard",
      "search-enrichment",
      "comment-checker",
    ]);
    for (const group of Object.values(hooks).flat()) {
      for (const hook of group.hooks) {
        const name = hook.command.split(" ").at(-1)!;
        if (emitters.delete(name)) {
          expect(hook.additionalContextLimit).toBe(8000);
        } else {
          expect(hook).not.toHaveProperty("additionalContextLimit");
        }
      }
    }
    expect(emitters.size).toBe(0);
    vi.stubEnv("AIDE_MEMORY_INJECTION_TOKEN_BUDGET", "0");
    const unbounded = generateHooksJson("aide-plugin hook");
    expect(unbounded.hooks.SessionStart[0].hooks[0].additionalContextLimit).toBe(8000);
    vi.stubEnv("AIDE_CONTEXT_INJECTION_TOKEN_BUDGET", "3600");
    const canonical = generateHooksJson("aide-plugin hook");
    expect(canonical.hooks.SessionStart[0].hooks[0].additionalContextLimit).toBe(3600);
  });

  it("updates installed context limits in place and preserves other handlers", async () => {
    vi.stubEnv("AIDE_CONTEXT_INJECTION_TOKEN_BUDGET", undefined);
    const { installCodex, getCodexHooksJsonPath } =
      await import("../cli/codex-config.js");
    installCodex("user");
    const path = getCodexHooksJsonPath("user");
    const initial = readJson(path);
    const handlers = initial.hooks.SessionStart[0].hooks;
    delete handlers[0].additionalContextLimit;
    handlers[0].command =
      "bunx -y @jmylchreest/aide-plugin@0.4.3 hook session-start";
    handlers[0].timeout = 75;
    const other = {
      type: "command",
      command: "echo aide-plugin hook session-start",
    };
    handlers.push(other);
    writeFileSync(path, JSON.stringify(initial));

    vi.stubEnv("AIDE_MEMORY_INJECTION_TOKEN_BUDGET", "4290");
    expect(installCodex("user").hooksWritten).toBe(true);
    const { hooks } = readJson(path);
    expect(hooks.SessionStart[0].hooks).toEqual([
      { ...handlers[0], additionalContextLimit: 4290 },
      handlers[1],
      other,
    ]);
    expect(hooks.UserPromptSubmit[0].hooks[0].additionalContextLimit).toBe(4290);
    expect(installCodex("user").hooksWritten).toBe(false);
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
      const prefix = "bunx --bun --package @jmylchreest/aide-plugin@0.4.4 aide-plugin hook ";
      const expected = prefix + "pre-compact";
      expect(hook.command).toBe(expected);
      expect(TOML.parse(readFileSync(configPath, "utf8"))).toMatchObject({
        mcp_servers: { aide: {
          command: "bunx",
          args: ["--bun", "--package", "@jmylchreest/aide-plugin@0.4.4", "aide-plugin", "mcp"],
        } },
      });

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
        prefix + "post-compact",
      );
      process.env.PATH = path;
      expect(installCodex("user")).toMatchObject({ hooksWritten: false, configWritten: false });
    } finally {
      process.env.PATH = path;
    }
  });

  it.each([{ flags: ["-y"] }, { flags: [] }])("updates bare MCP launcher flags $flags and later managed pins without losing server settings", async ({ flags }) => {
    const { installCodex, getCodexConfigTomlPath } = await import("../cli/codex-config.js");
    const path = getCodexConfigTomlPath("user");
    mkdirSync(join(tempHome, ".codex"));
    const extra = ["--project-root", "my project"];
    const server = {
      command: "bunx",
      args: [...flags, "@jmylchreest/aide-plugin", "mcp", ...extra],
      env: { AIDE_CODE_WATCH: "0" },
      startup_timeout_sec: 45,
      enabled: false,
    };
    writeFileSync(path, TOML.stringify({ mcp_servers: { aide: server } }));
    for (const version of ["0.4.4", "0.4.5"]) {
      installerVersion = version;
      expect(installCodex("user")).toMatchObject({ configWritten: true, mcpRepaired: true });
      expect(TOML.parse(readFileSync(path, "utf8"))).toMatchObject({
        mcp_servers: { aide: {
          ...server,
          args: ["--bun", "--package", `@jmylchreest/aide-plugin@${version}`, "aide-plugin", "mcp", ...extra],
        } },
      });
      expect(installCodex("user")).toMatchObject({ configWritten: false, mcpRepaired: false });
    }
  });

  it("leaves custom MCP launchers and direct package pins alone", async () => {
    const { installCodex, getCodexConfigTomlPath } = await import("../cli/codex-config.js");
    const path = getCodexConfigTomlPath("user");
    mkdirSync(join(tempHome, ".codex"));
    for (const args of [
      ["-y", "@jmylchreest/aide-plugin@0.4.3", "mcp"],
      ["-y", "@jmylchreest/aide-plugin@latest", "mcp"],
      ["--bun", "--package", "@jmylchreest/aide-plugin@0.4.3", "my-wrapper", "mcp"],
      ["--bun", "--package", "@other/aide-plugin@0.4.3", "aide-plugin", "mcp"],
      ["@jmylchreest/aide-plugin", "other", "mcp"],
    ]) {
      const config = TOML.stringify({
        features: { hooks: true },
        mcp_servers: { aide: { command: "bunx", args } },
      });
      writeFileSync(path, config);
      expect(installCodex("user")).toMatchObject({ configWritten: false, mcpRepaired: false });
      expect(readFileSync(path, "utf8")).toBe(config);
    }
  });

  it("refreshes managed hook versions across upgrades without moving an explicit pin", async () => {
    const { installCodex, getCodexHooksJsonPath } = await import("../cli/codex-config.js");
    const bin = join(projectDir, "node_modules", ".bin");
    mkdirSync(bin, { recursive: true });
    const exe = process.platform === "win32" ? "aide-plugin.cmd" : "aide-plugin";
    writeFileSync(join(bin, exe), "", { mode: 0o755 });
    vi.stubEnv("PATH", bin + delimiter + process.env.PATH);
    installCodex("user");
    const path = getCodexHooksJsonPath("user");
    const initial = readJson(path);
    const pinned = "bunx -y @jmylchreest/aide-plugin@0.4.3 hook session-start";
    initial.hooks.SessionStart[0].hooks[0].command = pinned;
    initial.hooks.UserPromptSubmit[0].hooks[0].command =
      "bunx @jmylchreest/aide-plugin hook skill-injector";
    writeFileSync(path, JSON.stringify(initial));

    installerVersion = "0.4.5";
    expect(installCodex("user").hooksWritten).toBe(true);
    const { hooks } = readJson(path);
    const prefix = "bunx --bun --package @jmylchreest/aide-plugin@0.4.5 aide-plugin hook ";
    expect(hooks.SessionStart[0].hooks[0].command).toBe(pinned);
    expect(hooks.UserPromptSubmit[0].hooks[0].command).toBe(prefix + "skill-injector");
    expect(hooks.PostToolUse[0].hooks[1].command).toBe(prefix + "post-tool-tracker");
    expect(installCodex("user").hooksWritten).toBe(false);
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

  it("drops the 0.4.3 wildcard pruning command without touching custom hooks", async () => {
    const { installCodex, getCodexHooksJsonPath } = await import("../cli/codex-config.js");
    installCodex("user");
    const path = getCodexHooksJsonPath("user");
    const config = readJson(path);
    const legacy = "bunx -y @jmylchreest/aide-plugin hook ";
    const obsolete = { type: "command", command: legacy + "context-pruning", timeout: 3 };
    const other = { ...obsolete, command: "echo aide-plugin hook context-pruning" };
    const custom = { matcher: "CustomTool", hooks: [obsolete] };
    config.hooks.PostToolUse = [{
      matcher: "*",
      hooks: [
        { type: "command", command: legacy + "tool-observe", timeout: 15, async: true },
        { type: "command", command: legacy + "hud-updater", timeout: 15, async: true },
        { type: "command", command: legacy + "comment-checker", timeout: 3 },
        obsolete,
        other,
      ],
    }, custom];
    writeFileSync(path, JSON.stringify(config));
    expect(installCodex("user").hooksWritten).toBe(true);
    const groups = readJson(path).hooks.PostToolUse;
    expect(groups.at(-1)).toEqual(custom);
    const wildcard = groups.filter((g: { matcher: string }) => g.matcher === "*")
      .flatMap((g: { hooks: { command: string }[] }) => g.hooks.map((h) => h.command));
    const prefix = "bunx --bun --package @jmylchreest/aide-plugin@0.4.4 aide-plugin hook ";
    expect(wildcard).toEqual([prefix + "tool-observe", prefix + "post-tool-tracker", other.command]);
    expect(installCodex("user").hooksWritten).toBe(false);
  });

  it("migrates 0.4.4 patch matchers once and leaves unrelated commands in their original scope", async () => {
    const { installCodex, getCodexHooksJsonPath } = await import("../cli/codex-config.js");
    installCodex("user");
    const path = getCodexHooksJsonPath("user");
    const config = readJson(path);
    const old = "^([wW][rR][iI][tT][eE])$";
    const other = { type: "command", command: "echo other-hook" };
    const group = config.hooks.PreToolUse.find((g: { matcher: string }) =>
      g.matcher !== "*" && new RegExp(g.matcher).test("Write"));
    group.matcher = old;
    group.hooks[0].timeout = 8;
    group.hooks.push(other);
    writeFileSync(path, JSON.stringify(config));
    installerVersion = "0.4.5";
    expect(installCodex("user").hooksWritten).toBe(true);
    const after = readJson(path).hooks.PreToolUse;
    expect(after).toContainEqual({ matcher: old, hooks: [other] });
    const patch = after.filter((g: { matcher: string }) =>
      g.matcher !== "*" && new RegExp(g.matcher).test("apply_patch"));
    expect(patch).toHaveLength(1);
    expect(patch[0].hooks).toMatchObject([{ command: expect.stringContaining("@0.4.5 aide-plugin hook write-guard"), timeout: 8 }]);
    expect(installCodex("user").hooksWritten).toBe(false);
  });

  it("narrows old wildcard handlers without changing custom matchers or unrelated commands", async () => {
    const { installCodex, getCodexHooksJsonPath } = await import("../cli/codex-config.js");
    installCodex("user");
    const path = getCodexHooksJsonPath("user");
    const before = readJson(path);
    const all = before.hooks.PreToolUse.flatMap((group: { hooks: {command: string}[] }) => group.hooks);
    const guard = all.find((hook: {command: string}) => hook.command.endsWith(" write-guard"));
    guard.timeout = 6;
    const user = { type: "command", command: "echo aide-plugin hook write-guard" };
    const custom = { matcher: "CustomTool", hooks: [guard] };
    before.hooks.PreToolUse = [{ matcher: "*", hooks: [...all, user] }, custom];
    writeFileSync(path, JSON.stringify(before));
    expect(installCodex("user").hooksWritten).toBe(true);
    const after = readJson(path).hooks.PreToolUse;
    expect(after.at(-1)).toEqual(custom);
    const wildcard = after.filter((group: {matcher: string}) => group.matcher === "*").flatMap((group: {hooks: object[]}) => group.hooks);
    expect(wildcard).toContainEqual(user);
    expect(wildcard).not.toContainEqual(guard);
    expect(after.filter((group: {matcher: string}) => group.matcher !== "*" && new RegExp(group.matcher).test("Write")))
      .toEqual([{ matcher: expect.any(String), hooks: [guard] }]);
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

  it("preserves disabled settings and rejects an inline conflict without writing loose hooks", async () => {
    const { installCodex, getCodexHooksJsonPath, getCodexConfigTomlPath } = await import("../cli/codex-config.js");
    mkdirSync(join(tempHome,".codex"), {recursive:true});
    const path=getCodexConfigTomlPath("user");
    const original='[features]\nhooks=false\n[plugins."aide@aide"]\nenabled=true\n[mcp_servers.aide]\ncommand="aide-plugin"\nargs=["mcp"]\nenabled=false\n';
    writeFileSync(path,original+'[[hooks.SessionStart]]\n[[hooks.SessionStart.hooks]]\ncommand="aide-plugin hook session-start"\n');
    expect(()=>installCodex("user")).toThrow(/Inline AIDE/);
    expect(existsSync(getCodexHooksJsonPath("user"))).toBe(false);
    writeFileSync(path,original);
    installCodex("user");
    expect(readFileSync(path,"utf8")).toBe(original);
  });

  it("repairs a partial legacy install without leaving a bare launcher or two MCP owners", async () => {
    const { installCodex, getCodexHooksJsonPath, getCodexConfigTomlPath, generateHooksJson } = await import("../cli/codex-config.js");
    mkdirSync(join(tempHome, ".codex"), {recursive:true});
    const path = getCodexHooksJsonPath("user");
    const config = getCodexConfigTomlPath("user");
    writeFileSync(config,'[plugins."aide@aide"]\nenabled=true\n[mcp_servers.aide]\ncommand="bunx"\nargs=["-y","@jmylchreest/aide-plugin","mcp"]\n');
    const prefix="bunx -y @jmylchreest/aide-plugin hook";
    const old=generateHooksJson(prefix);
    for(const groups of Object.values(old.hooks)) for(const g of groups){
      g.hooks=g.hooks.filter(h=>!/(?:usage-catchup|post-tool-tracker|search-enrichment|tool-observe)$/.test(h.command));
      for(const hook of g.hooks) delete hook.additionalContextLimit;
    }
    old.hooks.PostToolUseFailure=[{matcher:"*",hooks:[{type:"command",command:prefix+" tool-observe",timeout:3}]}];
    writeFileSync(path,JSON.stringify(old));
    const installed=installCodex("user");
    expect(installed.mcpManaged).toBe(true);
    expect(TOML.parse(readFileSync(config,"utf8")).mcp_servers).toBeUndefined();
    const upgraded = JSON.parse(readFileSync(path,"utf8")) as typeof old;
    const commands = (obj:typeof old) => Object.values(obj.hooks).flatMap(gs=>gs.flatMap(g=>g.hooks.map(h=>h.command))).sort();
    const reference=generateHooksJson("bunx --bun --package @jmylchreest/aide-plugin@0.4.4 aide-plugin hook");
    expect(commands(upgraded)).toEqual(commands(reference));
    expect(upgraded.hooks.SessionStart[0].hooks[0].additionalContextLimit).toBeGreaterThan(0);
    expect(installCodex("user").hooksWritten).toBe(false);
  });

  it("keeps unrelated launchers sharing a name or script basename", async () => {
    const { uninstallCodex, getCodexHooksJsonPath, getCodexConfigTomlPath } = await import("../cli/codex-config.js");
    const path = getCodexHooksJsonPath("user");
    const config = getCodexConfigTomlPath("user");
    mkdirSync(join(tempHome, ".codex"), {recursive:true});
    const hooks = {hooks:{Stop:[{hooks:["bun /elsewhere/index.ts hook custom","bun /elsewhere/src/cli/index.ts hook session-start","bunx -y @jmylchreest/aide-plugin@0.1.1 hook session-start","not-aide-plugin hook persistence","echo aide-plugin hook session-start"].map(command=>({command,type:"command"}))}]}};
    writeFileSync(path,JSON.stringify(hooks));
    const toml = '[mcp_servers.aide]\ncommand = "custom"\n';
    writeFileSync(config,toml);
    uninstallCodex("user");
    expect(readJson(path)).toEqual(hooks);
    expect(readFileSync(config,"utf8")).toBe(toml);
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
