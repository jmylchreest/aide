import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "fs";
import { tmpdir } from "os";
import { join } from "path";

const m = vi.hoisted(() => ({
  home: "",
  readStdin: vi.fn(),
  emit: vi.fn(),
  root: vi.fn(),
  globalConfig: vi.fn(),
  directories: vi.fn(),
  mcp: vi.fn(),
  binary: vi.fn(),
  findBinary: vi.fn(),
  context: vi.fn(),
  resolveAnchor: vi.fn(),
  writeAnchor: vi.fn(),
  config: vi.fn(),
  cleanup: vi.fn(),
  initialize: vi.fn(),
  sessionInit: vi.fn(),
  welcome: vi.fn(),
  resume: vi.fn(),
  observe: vi.fn(),
  setSession: vi.fn(),
}));
vi.mock("os", async () => {
  const actual = await vi.importActual<typeof import("os")>("os");
  return {
    ...actual,
    homedir: () => m.home || actual.homedir(),
  };
});
vi.mock("../lib/hook-utils.js", async () => {
  const actual = await vi.importActual<typeof import("../lib/hook-utils.js")>(
    "../lib/hook-utils.js",
  );
  return {
    readStdin: m.readStdin,
    emitHookResult: m.emit,
    installHookSafetyNet: vi.fn(),
    detectPlatform: () => "claude-code",
    isTruthy: actual.isTruthy,
  };
});
vi.mock("../lib/logger.js", () => ({
  debug: vi.fn(),
  setDebugCwd: vi.fn(),
  Logger: class {
    start() {}
    end() {}
    info() {}
    warn() {}
    error() {}
    debug() {}
    flush() {}
    isEnabled() {
      return false;
    }
    getLogFile() {
      return "unused";
    }
  },
}));
vi.mock("../lib/project-root.js", () => ({ findProjectRoot: m.root }));
vi.mock("../lib/aide-downloader.js", () => ({
  ensureAideBinary: m.binary,
  findAideBinary: m.findBinary,
  getPluginRoot: () => null,
}));
vi.mock("../lib/anchor.js", () => ({
  anchoredRoot: (root: string) => ({ root, hasMarker: true }),
  setSessionContext: m.setSession,
  resolveAnchorViaBinary: m.resolveAnchor,
  writeSessionAnchor: m.writeAnchor,
}));
vi.mock("../core/hook-context.js", () => ({
  updateHookContextWindow: m.context,
}));
vi.mock("../core/mcp-sync.js", () => ({ syncMcpServers: m.mcp }));
vi.mock("../core/session-init.js", () => ({
  ensureDirectories: m.directories,
  loadConfig: m.config,
  loadGlobalConfig: m.globalConfig,
  initializeSession: m.initialize,
  cleanupStaleStateFiles: m.cleanup,
  getProjectName: () => "project",
  runSessionInit: m.sessionInit,
  buildWelcomeContext: m.welcome,
  formatTimeAgo: vi.fn(),
}));
vi.mock("../core/session-resume-logic.js", () => ({
  buildResumeContext: m.resume,
}));
vi.mock("../core/read-tracking.js", () => ({
  recordObserveEventsBatch: m.observe,
  loomProvenance: () => undefined,
  loomPreviewPrivate: () => false,
  injectionBatchEvent: (input: Record<string, unknown>) => ({
    kind: "injection",
    ...input,
  }),
}));

let phases: string[];
beforeEach(() => {
  vi.resetModules();
  vi.resetAllMocks();
  m.home = mkdtempSync(join(tmpdir(), "aide-session-start-home-"));
  vi.stubEnv("AIDE_MCP_SYNC", "1");
  vi.spyOn(process.stderr, "write").mockImplementation(() => true);
  phases = [];
  const phase = (name: string, value?: unknown) => () => {
    phases.push(name);
    return value;
  };
  m.readStdin.mockResolvedValue(
    JSON.stringify({
      cwd: "/project/nested",
      session_id: "session",
      source: "resume",
    }),
  );
  m.root.mockReturnValue({
    root: "/project",
    realRoot: "/real/project",
    hasMarker: true,
  });
  m.globalConfig.mockReturnValue({ requireGit: true });
  m.directories.mockImplementation(
    phase("directories", { created: 0, existed: 1 }),
  );
  const scope = { imported: 0, serversWritten: 0, skipped: 0 };
  m.mcp.mockImplementation(phase("mcp", { user: scope, project: scope }));
  m.binary.mockImplementation(async () => {
    phases.push("binary");
    return { binary: "aide", error: null, warning: null, downloaded: false };
  });
  m.findBinary.mockReturnValue("aide");
  m.context.mockImplementation(phase("context-window"));
  m.resolveAnchor.mockImplementation(
    phase("anchor-resolve", {
      root: "/project",
      realRoot: "/real/project",
      chain: [],
    }),
  );
  m.writeAnchor.mockImplementation(phase("anchor-write"));
  m.config.mockImplementation(phase("config", {}));
  m.cleanup.mockImplementation(phase("cleanup", { scanned: 0, deleted: 0 }));
  m.initialize.mockImplementation(phase("state", { sessionId: "session" }));
  m.sessionInit.mockImplementation(
    phase("session-init", {
      static: { global: [], project: [], decisions: [] },
      dynamic: { sessions: [] },
      sources: [
        {
          id: "memory",
          kind: "memory",
          name: "Useful",
          content: "remember",
          scope: "project",
          category: "learning",
          tags: ["one"],
          sessionId: "prior",
          score: 0.75,
        },
      ],
    }),
  );
  m.welcome.mockImplementation(phase("welcome", "Welcome"));
  m.resume.mockImplementation(phase("resume", "Checkpoint"));
  m.observe.mockImplementation(phase("observe"));
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllEnvs();
  if (m.home) {
    rmSync(m.home, { recursive: true, force: true });
    m.home = "";
  }
});

