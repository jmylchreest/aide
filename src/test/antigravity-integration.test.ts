import { afterEach, beforeEach, describe, expect, it } from "vitest";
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

import {
  buildInjectStepsOutput,
  executeAntigravityHook,
  normalizeAntigravityHookInput,
  normalizeAntigravityToolCall,
  readAntigravityState,
  translateToAntigravityOutput,
  writeAntigravityState,
} from "../cli/antigravity-hook.js";
import {
  generateAntigravityHookBundle,
  commitAntigravitySettings,
  getAntigravityHooksJsonPath,
  getAntigravityMcpConfigPath,
  getAntigravitySkillsDir,
  installAntigravity,
  isAntigravityConfigured,
  readAntigravityHooksJson,
  readAntigravityMcpConfig,
  uninstallAntigravity,
} from "../cli/antigravity-config.js";
import {
  antigravityDevMode,
  switchAntigravityDev,
} from "../cli/antigravity-dev.js";
import {
  antigravityUsageEvent,
  collectTranscriptUsage,
} from "../core/model-usage.js";
import { buildSessionSummary } from "../core/session-summary-logic.js";
import { canonicalToolName } from "../core/tool-observe.js";

describe("Antigravity native tool normalization", () => {
  it("normalizes read_file PascalCase args to Read with file_path/offset/limit", () => {
    const res = normalizeAntigravityToolCall({
      id: "toolu_1",
      name: "read_file",
      args: { Path: "/repo/src/main.go", StartLine: 10, EndLine: 29 },
    });
    expect(res.toolName).toBe("Read");
    expect(res.rawToolName).toBe("read_file");
    expect(res.toolUseId).toBe("toolu_1");
    expect(res.toolInput?.file_path).toBe("/repo/src/main.go");
    expect(res.toolInput?.offset).toBe(10);
    expect(res.toolInput?.limit).toBe(20);
  });

  it("normalizes edit_file Edits array and single Replacement to Edit new_string", () => {
    const multi = normalizeAntigravityToolCall({
      name: "edit_file",
      args: {
        Path: "/repo/a.ts",
        Edits: [
          {
            Target: "a",
            Replacement: "// Initialize the variable\nlet a = 1;",
          },
          { Target: "b", Replacement: "let b = 2;" },
        ],
      },
    });
    expect(multi.toolName).toBe("Edit");
    expect(multi.toolInput?.file_path).toBe("/repo/a.ts");
    expect(multi.toolInput?.new_string).toContain("let a = 1;");
    expect(multi.toolInput?.new_string).toContain("let b = 2;");
  });

  it("normalizes run_command, grep_search, find_by_name, and invoke_subagent", () => {
    expect(
      normalizeAntigravityToolCall({
        name: "run_command",
        args: { CommandLine: "go test ./...", toolSummary: "Run Go tests" },
      }),
    ).toMatchObject({
      toolName: "Bash",
      toolInput: { command: "go test ./...", description: "Run Go tests" },
    });

    expect(
      normalizeAntigravityToolCall({
        name: "grep_search",
        args: { Query: "checkWriteGuard", SearchPath: "/repo/src" },
      }),
    ).toMatchObject({
      toolName: "Grep",
      toolInput: { pattern: "checkWriteGuard", path: "/repo/src" },
    });

    expect(
      normalizeAntigravityToolCall({
        name: "invoke_subagent",
        args: {
          TypeName: "research",
          Role: "Code Researcher",
          Prompt: "Find auth",
        },
      }),
    ).toMatchObject({
      toolName: "Task",
      toolInput: {
        prompt: "Find auth",
        subagent_type: "research",
        description: "Code Researcher",
      },
    });
  });

  it("maps Antigravity tool names in tool-observe canonicalToolName", () => {
    expect(canonicalToolName("read_file")).toBe("Read");
    expect(canonicalToolName("view_file")).toBe("Read");
    expect(canonicalToolName("write_file")).toBe("Write");
    expect(canonicalToolName("edit_file")).toBe("Edit");
    expect(canonicalToolName("run_command")).toBe("Bash");
    expect(canonicalToolName("grep_search")).toBe("Grep");
    expect(canonicalToolName("find_by_name")).toBe("Glob");
    expect(canonicalToolName("invoke_subagent")).toBe("Task");
    expect(canonicalToolName("update_steps")).toBe("TodoWrite");
  });
});

