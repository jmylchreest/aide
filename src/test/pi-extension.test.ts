import { beforeEach, describe, expect, it, vi } from "vitest";
import { resolve } from "node:path";
import { pathToFileURL } from "node:url";
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";
import { piAdapter } from "../pi/adapter.js";
import aide from "../pi/index.js";
import { piUsageEvent } from "../core/model-usage.js";

const engine = vi.hoisted(() => ({
  sessionStarted: vi.fn(), sessionEnded: vi.fn(), sessionStopped: vi.fn(), sessionAgent: vi.fn(),
  toolBefore: vi.fn(), toolAfter: vi.fn(), recordObserve: vi.fn(),
  systemTransform: vi.fn(), userPrompt: vi.fn(), persistenceReason: vi.fn(),
  compaction: vi.fn(), compacted: vi.fn(), compactionFailed: vi.fn(), restoreCheckpoint: vi.fn(),
}));
const drain = vi.hoisted(() => vi.fn());
vi.mock("../core/engine/index.js", () => ({ createEngine: vi.fn(async () => engine) }));
vi.mock("../lib/background-observability.js", () => ({ drainObservations: drain }));
vi.mock("../lib/logger.js", () => ({ debug: vi.fn(), setDebugCwd: vi.fn() }));
vi.mock("../core/aide-client.js", () => ({ ensureBinInPath: vi.fn() }));
vi.mock("../lib/project-root.js", () => ({ findProjectRoot: () => ({ root: "/project", hasMarker: true }) }));
vi.mock("../pi/adapter.js", async original => ({
  ...await original<object>(), piBinary: async () => "/package/bin/aide",
}));

async function start(trusted = true) {
  const handlers = new Map<string, (event: unknown, ctx: unknown) => unknown>();
  const registerMcpServer = vi.fn();
  aide({ on: (key: string, fn: (event: unknown, ctx: unknown) => unknown) => handlers.set(key, fn), registerMcpServer } as unknown as ExtensionAPI);
  const ctx = { cwd: "/project/src", isProjectTrusted: () => trusted, sessionManager: { getSessionId: () => "sid" } };
  const emit = async (key: string, props = {}) => handlers.get(key)!({ type: key, ...props }, ctx);
  await emit("session_start", { reason: "startup" });
  return { emit, registerMcpServer };
}

beforeEach(() => vi.resetAllMocks());

describe("Pi lifecycle", () => {
  it("respects project trust and keeps inactive handlers inert", async () => {
    const { emit, registerMcpServer } = await start(false);
    await emit("tool_call");
    expect(registerMcpServer).not.toHaveBeenCalled();
    expect(engine.sessionStarted).not.toHaveBeenCalled();
    expect(engine.toolBefore).not.toHaveBeenCalled();
  });

  it("registers the same binary and session for MCP and drains without ending on reload", async () => {
    const { emit, registerMcpServer } = await start();
    expect(registerMcpServer).toHaveBeenCalledWith("aide", expect.objectContaining({
      command: "/package/bin/aide", args: ["mcp"], cwd: "/project/src",
      env: { AIDE_PLATFORM: "pi", AIDE_SESSION_ID: "sid" }, exposure: "deferred",
    }));
    await emit("session_shutdown", { reason: "reload" });
    expect(drain).toHaveBeenCalledOnce();
    expect(engine.sessionEnded).not.toHaveBeenCalled();
    const next = await start();
    await next.emit("session_shutdown", { reason: "quit" });
    await next.emit("session_shutdown", { reason: "quit" });
    expect(engine.sessionEnded).toHaveBeenCalledExactlyOnceWith("sid");
  });

  it("chains prompt sections and avoids rematching expanded native skills", async () => {
    const { emit } = await start();
    engine.systemTransform.mockImplementation((_, out) => out.system.push("welcome"));
    engine.userPrompt.mockImplementation((_id, _p, _key, _explicit, append) => append("delta"));
    const sections = { previous: "preserved" };
    const prompt = '<skill name="debug" location="/debug/SKILL.md">\nbody\n</skill>';
    const skills = [{ filePath: "allowed" }, { filePath: "disabled", disableModelInvocation: true }];
    const result = await emit("before_agent_start", { messageType: "user", prompt, systemPromptOptions: { sections, skills } });
    expect(sections).toEqual({ previous: "preserved", aide: "welcome" });
    expect(engine.userPrompt).toHaveBeenCalledWith("sid", prompt, expect.any(String), true, expect.any(Function), new Set(["allowed"]));
    expect(result).toMatchObject({ message: { display: false, content: "delta" } });
  });

  it("only restores guidance after confirmed compaction and drops abandoned branch context", async () => {
    const { emit } = await start();
    engine.restoreCheckpoint.mockImplementation((_sid, _id, append) => append("current"));
    await emit("session_before_compact");
    await emit("session_compact_failed");
    expect(engine.compactionFailed).toHaveBeenCalledWith("sid");
    expect(engine.compacted).not.toHaveBeenCalled();
    await emit("session_before_compact");
    await emit("session_compact", { compactionEntry: { id: "entry" } });
    const messages = () => [{ role: "compactionSummary", summary: "summary" }, { role: "custom", customType: "aide-context" }];
    const original = messages();
    expect(await emit("context", { messages: original })).toEqual({ messages: [{ role: "compactionSummary", summary: "summary\n\ncurrent" }] });
    expect(original).toEqual(messages());
    await emit("session_tree");
    expect(await emit("context", { messages: messages() })).toEqual({ messages: [{ role: "compactionSummary", summary: "summary" }] });
  });

  it("requests a bounded continuation only at successful settlement", async () => {
    const { emit } = await start();
    engine.persistenceReason.mockReturnValue("more work");
    const entry = { type: "custom", customType: "another" };
    const event = { entries: [entry], outcome: "completed", context: { canContinue: false } };
    expect(await emit("agent_before_settle", { ...event, continue: true })).toBeUndefined();
    expect(await emit("agent_before_settle", { ...event, outcome: "error" })).toBeUndefined();
    expect(await emit("agent_before_settle", event)).toMatchObject({ continue: true, entries: [entry, { content: "more work", display: false }] });
    expect(engine.persistenceReason).toHaveBeenCalledOnce();
    await emit("agent_settled", { aborted: true });
    expect(engine.sessionStopped).not.toHaveBeenCalled();
  });
});

