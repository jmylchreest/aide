/**
 * Tests for session initialization helpers
 *
 * Run with: npx vitest run src/test/session-init.test.ts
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
} from "fs";
import { join } from "path";
import { tmpdir } from "os";
import { execFileSync } from "child_process";

vi.mock("fs", () => isolatedTmpFs());
vi.mock("child_process", () => ({ execFileSync: vi.fn(() => "") }));

let tempHome = "";

vi.mock("os", () => ({
  ...actualOs(),
  homedir: () => tempHome,
}));

describe("ensureDirectories", () => {
  let projectDir: string;

  beforeEach(() => {
    projectDir = mkdtempSync(join(tmpdir(), "aide-session-"));
    tempHome = mkdtempSync(join(tmpdir(), "aide-home-"));
    resetModules();
  });

  afterEach(() => {
    rmSync(projectDir, { recursive: true, force: true });
    rmSync(tempHome, { recursive: true, force: true });
  });

  it("creates required directories and gitignore", async () => {
    const { ensureDirectories } = await import("../core/session-init.js");

    const result = ensureDirectories(projectDir);
    expect(result.created).toBeGreaterThan(0);

    const gitignorePath = join(projectDir, ".aide", ".gitignore");
    const gitignoreContent = readFileSync(gitignorePath, "utf-8");
    expect(gitignoreContent).toContain("!shared/");
    expect(gitignoreContent).toContain("config/mcp.json");
    expect(gitignoreContent).toContain("grammars/");
    expect(gitignoreContent).toContain("aide.sock");
  });

  it("migrates old gitignore to include grammars and aide.sock", async () => {
    const { ensureDirectories } = await import("../core/session-init.js");

    // Create an old-style gitignore without grammars/ or aide.sock
    const aideDir = join(projectDir, ".aide");
    mkdirSync(aideDir, { recursive: true });
    writeFileSync(
      join(aideDir, ".gitignore"),
      `# AIDE local runtime files
_logs/
state/
bin/
worktrees/
memory/
code/

config/mcp.json
config/mcp-sync.journal.json

aide-memory.db

!shared/
`,
    );

    ensureDirectories(projectDir);

    const gitignoreContent = readFileSync(join(aideDir, ".gitignore"), "utf-8");
    expect(gitignoreContent).toContain("grammars/");
    expect(gitignoreContent).toContain("aide.sock");
  });
});

describe("loadConfig", () => {
  let projectDir: string;

  beforeEach(() => {
    projectDir = mkdtempSync(join(tmpdir(), "aide-session-config-"));
    tempHome = mkdtempSync(join(tmpdir(), "aide-home-config-"));
    for (const key of [
      "AIDE_CONTEXT_INJECTION_ENABLED",
      "AIDE_MEMORY_INJECT",
      "AIDE_CONTEXT_INCLUDE_CODEBASE_MAP",
      "AIDE_SURVEY_INJECT",
      "AIDE_CONTEXT_DISCLOSURE_MODE",
      "AIDE_DISCLOSURE_MODE",
      "AIDE_CONTEXT_MODE",
      "AIDE_CONTEXT_INJECTION_TOKEN_BUDGET",
      "AIDE_MEMORY_INJECTION_TOKEN_BUDGET",
    ])
      vi.stubEnv(key, undefined);
    resetModules();
  });

  afterEach(() => {
    vi.mocked(execFileSync).mockReset();
    vi.unstubAllEnvs();
    rmSync(projectDir, { recursive: true, force: true });
    rmSync(tempHome, { recursive: true, force: true });
  });

  it("resolves the budget per layer without losing global context settings", async () => {
    const { loadConfig, progressiveConfigured } =
      await import("../core/session-init.js");
    const { configuredContextBudget } =
      await import("../core/context-budget.js");
    const save = (root: string, value: object) => {
      const dir = join(root, ".aide", "config");
      mkdirSync(dir, { recursive: true });
      writeFileSync(join(dir, "aide.json"), JSON.stringify(value));
    };
    save(tempHome, {
      context: { disclosure_mode: "progressive", injection_token_budget: 6000 },
    });
    save(projectDir, { memory: { injection_token_budget: 4100 } });
    expect(configuredContextBudget()).toBe(6000);
    expect(configuredContextBudget(projectDir)).toBe(4100);
    save(projectDir, {
      context: { injection_token_budget: 0 },
      memory: { injection_token_budget: 4100 },
    });
    expect(loadConfig(projectDir).context).toEqual({
      disclosure_mode: "progressive",
      injection_token_budget: 0,
    });
    expect(progressiveConfigured(projectDir)).toBe(true);
    expect(configuredContextBudget(projectDir)).toBe(0);
    vi.stubEnv("AIDE_MEMORY_INJECTION_TOKEN_BUDGET", "3300");
    vi.stubEnv("AIDE_CONTEXT_INJECTION_TOKEN_BUDGET", " ");
    expect(configuredContextBudget(projectDir)).toBe(3300);
    vi.stubEnv("AIDE_CONTEXT_INJECTION_TOKEN_BUDGET", "2500");
    expect(configuredContextBudget(projectDir)).toBe(2500);
    vi.stubEnv("AIDE_CONTEXT_INJECTION_TOKEN_BUDGET", "-1");
    expect(configuredContextBudget(projectDir)).toBe(8000);
  });

  it("distinguishes timeouts, broken responses and unchanged context without logging payloads", async () => {
    const { readSessionContext, runSessionInit } = await import("../core/session-init.js");
    vi.mocked(execFileSync).mockImplementationOnce(() => {
      throw Object.assign(new Error("private stderr"), { code: "ETIMEDOUT" });
    });
    const start = runSessionInit("aide", projectDir, "project", 2);
    expect(start.fetchFailure).toEqual({
      command: "init", reason: "timeout", timeoutMs: 15000, elapsedMs: expect.any(Number),
    });
    const onFailure = vi.fn();
    const refresh = () => readSessionContext("aide", projectDir, "project", 0, { timeoutMs: 800, onFailure });
    for (const [output, reason] of [["", "empty_output"], ["private data", "invalid_response"], ["{}", "invalid_response"]]) {
      vi.mocked(execFileSync).mockReturnValueOnce(output);
      expect(refresh()).toBeNull();
      expect(onFailure).toHaveBeenLastCalledWith({
        command: "context", reason, timeoutMs: 800, elapsedMs: expect.any(Number),
      });
    }
    vi.mocked(execFileSync).mockImplementationOnce(() => { throw new Error("private stderr"); });
    expect(refresh()).toBeNull();
    expect(onFailure).toHaveBeenLastCalledWith(expect.objectContaining({ reason: "command_failed" }));
    onFailure.mockClear();
    vi.mocked(execFileSync).mockReturnValueOnce('{"not_modified":true}');
    expect(refresh()).toBeNull();
    vi.mocked(execFileSync).mockReturnValueOnce('{"global_memories":[],"project_memories":[],"recent_sessions":[],"decisions":[]}');
    expect(refresh()?.static.decisions).toEqual([]);
    expect(onFailure).not.toHaveBeenCalled();
  });

  it("gates session and child lookups together and can omit only the map", async () => {
    const { progressiveConfigured, readSessionContext, runSessionInit } =
      await import("../core/session-init.js");
    const { fetchSubagentMemories } =
      await import("../core/subagent-context.js");
    const dir = join(projectDir, ".aide", "config");
    mkdirSync(dir, { recursive: true });
    writeFileSync(
      join(dir, "aide.json"),
      JSON.stringify({
        context: { injection_enabled: false, include_codebase_map: false },
      }),
    );
    vi.mocked(execFileSync).mockClear();
    const query = () => readSessionContext("aide", projectDir, "project", 0);
    expect(
      runSessionInit("aide", projectDir, "project", 2).static.decisions,
    ).toEqual([]);
    fetchSubagentMemories("aide", projectDir, "project");
    expect(query()?.static.decisions).toEqual([]);
    expect(execFileSync).not.toHaveBeenCalled();
    vi.stubEnv("AIDE_MEMORY_INJECT", "yes");
    vi.stubEnv("AIDE_DISCLOSURE_MODE", "complete");
    vi.stubEnv("AIDE_CONTEXT_DISCLOSURE_MODE", "progressive");
    expect(progressiveConfigured(projectDir)).toBe(true);
    vi.stubEnv("AIDE_CONTEXT_INJECTION_ENABLED", " off ");
    expect(progressiveConfigured(projectDir)).toBe(false);
    vi.stubEnv("AIDE_MEMORY_INJECT", "0");
    vi.stubEnv("AIDE_CONTEXT_INJECTION_ENABLED", "1");
    const map = [{ name: "runtime", hub: "src/runtime.ts", size: 9 }];
    vi.mocked(execFileSync).mockReturnValue(
      JSON.stringify({
        brief: true,
        global_memories: [],
        project_memories: [],
        recent_sessions: [],
        decisions: [{ topic: "paths", value: "Use portable paths." }],
        codebase_map: map,
        codebase_map_note: "snapshot",
      }),
    );
    const result = query();
    expect(result?.static.decisions[0]).toContain("Use portable paths.");
    expect(result?.codebaseMap).toBeUndefined();
    expect(result?.codebaseMapNote).toBeUndefined();
    vi.stubEnv("AIDE_SURVEY_INJECT", "yes");
    expect(query()?.codebaseMap).toEqual(map);
    vi.stubEnv("AIDE_CONTEXT_INCLUDE_CODEBASE_MAP", "false");
    expect(query()?.codebaseMap).toBeUndefined();
    vi.stubEnv("AIDE_SURVEY_INJECT", "0");
    vi.stubEnv("AIDE_CONTEXT_INCLUDE_CODEBASE_MAP", "true");
    expect(query()?.codebaseMapNote).toBe("snapshot");
  });

  it("returns default config when missing", async () => {
    const { loadConfig } = await import("../core/session-init.js");
    const { DEFAULT_CONFIG } = await import("../core/types.js");
    const config = loadConfig(projectDir);
    expect(config).toEqual(DEFAULT_CONFIG);
  });

  it("merges user config with defaults", async () => {
    const { loadConfig } = await import("../core/session-init.js");

    const configDir = join(projectDir, ".aide", "config");
    mkdirSync(configDir, { recursive: true });
    writeFileSync(
      join(configDir, "aide.json"),
      JSON.stringify({ share: { autoImport: true } }, null, 2),
    );

    const config = loadConfig(projectDir);
    expect(config.share?.autoImport).toBe(true);
  });

  it("schedules progressive refreshes using the project and launch overrides", async () => {
    const { progressiveConfigured } = await import("../core/session-init.js");
    const setMode = (root: string, mode: string) => {
      const dir = join(root, ".aide", "config");
      mkdirSync(dir, { recursive: true });
      writeFileSync(
        join(dir, "aide.json"),
        JSON.stringify({ context: { disclosure_mode: mode } }),
      );
    };
    try {
      vi.stubEnv("AIDE_MEMORY_INJECT", undefined);
      vi.stubEnv("AIDE_CONTEXT_MODE", undefined);
      vi.stubEnv("AIDE_DISCLOSURE_MODE", undefined);
      expect(progressiveConfigured(projectDir)).toBe(false);
      setMode(tempHome, "progressive");
      expect(progressiveConfigured(projectDir)).toBe(true);
      setMode(projectDir, "complete");
      expect(progressiveConfigured(projectDir)).toBe(false);
      vi.stubEnv("AIDE_CONTEXT_MODE", "full");
      vi.stubEnv("AIDE_DISCLOSURE_MODE", "progressive");
      expect(progressiveConfigured(projectDir)).toBe(true);
      vi.stubEnv("AIDE_MEMORY_INJECT", "0");
      expect(progressiveConfigured(projectDir)).toBe(false);
    } finally {
      vi.unstubAllEnvs();
    }
  });
});

it.each([undefined, 0, 3179])(
  "preserves the CLI injection budget (%s), including an explicit zero",
  async (budget) => {
    const { readSessionContext } = await import("../core/session-init.js");
    vi.mocked(execFileSync).mockReturnValueOnce(JSON.stringify({
      injection_token_budget: budget,
      global_memories: [],
      project_memories: [],
      decisions: [],
      recent_sessions: [],
    }));
    const snapshot = readSessionContext("aide", process.cwd(), "project", 0);
    expect(snapshot).not.toBeNull();
    expect(snapshot?.injectionTokenBudget).toBe(budget);
  },
);

describe("buildWelcomeContext codebase map", () => {
  const state = {
    sessionId: "abcd1234efgh",
    cwd: "/tmp/proj",
    activeMode: null,
    agentCount: 0,
  };
  const emptyInjection = () => ({
    static: { global: [], project: [], decisions: [] },
    dynamic: { sessions: [] },
  });

  it("keeps the fixed progressive instructions under 1 KiB with lookup routes intact", async () => {
    const { buildWelcomeContext } = await import("../core/session-init.js");
    const ctx = buildWelcomeContext(state as never, {
      ...emptyInjection(),
      brief: true,
    });
    expect(Buffer.byteLength(ctx)).toBeLessThan(1024);
    expect(ctx).toContain("decision_get(topic,effective=true)");
    expect(ctx).toContain("historical evidence");
    expect(ctx).toContain("memory_get(id)");
    for (const tool of ["code_search", "code_references", "code_symbols", "code_outline", "code_read_symbol"]) {
      expect(ctx.split(tool)).toHaveLength(2);
    }
    expect(ctx).toContain("current source");
  });

  it("offers code retrieval choices before exploration without requiring an index", async () => {
    const { buildWelcomeContext } = await import("../core/session-init.js");
    const ctx = buildWelcomeContext(state as never, emptyInjection() as never);
    const guide = ctx.split("## Code Retrieval")[1]?.split("## ")[0];
    expect(guide).toBeDefined();
    for (const tool of ["code_search", "code_references", "code_symbols", "code_outline", "code_read_symbol"]) {
      expect(guide).toContain(tool);
    }
    expect(guide).toContain("when available");
    expect(guide).toContain("small files");
    expect(guide).toContain("literals/imports");
    expect(guide).toContain("not proof of absence");
    expect(guide).toContain("when file structure is unknown");
    expect(guide).toContain("known files and symbols, go straight to bodies");
    expect(guide).toContain("or bounded reads");
    expect(guide).toContain("Reuse sufficient current source evidence");
    expect(guide).toContain("Follow returned read selectors");
    expect(guide).toContain("do not repeat discovery");
    expect(guide).toContain("a current symbol-body read can supply that evidence");
    expect(guide).toContain("missing context or post-edit verification");
    expect(guide).not.toMatch(/saved|savings|must use/i);
    expect(ctx.match(/## Code Retrieval/g)).toHaveLength(1);
  });

  it("renders the map section with freshness note after content sections", async () => {
    const { buildWelcomeContext } = await import("../core/session-init.js");
    const injection = {
      ...emptyInjection(),
      codebaseMap: [
        { name: "observe", size: 74, hub: "aide/pkg/observe/observe.go" },
        { name: "logger", size: 65, hub: "src/lib/logger.ts" },
      ],
      codebaseMapNote: "as of a1b2c3d4 — 3 commits behind; run survey_run to refresh",
    };
    const ctx = buildWelcomeContext(state as never, injection as never);

    expect(ctx).toContain(
      "## Codebase Map (as of a1b2c3d4 — 3 commits behind; run survey_run to refresh)",
    );
    expect(ctx).toContain(
      "- **observe** — 74 files, hub: aide/pkg/observe/observe.go",
    );
    expect(ctx).toContain("- **logger** — 65 files, hub: src/lib/logger.ts");
    // Appended after memories/decisions, before the modes footer.
    expect(ctx.indexOf("## Codebase Map")).toBeLessThan(
      ctx.indexOf("## Available Modes"),
    );
  });

  it("omits the section entirely when no modules exist", async () => {
    const { buildWelcomeContext } = await import("../core/session-init.js");
    const ctx = buildWelcomeContext(state as never, emptyInjection() as never);
    expect(ctx).not.toContain("Codebase Map");
  });
});

describe("buildWelcomeContext decision precedence", () => {
  const state = {
    sessionId: "abcd1234efgh",
    cwd: "/tmp/proj",
    activeMode: null,
    agentCount: 0,
  };

  it("renders overriding decisions ahead of ordinary ones, with the override claim stated", async () => {
    const { buildWelcomeContext } = await import("../core/session-init.js");
    const injection = {
      static: {
        global: [],
        project: [],
        decisions: ["**python-testing**: Test with pytest"],
        overridingDecisions: [
          "**existing-codebase-precedence**: The repository is the authority",
        ],
      },
      dynamic: { sessions: [] },
    };
    const ctx = buildWelcomeContext(state as never, injection as never);

    expect(ctx).toContain("## Overriding Decisions");
    expect(ctx).toContain("## Project Decisions");
    // Ordering is the mechanism: guardrails must be read before what they override.
    expect(ctx.indexOf("## Overriding Decisions")).toBeLessThan(
      ctx.indexOf("## Project Decisions"),
    );
    // Ordering alone does not create precedence — the header must say so.
    expect(ctx).toContain("Within their stated applicability, these decisions take precedence");
    expect(ctx).toContain("**existing-codebase-precedence**");
    expect(ctx).toContain("**python-testing**");
  });

  it("renders assessed decisions before memories and keeps diagnostics out of the prompt", async () => {
    const { buildWelcomeContext } = await import("../core/session-init.js");
    const assessment =
      "**change-notes** (local project rule) — [Changelogs] Use fragments.\n  - Personal default only elsewhere — Use sentences.";
    const context = buildWelcomeContext(state as never, {
      static: { global: ["A global memory."], project: ["A project memory."], decisions: [assessment] },
      dynamic: { sessions: [] },
      assessedDecisions: true,
      personalContext: [
        {
          kind: "guidance",
          source_id: "agents",
          content: "See the writing notes.",
        },
      ],
      personalContextDiagnostics: [
        'personal source "notes" reported failed results',
      ],
    });

    expect(context).toContain(`## Decisions\n`);
    expect(context).toContain(`- ${assessment}`);
    expect(context).toContain(
      "### guidance (agents)\n\nSee the writing notes.",
    );
    expect(context).not.toContain('personal source "notes" reported failed results');
    expect(context.indexOf(assessment)).toBeLessThan(context.indexOf("A global memory."));
  });

  it("omits the overriding block when nothing claims precedence", async () => {
    const { buildWelcomeContext } = await import("../core/session-init.js");
    const injection = {
      static: {
        global: [],
        project: [],
        decisions: ["**python-testing**: Test with pytest"],
        overridingDecisions: [],
      },
      dynamic: { sessions: [] },
    };
    const ctx = buildWelcomeContext(state as never, injection as never);
    expect(ctx).not.toContain("## Overriding Decisions");
    expect(ctx).toContain("## Project Decisions");
  });

  it("tolerates an injection built without the field", async () => {
    const { buildWelcomeContext } = await import("../core/session-init.js");
    const injection = {
      static: { global: [], project: [], decisions: ["**a**: b"] },
      dynamic: { sessions: [] },
    };
    const ctx = buildWelcomeContext(state as never, injection as never);
    expect(ctx).not.toContain("## Overriding Decisions");
  });
});