describe("Antigravity protojson stdin/stdout translation", () => {
  it("normalizes common camelCase fields and error flags", () => {
    const norm = normalizeAntigravityHookInput({
      conversationId: "conv-123",
      workspacePaths: ["/workspace/proj"],
      transcriptPath: "/brain/conv-123/transcript.jsonl",
      artifactDirectoryPath: "/brain/conv-123",
      lastUserInput: "design the API",
      hookEventName: "PostToolUse",
      toolCall: {
        id: "tc1",
        name: "run_command",
        args: { CommandLine: "false" },
      },
      error: "exit status 1",
    });
    expect(norm.session_id).toBe("conv-123");
    expect(norm.cwd).toBe("/workspace/proj");
    expect(norm.hook_event_name).toBe("PostToolUseFailure");
    expect(norm.raw_event_name).toBe("PostToolUse");
    expect(norm.is_error).toBe(true);
    expect(norm.tool_result?.success).toBe(false);
    expect(norm.prompt).toBe("design the API");
  });

  it("emits strict protojson shapes without unknown continue/hookSpecificOutput keys", () => {
    expect(
      translateToAntigravityOutput("SessionStart", { continue: true }),
    ).toEqual({});

    expect(
      translateToAntigravityOutput("SessionStart", {
        continue: true,
        hookSpecificOutput: {
          hookEventName: "SessionStart",
          additionalContext: "Welcome from AIDE",
        },
      }),
    ).toEqual({
      injectSteps: [{ systemMessage: { systemMessage: "Welcome from AIDE" } }],
    });

    // PreToolUse hard deny
    expect(
      translateToAntigravityOutput("PreToolUse", {
        continue: false,
        message: "Read-only role",
      }),
    ).toEqual({
      decision: "deny",
      reason: "Read-only role",
    });

    // PreToolUse soft advisory queues instead of emitting invalid fields
    const queued: string[] = [];
    expect(
      translateToAntigravityOutput(
        "PreToolUse",
        {
          continue: true,
          hookSpecificOutput: {
            hookEventName: "PreToolUse",
            additionalContext: "Use Edit instead of Write",
          },
        },
        (msg) => queued.push(msg),
      ),
    ).toEqual({});
    expect(queued).toEqual(["Use Edit instead of Write"]);

    // Stop polarity flip: Claude/Codex "block" -> Antigravity "continue"
    expect(
      translateToAntigravityOutput("Stop", {
        decision: "block",
        reason: "Autopilot tasks remain",
      }),
    ).toEqual({
      decision: "continue",
      reason: "Autopilot tasks remain",
    });
    expect(translateToAntigravityOutput("Stop", {})).toEqual({});
  });

  it("queues advisories on PreToolUse/PostToolUse and drains them on PostInvocation", () => {
    const tempDir = mkdtempSync(join(tmpdir(), "agy-hook-test-"));
    try {
      const existingFile = join(tempDir, "existing.ts");
      writeFileSync(existingFile, "export const x = 1;\n");

      // PreToolUse write_file on an existing file should queue write-guard advisory
      const preOut = executeAntigravityHook(
        "pre-tool",
        JSON.stringify({
          conversationId: "conv-queue-1",
          artifactDirectoryPath: tempDir,
          cwd: tempDir,
          hookEventName: "PreToolUse",
          toolCall: {
            id: "t1",
            name: "write_file",
            args: {
              Path: existingFile,
              Content: "export const x = 2;\n",
              Overwrite: true,
            },
          },
        }),
        {},
      );
      expect(preOut).toEqual({});

      // PostToolUse edit_file with obvious AI slop comments queues comment-checker warning
      const postOut = executeAntigravityHook(
        "post-tool",
        JSON.stringify({
          conversationId: "conv-queue-1",
          artifactDirectoryPath: tempDir,
          cwd: tempDir,
          hookEventName: "PostToolUse",
          toolCall: {
            id: "t2",
            name: "edit_file",
            args: {
              Path: existingFile,
              Replacement:
                "// Initialize the variable\nconst a = 1;\n// Set the value\nconst b = 2;\n// Return the result\nreturn a + b;\n",
            },
          },
        }),
        {},
      );
      expect(postOut).toEqual({});

      // PostInvocation drains both queued advisories in one injectSteps systemMessage
      const postInv = executeAntigravityHook(
        "post-invocation",
        JSON.stringify({
          conversationId: "conv-queue-1",
          artifactDirectoryPath: tempDir,
          cwd: tempDir,
          hookEventName: "PostInvocation",
          invocationNum: 0,
        }),
        {},
      ) as {
        injectSteps?: Array<{ systemMessage: { systemMessage: string } }>;
      };

      const text = postInv.injectSteps?.[0]?.systemMessage?.systemMessage ?? "";
      expect(text).toContain("already exists");
      expect(text).toContain("comment");

      // Subsequent PostInvocation is empty (idempotent drain)
      expect(
        executeAntigravityHook(
          "post-invocation",
          JSON.stringify({
            conversationId: "conv-queue-1",
            artifactDirectoryPath: tempDir,
            cwd: tempDir,
            hookEventName: "PostInvocation",
            invocationNum: 1,
          }),
          {},
        ),
      ).toEqual({});
    } finally {
      rmSync(tempDir, { recursive: true, force: true });
    }
  });

  it("tracks initialNumSteps across PreInvocation calls", () => {
    const tempDir = mkdtempSync(join(tmpdir(), "agy-steps-"));
    try {
      writeAntigravityState(
        "conv-steps",
        { version: 1, advisories: ["pending note"], lastInitialNumSteps: 42 },
        tempDir,
      );
      const out = executeAntigravityHook(
        "pre-invocation",
        JSON.stringify({
          conversationId: "conv-steps",
          artifactDirectoryPath: tempDir,
          cwd: tempDir,
          hookEventName: "PreInvocation",
          invocationNum: 1,
          initialNumSteps: 12,
        }),
        {},
      );
      expect(out).toEqual(buildInjectStepsOutput("pending note"));
      const after = readAntigravityState("conv-steps", tempDir);
      expect(after.lastInitialNumSteps).toBe(12);
      expect(after.advisories).toEqual([]);
    } finally {
      rmSync(tempDir, { recursive: true, force: true });
    }
  });
});