describe("Pi tools and usage", () => {
  it("checks the same write target as Pi for literal @ and file URLs", () => {
    const target = resolve("@some file.ts");
    for (const path of ["@some file.ts", pathToFileURL(target).href]) {
      expect(piAdapter.normaliseTool("write", { path }, process.cwd()).filePath).toBe(target);
    }
  });

  it("normalises multi-edit calls without mutating arguments or treating grep paths as files", () => {
    const input = { path: "a", edits: [{ oldText: "old", newText: "new" }] };
    expect(piAdapter.normaliseTool("edit", input, process.cwd())).toMatchObject({
      name: "Edit", args: { new_string: "new", edits: [{ old_string: "old", new_string: "new" }] },
    });
    expect(input.edits[0]).toEqual({ oldText: "old", newText: "new" });
    expect(piAdapter.normaliseTool("grep", input, process.cwd()).filePath).toBeUndefined();
    expect(piAdapter.canonicalToolName("find")).toBe("Glob");
  });

  it("records shell exit status without replacing structured results", async () => {
    const { emit } = await start();
    const result = await emit("tool_result", { toolName: "bash", toolCallId: "shell", input: { command: "false" },
      structuredContent: { exit_code: 1 }, content: [{ type: "text", text: "failed" }], isError: true });
    expect(result).toBeUndefined();
    expect(piAdapter.shellExitCode(engine.toolAfter.mock.calls[0][1])).toBe(1);
  });

  it("handles overlapping calls, later gate failures and mixed content exactly once", async () => {
    const { emit } = await start();
    const call = { toolCallId: "a", toolName: "read", input: { path: "file" } };
    engine.toolBefore.mockRejectedValueOnce(new Error("denied"));
    expect(await emit("tool_call", call)).toEqual({ block: true, reason: "denied" });
    await emit("tool_call", call);
    await emit("tool_call", { ...call, toolCallId: "b" });
    await emit("tool_execution_end", { toolCallId: "b", isError: true });
    const content = [{ type: "text", text: "text" }, { type: "image", data: "image" }];
    expect(await emit("tool_result", { ...call, content })).toBeUndefined();
    await emit("tool_execution_end", call);
    expect(engine.toolAfter).toHaveBeenCalledTimes(2);
    expect(engine.toolAfter).toHaveBeenNthCalledWith(1, expect.objectContaining({ callID: "b" }), { isError: true });
    expect(engine.toolAfter).toHaveBeenNthCalledWith(2, expect.objectContaining({ callID: "a" }), expect.objectContaining({ content, output: undefined }));
  });

  it("counts cached input and reasoning once using the persisted assistant entry ID", () => {
    const event = piUsageEvent({ role: "assistant", model: "probe", provider: "local", timestamp: 1000,
      usage: { input: 8, cacheRead: 4, cacheWrite: 1, output: 5, reasoning: 2, totalTokens: 18 } }, "sid", "entry");
    expect(event?.attrs).toMatchObject({ host: "pi", usage_source: "pi.assistant_usage.v1", usage_id: "entry",
      input_tokens: "13", output_tokens: "5", reasoning_output_tokens: "2", total_tokens: "18" });
    expect(piUsageEvent({ role: "user" }, "sid", "entry")).toBeNull();
  });
});