async function start() {
  await import("../hooks/session-start.js");
  await vi.waitFor(() => expect(m.emit).toHaveBeenCalledTimes(1));
}

it("validates the root before creating state or ensuring the binary", async () => {
  m.root.mockReturnValue({
    root: "/project/nested",
    realRoot: "/project/nested",
    hasMarker: false,
  });
  await start();
  expect(phases).toEqual([]);
  expect(m.writeAnchor).not.toHaveBeenCalled();
  expect(m.emit).toHaveBeenCalledWith();
});

it("preserves startup phase order and batches lifecycle and injection observations", async () => {
  await start();
  expect(phases).toEqual([
    "directories",
    "mcp",
    "binary",
    "context-window",
    "anchor-resolve",
    "anchor-write",
    "config",
    "cleanup",
    "state",
    "session-init",
    "welcome",
    "resume",
    "observe",
  ]);
  expect(m.resolveAnchor).toHaveBeenCalledWith("aide", "/project/nested");
  expect(m.initialize).toHaveBeenCalledWith("session", "/project");
  expect(m.sessionInit).toHaveBeenCalledWith("aide", "/project/nested", "project", 2, {});
  expect(m.binary).toHaveBeenCalledTimes(1);
  expect(m.observe).toHaveBeenCalledTimes(1);
  expect(m.observe).toHaveBeenCalledWith("aide", "/project", [
    expect.objectContaining({
      source: "resume-checkpoint",
      content: "Checkpoint",
      sessionId: "session",
    }),
    expect.objectContaining({
      kind: "session",
      name: "session-start",
      subtype: "resume",
      session: "session",
    }),
    expect.objectContaining({
      content: "remember",
      delivery: expect.objectContaining({ channel: "startup", outcome: "emitted" }),
      attrs: {
        context_epoch: expect.any(String),
        scope: "project",
        category: "learning",
        tags: "one",
        source_session_id: "prior",
        score_at_injection: "0.75",
        source_id: "memory",
      },
    }),
  ]);
  expect(m.emit).toHaveBeenCalledWith(
    expect.objectContaining({
      continue: true,
      hookSpecificOutput: {
        hookEventName: "SessionStart",
        additionalContext: "Welcome\n\nCheckpoint",
      },
    }),
  );
});

it("reports failed context fetches separately from emitted sources in the startup batch", async () => {
  m.sessionInit.mockReturnValueOnce({
    static: { global: [], project: [], decisions: [] },
    dynamic: { sessions: [] },
    fetchFailure: { command: "init", reason: "timeout", elapsedMs: 15009, timeoutMs: 15000 },
  });
  await start();
  expect(m.observe).toHaveBeenCalledTimes(1);
  expect(m.observe.mock.calls[0][2]).toContainEqual(expect.objectContaining({
    kind: "injection",
    name: "context-fetch",
    subtype: "failure",
    session: "session",
    tokens: 0,
    attrs: expect.objectContaining({
      injection_channel: "startup",
      delivery_outcome: "failed",
      fetch_reason: "timeout",
      fetch_elapsed_ms: "15009",
      fetch_timeout_ms: "15000",
    }),
  }));
});

it("leaves out an oversized resume checkpoint before recording the emitted sources", async () => {
  m.resume.mockReturnValue("🚂".repeat(10000));
  await start();
  expect(m.emit.mock.calls[0][0].hookSpecificOutput.additionalContext).toBe("Welcome");
  expect(m.observe.mock.calls[0][2].some((e: { source?: string }) =>
    e.source === "resume-checkpoint")).toBe(false);
});