describe("Antigravity transcript usage and summary", () => {
  it("parses PLANNER_RESPONSE token usage conservatively without fabricating cache_write", () => {
    const ev = antigravityUsageEvent(
      {
        step_index: 5,
        source: "MODEL",
        type: "PLANNER_RESPONSE",
        status: "DONE",
        created_at: "2026-12-22T16:01:37Z",
        model: "gemini-4-carbon-medium",
        input_tokens: 8029,
        cache_read_tokens: 12618,
        output_tokens: 568,
      },
      "conv-abc",
    );
    expect(ev).not.toBeNull();
    expect(ev?.attrs?.host).toBe("antigravity");
    expect(ev?.attrs?.usage_id).toBe("step:5:2026-12-22T16:01:37Z");
    expect(ev?.attrs?.model).toBe("gemini-4-carbon-medium");
    expect(ev?.attrs?.uncached_input_tokens).toBe("8029");
    expect(ev?.attrs?.cache_read_input_tokens).toBe("12618");
    expect(ev?.attrs?.reported_output_tokens).toBe("568");
    // cache_write_tokens is absent, so total input_tokens is not fabricated
    expect(ev?.attrs?.input_tokens).toBeUndefined();
  });

  it("collects transcript usage and builds session summary from Antigravity transcript.jsonl", () => {
    const dir = mkdtempSync(join(tmpdir(), "agy-transcript-"));
    try {
      const file = join(dir, "transcript.jsonl");
      const rows = [
        {
          step_index: 0,
          source: "USER_EXPLICIT",
          type: "USER_INPUT",
          status: "DONE",
          content: "Update the config parser",
        },
        {
          step_index: 1,
          source: "MODEL",
          type: "PLANNER_RESPONSE",
          status: "DONE",
          created_at: "2026-12-22T16:10:00Z",
          model: "gemini-4-carbon-medium",
          input_tokens: 4000,
          cache_read_tokens: 1000,
          output_tokens: 250,
          tool_calls: [
            {
              name: "edit_file",
              args: { Path: '"/workspace/src/parser.ts"' },
            },
            {
              name: "run_command",
              args: { CommandLine: '"bun test"' },
            },
          ],
        },
      ];
      writeFileSync(file, rows.map((r) => JSON.stringify(r)).join("\n") + "\n");

      const usage = collectTranscriptUsage(file, "antigravity", "conv-sum");
      expect(usage.status).toBe("partial");
      expect(usage.events).toHaveLength(1);
      expect(usage.events[0].attrs?.uncached_input_tokens).toBe("4000");

      const summary = buildSessionSummary(file);
      expect(summary).toContain("/workspace/src/parser.ts");
      expect(summary).toContain("edit_file");
      expect(summary).toContain("run_command");
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  });
});

describe("Antigravity CLI installer and dev toggle", () => {
  let tempDir: string;
  let configDir: string;
  let projectDir: string;
  let prevEnv: string | undefined;

  beforeEach(() => {
    tempDir = mkdtempSync(join(tmpdir(), "agy-install-"));
    configDir = join(tempDir, "gemini-config");
    projectDir = join(tempDir, "project");
    mkdirSync(projectDir, { recursive: true });
    prevEnv = process.env.ANTIGRAVITY_CONFIG_DIR;
    process.env.ANTIGRAVITY_CONFIG_DIR = configDir;
  });

  afterEach(() => {
    if (prevEnv === undefined) delete process.env.ANTIGRAVITY_CONFIG_DIR;
    else process.env.ANTIGRAVITY_CONFIG_DIR = prevEnv;
    rmSync(tempDir, { recursive: true, force: true });
  });

  it("installs and uninstalls standalone user MCP, hooks, and skills cleanly", () => {
    // Pre-seed an unrelated user hook bundle and MCP server to ensure preservation
    mkdirSync(configDir, { recursive: true });
    writeFileSync(
      getAntigravityMcpConfigPath(),
      JSON.stringify({ mcpServers: { other: { command: "echo" } } }),
    );
    writeFileSync(
      getAntigravityHooksJsonPath("user"),
      JSON.stringify({
        "custom-lint": {
          Stop: [{ type: "command", command: "echo custom" }],
        },
      }),
    );
    mkdirSync(join(getAntigravitySkillsDir("user"), "my-own-skill"), {
      recursive: true,
    });
    writeFileSync(
      join(getAntigravitySkillsDir("user"), "my-own-skill", "SKILL.md"),
      "---\nname: my-own-skill\ndescription: user skill\n---\n",
    );

    const res = installAntigravity("user", { cwd: projectDir });
    expect(res.pluginManaged).toBe(false);
    expect(res.mcpWritten).toBe(true);
    expect(res.hooksWritten).toBe(true);
    expect(res.skills.installed.length).toBeGreaterThan(25);
    expect(isAntigravityConfigured("user", projectDir)).toEqual({
      mcp: true,
      hooks: true,
      plugin: false,
    });

    const mcp = readAntigravityMcpConfig(getAntigravityMcpConfigPath());
    expect(mcp.mcpServers?.other).toEqual({ command: "echo" });
    expect(mcp.mcpServers?.aide).toBeDefined();

    const hooks = readAntigravityHooksJson(getAntigravityHooksJsonPath("user"));
    expect(hooks["custom-lint"]).toBeDefined();
    expect(hooks.aide?.SessionStart).toHaveLength(1);
    expect(hooks.aide?.PreInvocation).toHaveLength(1);
    expect(hooks.aide?.PostInvocation).toHaveLength(1);
    expect(hooks.aide?.PreToolUse?.[0]?.matcher).toBe("*");

    // Toggle dev -> prod
    const repoRoot = join(import.meta.dirname, "..", "..");
    const devPaths = { repo: repoRoot, configDir, isUserScope: true };
    expect(antigravityDevMode(devPaths)).toBeDefined();
    expect(switchAntigravityDev(devPaths, "dev")).toBe("dev");
    expect(antigravityDevMode(devPaths)).toBe("dev");
    expect(switchAntigravityDev(devPaths, "prod")).not.toBe("not-installed");

    // Uninstall preserves unrelated MCP servers, hooks, and user-created skills
    const un = uninstallAntigravity("user", projectDir);
    expect(un.mcpRemoved).toBe(true);
    expect(un.hooksRemoved).toBe(true);
    expect(un.skillsRemoved.length).toBe(res.skills.installed.length);
    expect(
      existsSync(
        join(getAntigravitySkillsDir("user"), "my-own-skill", "SKILL.md"),
      ),
    ).toBe(true);
    expect(
      readAntigravityMcpConfig(getAntigravityMcpConfigPath()).mcpServers?.other,
    ).toEqual({ command: "echo" });
    expect(
      readAntigravityHooksJson(getAntigravityHooksJsonPath("user"))[
        "custom-lint"
      ],
    ).toBeDefined();
  });

  it("cleans up duplicate standalone entries when native Antigravity plugin is installed", () => {
    installAntigravity("user", { cwd: projectDir });
    // Simulate `agy plugin install` creating ~/.gemini/config/plugins/aide/plugin.json
    const pluginDir = join(configDir, "plugins", "aide");
    mkdirSync(pluginDir, { recursive: true });
    writeFileSync(
      join(pluginDir, "plugin.json"),
      JSON.stringify({ name: "aide", version: "0.4.0" }),
    );
    writeFileSync(
      join(pluginDir, "hooks.json"),
      JSON.stringify({
        aide: generateAntigravityHookBundle(
          "bun ./src/cli/index.ts hook --platform antigravity",
        ),
      }),
    );

    const res = installAntigravity("user", { cwd: projectDir });
    expect(res.pluginManaged).toBe(true);
    expect(res.mcpWritten).toBe(true);
    expect(res.hooksWritten).toBe(true);
    expect(res.skills.removed.length).toBeGreaterThan(25);
    expect(
      readAntigravityMcpConfig(getAntigravityMcpConfigPath()).mcpServers?.aide,
    ).toBeUndefined();
  });

  const projectPlugin = (dir: string) => {
    const dest = join(dir, "plugins", "aide");
    mkdirSync(dest, { recursive: true });
    writeFileSync(
      join(dest, "plugin.json"),
      JSON.stringify({ name: "aide", version: "0.4.4" }),
    );
    return dest;
  };
  const globalPaths = () => ({
    configDir,
    repo: projectDir,
    isUserScope: true,
  });
  it.each(["", " \n\t"])("leaves blank Antigravity MCP settings %j untouched during dev detection", (text) => {
    mkdirSync(configDir);
    const file = getAntigravityMcpConfigPath();
    writeFileSync(file, text);
    expect(antigravityDevMode(globalPaths())).toBe("not-installed");
    expect(switchAntigravityDev(globalPaths(), "dev")).toBe("not-installed");
    expect(readFileSync(file, "utf8")).toBe(text);
    installAntigravity("user", { cwd: projectDir });
    expect(switchAntigravityDev(globalPaths(), "dev")).toBe("dev");
    expect(switchAntigravityDev(globalPaths(), "prod")).toBe("prod");
  });

  it("never cleans global settings because a project plugin exists or a global plugin is disabled", () => {
    installAntigravity("user", { cwd: projectDir });
    projectPlugin(join(projectDir, ".agents"));
    const check = () => {
      const result = installAntigravity("user", { cwd: projectDir });
      expect(result.pluginManaged).toBe(false);
      expect(result.skills.removed).toHaveLength(0);
      expect(isAntigravityConfigured("user", projectDir)).toEqual({
        mcp: true,
        hooks: true,
        plugin: false,
      });
    };
    check();
    projectPlugin(configDir);
    writeFileSync(
      join(configDir, "config.json"),
      JSON.stringify({ plugins: { aide: { enabled: false } } }),
    );
    check();
  });
  it("keeps a native upgrade intact even with a legacy snapshot", () => {
    const dir = projectPlugin(configDir);
    writeFileSync(join(dir, "mcp_config.json"), '{"new":true}');
    writeFileSync(join(dir, "hooks.json"), '{"new":true}');
    const snapDir = join(configDir, "aide-dev-toggle");
    mkdirSync(snapDir);
    writeFileSync(
      join(snapDir, "antigravity-prod.json"),
      JSON.stringify({
        version: 1,
        repo: projectDir,
        hadPluginDir: true,
        pluginMcpRaw: "old",
        pluginHooksRaw: "old",
      }),
    );
    for (const action of ["dev", "prod"] as const) {
      expect(switchAntigravityDev(globalPaths(), action)).toBe("native");
      for (const name of ["mcp_config.json", "hooks.json"])
        expect(readFileSync(join(dir, name), "utf8")).toBe('{"new":true}');
    }
  });
  it("migrates bare commands, preserves MCP options and switches exact releases together", () => {
    mkdirSync(configDir);
    const hookBundle = generateAntigravityHookBundle(
      "bunx -y @jmylchreest/aide-plugin hook --platform antigravity",
    );
    hookBundle.enabled = false;
    writeFileSync(
      getAntigravityMcpConfigPath(),
      JSON.stringify({
        mcpServers: {
          aide: {
            command: "bunx",
            args: ["-y", "@jmylchreest/aide-plugin", "mcp", "--flag"],
            env: { USER_KEY: "preserve" },
          },
        },
      }),
    );
    writeFileSync(
      getAntigravityHooksJsonPath("user"),
      JSON.stringify({ aide: hookBundle }),
    );
    const result = installAntigravity("user", { cwd: projectDir });
    expect(result).toMatchObject({ mcpRepaired: true, hooksRepaired: true });
    expect(installAntigravity("user", { cwd: projectDir })).toMatchObject({
      mcpWritten: false,
      hooksWritten: false,
    });
    const version = JSON.parse(
      readFileSync(join(import.meta.dirname, "../../package.json"), "utf8"),
    ).version;
    const verify = (v: string) => {
      const server = readAntigravityMcpConfig(getAntigravityMcpConfigPath())
        .mcpServers?.aide;
      expect(server).toEqual({
        command: "bunx",
        args: [
          "--bun",
          "--package",
          "@jmylchreest/aide-plugin@" + v,
          "aide-plugin",
          "mcp",
          "--flag",
        ],
        env: { USER_KEY: "preserve" },
      });
      const hooks = readAntigravityHooksJson(
        getAntigravityHooksJsonPath("user"),
      ).aide;
      expect(hooks.enabled).toBe(false);
      expect(
        JSON.stringify(hooks).split(
          "@jmylchreest/aide-plugin@" +
            v +
            " aide-plugin hook --platform antigravity ",
        ).length - 1,
      ).toBe(6);
    };
    verify(version);
    expect(switchAntigravityDev(globalPaths(), "dev")).toBe("dev");
    expect(switchAntigravityDev(globalPaths(), "prod")).toBe("prod");
    verify(version);
    switchAntigravityDev(globalPaths(), "dev");
    switchAntigravityDev(globalPaths(), "prod", "local", "1.2.3");
    verify("1.2.3");
  });
  it("preserves custom MCP and hook commands across install and uninstall", () => {
    mkdirSync(configDir);
    const server = {
      command: "bunx",
      args: ["@jmylchreest/aide-plugin@1.0.0", "mcp"],
    };
    const hooks = { SessionStart: [{ command: "custom-script" }] };
    writeFileSync(
      getAntigravityMcpConfigPath(),
      JSON.stringify({ mcpServers: { aide: server } }),
    );
    writeFileSync(
      getAntigravityHooksJsonPath("user"),
      JSON.stringify({ aide: hooks }),
    );
    installAntigravity("user", { cwd: projectDir });
    expect(() => switchAntigravityDev(globalPaths(), "dev")).toThrow(/custom/);
    uninstallAntigravity("user", projectDir);
    expect(
      readAntigravityHooksJson(getAntigravityHooksJsonPath("user")).aide,
    ).toEqual(hooks);
    expect(
      readAntigravityMcpConfig(getAntigravityMcpConfigPath()).mcpServers?.aide,
    ).toEqual(server);
  });
  it("uses only workspace MCP and hooks when installing with --project", () => {
    installAntigravity("project", { cwd: projectDir });
    const file = getAntigravityMcpConfigPath("project", projectDir);
    const paths = {
      configDir: join(projectDir, ".agents"),
      repo: projectDir,
      isUserScope: false,
    };
    const before = readFileSync(file, "utf8");
    expect(isAntigravityConfigured("project", projectDir)).toEqual({
      plugin: false,
      hooks: true,
      mcp: true,
    });
    expect(switchAntigravityDev(paths, "dev")).toBe("dev");
    expect(readFileSync(file, "utf8")).not.toEqual(before);
    expect(switchAntigravityDev(paths, "prod")).toBe("prod");
    expect(readFileSync(file, "utf8")).toBe(before);
    uninstallAntigravity("project", projectDir);
    expect(existsSync(getAntigravityMcpConfigPath())).toBe(false);
    expect(readAntigravityMcpConfig(file)).toEqual({});
  });
  it("restores settings on failure and reports drift during development", () => {
    const file = join(projectDir, "existing.json");
    const newFile = join(projectDir, "new.json");
    writeFileSync(file, "original bytes");
    expect(() =>
      commitAntigravitySettings(
        [
          [file, {}],
          [newFile, {}],
        ],
        () => {
          throw new Error("failed");
        },
      ),
    ).toThrow("failed");
    expect(readFileSync(file, "utf8")).toBe("original bytes");
    expect(existsSync(newFile)).toBe(false);
    installAntigravity("user", { cwd: projectDir });
    switchAntigravityDev(globalPaths(), "dev");
    const custom = '{"aide":{"SessionStart":[{"command":"custom-script"}]}}';
    writeFileSync(getAntigravityHooksJsonPath("user"), custom);
    expect(antigravityDevMode(globalPaths())).toBe("mixed");
    switchAntigravityDev(globalPaths(), "prod");
    expect(readFileSync(getAntigravityHooksJsonPath("user"), "utf8")).toBe(
      custom,
    );
  });

  it("retains the snapshot if prod cannot reconstruct a legacy unversioned launcher", () => {
    mkdirSync(configDir);
    writeFileSync(
      getAntigravityMcpConfigPath(),
      JSON.stringify({
        mcpServers: {
          aide: {
            command: "bunx",
            args: ["-y", "@jmylchreest/aide-plugin", "mcp"],
          },
        },
      }),
    );
    switchAntigravityDev(globalPaths(), "dev");
    expect(() => switchAntigravityDev(globalPaths(), "prod")).toThrow(
      /prod --version/,
    );
    expect(antigravityDevMode(globalPaths())).toBe("dev");
    expect(switchAntigravityDev(globalPaths(), "prod", "local", "0.4.4")).toBe(
      "prod",
    );
    expect(
      readAntigravityMcpConfig(getAntigravityMcpConfigPath()).mcpServers?.aide
        .args,
    ).toContain("@jmylchreest/aide-plugin@0.4.4");
  });
});
