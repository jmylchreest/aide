vi.mock("../core/dependency-advisory.js", () => ({ prepareDependencyAdvisory: vi.fn() }));
import { prepareDependencyAdvisory } from "../core/dependency-advisory.js";
vi.mock("../lib/background-observability.js", () => ({ enqueueObservation: vi.fn(() => true) }));
import { enqueueObservation } from "../lib/background-observability.js";
import { afterEach, describe, expect, it, vi } from "vitest";
vi.mock("child_process", () => ({ execFileSync: vi.fn(() => "") }));
vi.mock("../core/mcp-sync.js", () => ({ syncMcpServers: vi.fn() }));
import { syncMcpServers } from "../core/mcp-sync.js";
vi.mock("../core/session-init.js", async (original) => ({
  ...(await original<object>()),
  ensureDirectories: vi.fn(),
  loadConfig: () => ({}),
  cleanupStaleStateFiles: vi.fn(),
  runSessionInit: () => ({ static: { decisions: [], project: [], global: [] }, dynamic: { sessions: [] } }),
  initializeSession: () => ({ sessionId: "s", cwd: "/tmp" }),
  buildWelcomeContext: () => "<context>Résumé 🦊</context>",
  getProjectName: () => "test",
}));
vi.mock("../core/aide-client.js", async (original) => ({
  ...(await original<object>()),
  findAideBinary: () => "aide",
  getState: () => null,
  setState: vi.fn(),
}));
vi.mock("../core/skill-matcher.js", () => ({
  discoverSkills: () => [{ name: "test", content: "é🦊" }],
  matchSkills: () => [{ name: "test", content: "é🦊" }],
  formatSkillsContext: () => "<skills>é🦊</skills>",
}));
import { createHooks } from "../opencode/hooks.js";
import type { OpenCodeClient } from "../opencode/types.js";

function recorded() {
  return vi.mocked(enqueueObservation).mock.calls.flatMap((call) => {
    const task = call[0];
    if (task.kind !== "command") return [];
    const args = task.args;
    if (!args?.includes("--stdin")) return [];
    return String(task.input)
      .trim()
      .split("\n")
      .map((line) => JSON.parse(line));
  });
}

describe("OpenCode prepared context observations", () => {
  it("reports an empty compaction read separately from the cached context actually appended", async () => {
    const hooks = await createHooks("/tmp", "/tmp", {} as OpenCodeClient);
    await hooks.event!({
      event: { type: "session.created", properties: { info: { id: "s" } } },
    });
    vi.clearAllMocks();
    const output = { context: ["existing context"] };
    await hooks["experimental.session.compacting"]!({ sessionID: "s" }, output);
    const events = recorded();
    expect(events).toHaveLength(2);
    expect(events[0]).toMatchObject({
      name: "context-fetch",
      session: "s",
      tokens: 0,
      attrs: {
        delivery_outcome: "failed",
        injection_channel: "compaction",
        fetch_reason: "empty_output",
      },
    });
    expect(events[0].attrs).not.toHaveProperty("content_preview");
    expect(events[1]).toMatchObject({
      name: "opencode-compaction",
      session: "s",
      attrs: {
        payload_bytes: String(Buffer.byteLength(output.context[1], "utf8")),
        content_boundary: "appended_text",
      },
    });
  });
  it("records only aide-added strings at command and system boundaries, including repeat submissions", async () => {
    const hooks = await createHooks("/tmp", "/tmp", {} as OpenCodeClient);
    vi.clearAllMocks();
    const parts = { parts: [{ type: "text", text: "existing user text" }] };
    await hooks["command.execute.before"]!(
      { command: "aide:test", sessionID: "s", arguments: "please test" },
      parts,
    );
    const system = { system: ["existing system text"] };
    await hooks["experimental.chat.system.transform"]!(
      { sessionID: "s", model: { providerID: "p", modelID: "m" } },
      system,
    );
    const repeated = { system: [] as string[] };
    await hooks["experimental.chat.system.transform"]!(
      { sessionID: "s", model: { providerID: "p", modelID: "m" } },
      repeated,
    );
    const events = recorded();
    const texts = [parts.parts[1].text, ...system.system.slice(1), ...repeated.system];
    expect(events).toHaveLength(texts.length);
    expect(texts.filter(text => text.includes("é🦊"))).toHaveLength(1);
    expect(events[0].attrs.injection_channel).toBe("prompt");
    expect(events.at(-1).attrs.prefix_status).toBe("stable");
    for (let i = 0; i < events.length; i++) {
      expect(events[i]).toMatchObject({
        kind: "injection",
        session: "s",
        attrs: {
          host: "opencode",
          observation_stage: "aide_context",
          content_boundary: "appended_text",
          payload_bytes: String(Buffer.byteLength(texts[i], "utf8")),
        },
      });
      expect(events[i].tokens).toBeUndefined();
    }
  });
  it("does not invent a session or emit a zero measurement when no context was added", async () => {
    const hooks = await createHooks("/tmp", "/tmp", {} as OpenCodeClient);
    vi.clearAllMocks();
    await hooks["experimental.chat.system.transform"]!(
      { model: { providerID: "p", modelID: "m" } },
      { system: ["unrelated"] },
    );
    expect(recorded()).toEqual([]);
    await hooks["command.execute.before"]!(
      { command: "aide:test", sessionID: "s", arguments: "" },
      { parts: [] },
    );
    vi.clearAllMocks();
    await hooks["experimental.chat.system.transform"]!(
      { model: { providerID: "p", modelID: "m" } },
      { system: [] },
    );
    expect(recorded()).toEqual([]);
  });
});