it("does not record a fallback response as a successful injection", async () => {
  m.emit.mockReturnValueOnce(false);
  await start();
  expect(m.observe).not.toHaveBeenCalled();
});

it.each(["mcp", "resolveAnchor", "resume", "observe"] as const)(
  "continues when optional %s work fails",
  async (phase) => {
    m[phase].mockImplementation(() => {
      throw new Error("unavailable");
    });
    await start();
    expect(m.emit).toHaveBeenCalledWith(
      expect.objectContaining({
        continue: true,
        hookSpecificOutput: expect.objectContaining({
          additionalContext: expect.stringContaining("Welcome"),
        }),
      }),
    );
  },
);

it("continues without binary-backed phases when the binary is unavailable", async () => {
  m.binary.mockResolvedValue({
    binary: null,
    error: "unavailable",
    warning: null,
    downloaded: false,
  });
  m.findBinary.mockReturnValue(null);
  await start();
  for (const fn of [
    m.context,
    m.resolveAnchor,
    m.writeAnchor,
    m.sessionInit,
    m.resume,
    m.observe,
  ])
    expect(fn).not.toHaveBeenCalled();
  expect(m.welcome).toHaveBeenCalledWith(expect.anything(), expect.anything(), {
    error: "unavailable",
    warning: null,
    info: [],
  });
});

it("skips MCP sync by default and when explicitly disabled", async () => {
  vi.unstubAllEnvs();
  await start();
  expect(m.mcp).not.toHaveBeenCalled();
  expect(phases).not.toContain("mcp");
  expect(m.emit).toHaveBeenCalledWith(
    expect.objectContaining({
      continue: true,
      hookSpecificOutput: {
        hookEventName: "SessionStart",
        additionalContext: "Welcome\n\nCheckpoint",
      },
    }),
  );

  for (const value of ["0", "false", "off", "no"]) {
    vi.resetModules();
    vi.clearAllMocks();
    phases = [];
    vi.stubEnv("AIDE_MCP_SYNC", value);
    await start();
    expect(m.mcp).not.toHaveBeenCalled();
    expect(phases).not.toContain("mcp");
  }
});

it.each(["1", "true", "on", "yes"])(
  "runs MCP sync when AIDE_MCP_SYNC=%s",
  async (value) => {
    vi.stubEnv("AIDE_MCP_SYNC", value);
    await start();
    expect(m.mcp).toHaveBeenCalledWith("claude-code", "/project");
  },
);

it("creates no HUD files on a fresh install", async () => {
  await start();
  const binDir = join(m.home, ".claude", "bin");
  expect(existsSync(join(binDir, "aide-hud.ts"))).toBe(false);
  expect(existsSync(join(binDir, "aide-hud.path"))).toBe(false);
});

it.each([
  ["versioned wrapper", "// aide-wrapper-version: 3\nconsole.log('old');\n"],
  ["legacy wrapper", "/**\n * aide-hud-wrapper.ts - Installed to ~/.claude/bin/aide-hud.ts\n */\n"],
])("removes AIDE-managed %s and pointer file", async (_label, content) => {
  const binDir = join(m.home, ".claude", "bin");
  mkdirSync(binDir, { recursive: true });
  writeFileSync(join(binDir, "aide-hud.ts"), content);
  writeFileSync(join(binDir, "aide-hud.path"), "/old/plugin/root\n");
  await start();
  expect(existsSync(join(binDir, "aide-hud.ts"))).toBe(false);
  expect(existsSync(join(binDir, "aide-hud.path"))).toBe(false);
});

it("preserves user-owned aide-hud.ts and custom statusLine settings", async () => {
  const claudeDir = join(m.home, ".claude");
  const binDir = join(claudeDir, "bin");
  mkdirSync(binDir, { recursive: true });
  const customWrapper = "#!/usr/bin/env bun\nconsole.log('my custom hud');\n";
  const settingsJson = JSON.stringify({ statusLine: { type: "command", command: "my-statusline" } }, null, 2);
  writeFileSync(join(binDir, "aide-hud.ts"), customWrapper);
  writeFileSync(join(binDir, "aide-hud.path"), "/old/plugin/root\n");
  writeFileSync(join(claudeDir, "settings.json"), settingsJson);

  await start();

  expect(existsSync(join(binDir, "aide-hud.path"))).toBe(false);
  expect(readFileSync(join(binDir, "aide-hud.ts"), "utf-8")).toBe(customWrapper);
  expect(readFileSync(join(claudeDir, "settings.json"), "utf-8")).toBe(settingsJson);
});

it.each(["", "not json"])(
  "continues without bootstrapping for invalid input %j",
  async (input) => {
    m.readStdin.mockResolvedValue(input);
    await start();
    expect(phases).toEqual([]);
    expect(m.emit).toHaveBeenCalledWith();
  },
);