it("delivers a pending dependency advisory once to the originating OpenCode session", async () => {
  const hooks=await createHooks("/tmp","/tmp",{} as OpenCodeClient);
  vi.mocked(prepareDependencyAdvisory).mockReturnValueOnce(() => "Recorded dependency alternative");
  await hooks["tool.execute.before"]!({tool:"apply_patch",sessionID:"first",callID:"call"},{args:{patchText:"fixture"}});
  for (const [sessionID, callID, expected] of [
    ["second", "call", false], ["first", "other", false], ["first", "call", true], ["first", "call", false],
  ] as const) {
    const output = { output: "ok" };
    await hooks["tool.execute.after"]!({ sessionID, tool: "apply_patch", callID }, output);
    expect(output.output.includes("Recorded dependency alternative")).toBe(expected);
  }
});

it("falls back to the next prompt when V1 omits the after hook", async () => {
  const hooks = await createHooks("/tmp", "/tmp", {} as OpenCodeClient);
  const claim = vi.fn(() => "Remember the alternative");
  vi.mocked(prepareDependencyAdvisory).mockReturnValueOnce(claim);
  await hooks["tool.execute.before"]!(
    { tool: "write", sessionID: "s", callID: "lost" }, { args: {} },
  );
  expect(claim).not.toHaveBeenCalled();
  for (const [sessionID, id, expected] of [["other", "1", false], ["s", "2", true], ["s", "3", false]] as const) {
    const parts = [{ type: "text", id, text: "continue" }];
    await hooks["chat.message"]!({ sessionID }, { message: { id }, parts });
    expect(parts.some(p => p.text.includes("Remember the alternative"))).toBe(expected);
  }
  expect(claim).toHaveBeenCalledOnce();
});

describe("OpenCode MCP sync gating", () => {
  afterEach(() => {
    vi.unstubAllEnvs();
  });

  it("skips MCP sync by default and when explicitly disabled", async () => {
    vi.clearAllMocks();
    vi.stubEnv("AIDE_MCP_SYNC", "");
    await createHooks("/tmp", "/tmp", {} as OpenCodeClient);
    expect(syncMcpServers).not.toHaveBeenCalled();

    for (const value of ["0", "false", "off", "no"]) {
      vi.clearAllMocks();
      vi.stubEnv("AIDE_MCP_SYNC", value);
      await createHooks("/tmp", "/tmp", {} as OpenCodeClient);
      expect(syncMcpServers).not.toHaveBeenCalled();
    }
  });

  it.each(["1", "true", "on", "yes"])(
    "runs MCP sync when AIDE_MCP_SYNC=%s",
    async (value) => {
      vi.clearAllMocks();
      vi.stubEnv("AIDE_MCP_SYNC", value);
      await createHooks("/tmp", "/tmp", {} as OpenCodeClient);
      expect(syncMcpServers).toHaveBeenCalledWith("opencode", "/tmp");
    },
  );
});
