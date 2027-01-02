/**
 * Host contract suite: the same aide behaviours, driven through the V1 and V2
 * adapters over one engine. Payload shapes come from captured fixtures
 * (src/test/fixtures/opencode/{v1,v2}). A behaviour added to the engine must
 * be wired on both hosts, or this suite says which one is missing.
 */
vi.mock("../lib/background-observability.js", () => ({ enqueueObservation: vi.fn(() => true), drainObservations: vi.fn(async () => true) }));
vi.mock("child_process", () => ({ execFileSync: vi.fn(() => "") }));
vi.mock("../core/mcp-sync.js", () => ({ syncMcpServers: vi.fn() }));
vi.mock("../core/session-init.js", async (original) => {
  const actual = await original<typeof import("../core/session-init.js")>();
  return {
    ...actual,
    ensureDirectories: vi.fn(),
    loadConfig: () => ({}),
    cleanupStaleStateFiles: vi.fn(),
    runSessionInit: vi.fn(() => ({ static: { decisions: [], project: [], global: [] }, dynamic: { sessions: [] } })),
    readSessionContext: vi.fn(actual.readSessionContext),
    initializeSession: (sessionId: string) => ({ sessionId, cwd: "/tmp", startedAt: "t" }),
    buildWelcomeContext: vi.fn(() => "<aide-welcome>WELCOME</aide-welcome>"),
    getProjectName: () => "test",
  };
});
vi.mock("../core/aide-client.js", async (original) => ({
  ...(await original<object>()),
  findAideBinary: () => "aide",
  getState: vi.fn(() => null),
  setState: vi.fn(),
  incrementState: vi.fn(),
}));
vi.mock("../core/skill-matcher.js", () => {
  const skill = { name: "magic", description: "magic skill", path: "/s/magic/SKILL.md", content: "SKILLBODY", triggers: ["magic"] };
  return {
    discoverSkills: () => [skill, { ...skill, name: "other", content: "OTHERBODY" }],
    matchSkills: (prompt: string) => (prompt.includes("magic") ? [skill] : []),
    formatSkillsContext: (items: typeof skill[]) => "<skills>" + items[0].content + "</skills>",
  };
});
vi.mock("../core/persistence-logic.js", () => ({
  checkPersistence: vi.fn(() => null),
  getActiveMode: vi.fn(() => "autopilot"),
}));
vi.mock("../core/tool-observe.js", async (original) => ({
  ...(await original<object>()),
  recordToolEvent: vi.fn(),
}));

import { beforeEach, describe, expect, it, vi } from "vitest";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "fs";
import { tmpdir } from "os";
import { join } from "path";
import { execFileSync } from "child_process";
import { enqueueObservation } from "../lib/background-observability.js";
import { checkPersistence } from "../core/persistence-logic.js";
import { listMemoriesJson } from "../core/memory-query.js";
vi.mock("../core/memory-query.js", async (original) => ({
  ...(await original<object>()),
  listMemoriesJson: vi.fn(() => []),
}));
import { getState, incrementState } from "../core/aide-client.js";
import { buildWelcomeContext, runSessionInit, readSessionContext } from "../core/session-init.js";
import { recordToolEvent } from "../core/tool-observe.js";
import { createEngine } from "../opencode/core/adapter.js";
import { createEngine as createSharedEngine } from "../core/engine/index.js";
import dualPlugin, { AidePlugin } from "../opencode/index.js";
import { v1Hooks } from "../opencode/v1.js";
import { createV1Host } from "../opencode/v1-host.js";
import { createV2Host, v2Setup, wireV2 } from "../opencode/v2.js";
import type { Hooks, OpenCodeClient, OpenCodeToolResult } from "../opencode/types.js";
import type { V2Context, V2Event } from "../opencode/v2-types.js";

it("exposes the V1 server through the named export used by existing development shims", () => {
  expect(typeof AidePlugin).toBe("function");
  expect(AidePlugin).toBe(dualPlugin.server);
});

const FIX = join(__dirname, "fixtures", "opencode");
const fx = <T = any>(host: string, name: string): T =>
  JSON.parse(readFileSync(join(FIX, host, name), "utf8"));

/** What every host adapter must let the suite do. */
interface Driver {
  /** Start a session the way the host first signals it, with a user prompt. */
  start(sessionId: string, prompt: string): Promise<string>;
  /** Run the per-request system hook; return text aide added. */
  system(sessionId: string): Promise<string[]>;
  compaction(sessionId: string, messages?: unknown[]): Promise<string[]>;
  /** Fixture-shaped read of a missing file: before + after (error on V2). */
  readCall(sessionId: string): Promise<void>;
  /** Host's "agent finished its turn" signal. */
  stop(sessionId: string): Promise<void>;
  /** Host's session teardown signal. */
  end(sessionId: string): Promise<void>;
  shellEnv(sessionId: string): Promise<Record<string, string>>;
  toolAllowed(sessionId: string, agent: string): Promise<boolean>;
  commands(): Promise<string[]>;
  /** Run a command; return the text the model receives for the submitted prompt. */
  runCommand(sessionId: string, name: string, args: string): Promise<string>;
  /** Texts the model receives for each continuation the host was asked to send. */
  continuations(): Promise<string[]>;
  /** Texts the host was asked to send as prompts (commands). */
  prompts(): string[];
}

interface V2Driver extends Driver {
  dispose(): Promise<void>;
  compacted(sessionId: string, data?: Record<string, unknown>): Promise<void>;
  compactionFailed(sessionId: string): Promise<void>;
  writeResult(sessionId: string, status?: "failed" | "empty"): Promise<string>;
  writeCall(sessionId: string, path: string, content?: string): Promise<void>;
  commandPrompt(): Parameters<V2Context["session"]["prompt"]>[0] | undefined;
  errorWrite(sessionId: string): Promise<void> | void;
  executeCommand(sessionId: string, prompt: { text: string; files: unknown[] }): Promise<void>;
  /** The prompt draft the host handed to the prompt hook for the latest admission. */
  submittedPrompt(): { text: string; files?: unknown[] } | undefined;
  /** ID of the message admitted by the latest prompt, command or continuation. */
  lastMessageId(): string | undefined;
  /** Text the model receives for one admitted user message. */
  modelText(sessionId: string, messageId?: string): Promise<string>;
  /** Run one model call over caller-supplied assembled messages. */
  contextCall(sessionId: string, messages: unknown[]): Promise<void>;
  /** One assembled tool-result message, as the host rebuilds it per model call. */
  toolMessage(callId: string): { role: string; content: { type: string; id: string; result: { type: string; value: string } }[] };
  /** Text the model receives for one completed tool result. */
  toolText(sessionId: string, callId: string): Promise<string>;
  /** Payloads the host persisted for synthetic continuations. */
  syntheticPayloads(): string[];
}

// ----------------------------------------------------------------- V1 driver
async function v1Driver(): Promise<Driver> {
  const prompted: string[] = [];
  const client = {
    app: { log: async () => {} },
    session: {
      create: async () => ({ id: "x" }),
      prompt: async (o: { body: { parts: { text: string }[] } }) => {
        prompted.push(o.body.parts[0].text);
      },
    },
    event: { subscribe: async () => ({ stream: [] as never }) },
  } as unknown as OpenCodeClient;
  const engine = await createEngine({ cwd: "/tmp", worktree: "/tmp", host: createV1Host(client) });
  const hooks: Hooks = v1Hooks(engine);
  const before = fx<any[]>("v1", "hook_tool.execute.before.json").find((c) => c.input.tool === "read");
  const commandParts: string[] = [];
  let promptNumber = 0;
  return {
    async start(sid, prompt) {
      await hooks.event!({ event: { type: "session.created", properties: { info: { id: sid } } } });
      const id = "p-" + ++promptNumber;
      const parts = [{ id, type: "text", text: prompt }];
      await hooks["chat.message"]!({ sessionID: sid }, { message: { id }, parts });
      return parts.map(p => p.text).join("\n");
    },
    async system(sid) {
      const out = { system: ["host system"] };
      await hooks["experimental.chat.system.transform"]!({ sessionID: sid, model: { providerID: "p", modelID: "m" } }, out);
      return out.system.slice(1);
    },
    async compaction(sid) {
      const out = { context: [] as string[] };
      await hooks["experimental.session.compacting"]!({ sessionID: sid }, out);
      return out.context;
    },
    async readCall(sid) {
      const input = { ...before.input, sessionID: sid };
      await hooks["tool.execute.before"]!(input, { args: { ...before.output.args } });
      await hooks["tool.execute.after"]!(
        { ...input, args: before.output.args },
        { title: "", output: "Error: file not found", metadata: {} } as OpenCodeToolResult,
      );
    },
    async stop(sid) {
      await hooks.event!({ event: { type: "session.idle", properties: { sessionID: sid } } });
    },
    async end(sid) {
      await hooks.event!({ event: { type: "session.deleted", properties: { info: { id: sid } } } });
    },
    async shellEnv(sid) {
      const out = { env: {} as Record<string, string> };
      await hooks["shell.env"]!({ cwd: "/tmp", sessionID: sid }, out);
      return out.env;
    },
    async toolAllowed(sid, agent) {
      await hooks["chat.params"]!({ sessionID: sid, agent });
      try {
        await hooks["tool.execute.before"]!({ tool: "bash", sessionID: sid, callID: "tool" }, { args: {} });
        return true;
      } catch (error) {
        expect(error).toBeInstanceOf(Error);
        expect((error as Error).message).toContain("not allowed");
        return false;
      }
    },
    async commands() {
      const cfg: Record<string, any> = {};
      await hooks.config!(cfg);
      expect(cfg.command["aide:magic"].template).toContain("$ARGUMENTS");
      return Object.keys(cfg.command ?? {});
    },
    async runCommand(sid, name, args) {
      const out = { parts: [] as { type: string; text: string }[] };
      await hooks["command.execute.before"]!({ command: name, sessionID: sid, arguments: args }, out);
      commandParts.push(...out.parts.map((p) => p.text));
      return out.parts.map((p) => p.text).join("\n");
    },
    continuations: async () => prompted,
    prompts: () => commandParts,
  };
}

// ----------------------------------------------------------------- V2 driver
function channel<T>() {
  const queue: T[] = [];
  let wake: (() => void) | null = null;
  return {
    push(v: T) {
      queue.push(v);
      wake?.();
    },
    async *iterate(signal?: AbortSignal): AsyncGenerator<T> {
      while (!signal?.aborted) {
        if (queue.length === 0) {
          await new Promise<void>((r) => {
            wake = r;
            signal?.addEventListener("abort", () => r(), { once: true });
          });
          wake = null;
          continue;
        }
        yield queue.shift()!;
      }
    },
  };
}

async function v2Driver(location?: V2Context["location"], beforeAdmission?: (text: string) => Promise<void>): Promise<V2Driver> {
  const hooks = new Map<string, (e: any) => Promise<void> | void>();
  const commandDefs: { name: string; execute: (i: any) => Promise<void> }[] = [];
  /** Synthetic continuations the host admitted, as it persisted them. */
  const synthetics: { sessionID: string; id: string; text: string }[] = [];
  const prompted: Array<Parameters<V2Context["session"]["prompt"]>[0]> = [];
  const events = channel<V2Event>();
  /** Every admitted user message, as the host persists it. */
  const admitted: { sessionID: string; id: string; text: string }[] = [];
  /** Text the host produced for each completed tool call. */
  const toolResults = new Map<string, string>();
  let submitted: { text: string; files?: unknown[] } | undefined;
  let lastMessageId: string | undefined;
  let promptNumber = 0;
  const domain = (d: string) => ({
    hook: async (name: string, fn: any) => {
      hooks.set(`${d}.${name}`, fn);
      return { dispose: async () => {} };
    },
  });
  const ctx = {
    location: location ?? fx("v2", "setup.json").location,
    session: {
      ...domain("session"),
      synthetic: async (i: { sessionID: string; text: string }) => {
        const id = `synth-${synthetics.length + 1}`;
        synthetics.push({ sessionID: i.sessionID, id, text: i.text });
        admitted.push({ sessionID: i.sessionID, id, text: i.text });
        lastMessageId = id;
        return { id };
      },
      prompt: async (input: Parameters<V2Context["session"]["prompt"]>[0]) => {
        prompted.push(input);
        if (beforeAdmission) await beforeAdmission(input.text);
        const messageID = `p-${++promptNumber}`;
        admitted.push({ sessionID: input.sessionID, id: messageID, text: input.text });
        lastMessageId = messageID;
        await hooks.get("session.prompt")?.({
          sessionID: input.sessionID,
          messageID,
          prompt: { text: input.text },
          metadata: input.metadata,
        });
      },
    },
    tool: domain("tool"),
    permission: domain("permission"),
    shell: domain("shell"),
    command: {
      transform: async (fn: any) => {
        fn({ add: (d: any) => commandDefs.push(d) });
        return { dispose: async () => {} };
      },
    },
    skill: {
      transform: async (fn: any) => {
        fn({ list: () => [], get: () => undefined, add: () => {} });
        return { dispose: async () => {} };
      },
    },
    event: { subscribe: ({ signal }: { signal?: AbortSignal } = {}) => events.iterate(signal) },
  } as unknown as V2Context;
  const dispose = location
    ? await v2Setup(ctx)
    : await wireV2(ctx, await createEngine({ cwd: "/tmp", worktree: "/tmp", host: createV2Host(ctx) }));
  const call = (k: string, e: unknown) => hooks.get(k)!(e);
  const emit = async (type: string, sid: string, extra: Record<string, unknown> = {}) => {
    events.push({ type, data: { sessionID: sid, ...extra } });
    await new Promise((r) => setTimeout(r, 5));
  };
  const read = fx<any[]>("v2", "hook_tool.execute.before.json").find((c) => c.tool === "read");
  const contextFx = fx("v2", "hook_session.context.json");
  const contextCall = async (sid: string, messages: unknown[]): Promise<void> => {
    await call("session.context", { ...contextFx, sessionID: sid, system: [], messages });
  };
  /** One model call: assemble the session's messages afresh, as the host does. */
  const modelText = async (sid: string, messageId?: string) => {
    const messages = admitted
      .filter((m) => m.sessionID === sid)
      .map((m) => ({ id: m.id, role: "user", content: [{ type: "text", text: m.text }] }));
    await contextCall(sid, messages);
    const target = messageId ? messages.find((m) => m.id === messageId) : messages.at(-1);
    return target ? target.content.map((p: { text: string }) => p.text).filter(Boolean).join("\n") : "";
  };
  const toolMessage = (callId: string) => ({
    role: "tool",
    content: [{
      type: "tool-result",
      id: callId,
      result: { type: "text", value: toolResults.get(callId) ?? "" },
    }],
  });
  return {
    dispose,
    compacted: (sid, data) => emit("session.compaction.ended", sid, data),
    compactionFailed: (sid) => {
      const failure = fx<V2Event>("v2", "event_session.compaction.failed.json");
      return emit(failure.type, sid, { ...failure.data, sessionID: sid });
    },
    async writeResult(sid, status) {
      if (status === "failed") {
        await call("tool.execute.after", { sessionID: sid, id: "write", tool: "write", input: {}, status: "error", error: new Error("failed") });
        return "";
      }
      const result = { content: status === "empty" ? [] : [{ type: "text", text: "ok" }] };
      await call("tool.execute.after", { sessionID: sid, id: "write", tool: "write", input: {}, status: "completed", result });
      const original = result.content[0]?.text ?? "";
      toolResults.set("write", original);
      // The host result must stay exactly as the host produced it.
      return original;
    },
    async writeCall(sid, path, content) {
      await call("tool.execute.before", { sessionID: sid, id: "write", tool: "write", input: { path, content } });
    },
    async start(sid, prompt) {
      const e = fx("v2", "hook_session.prompt.json");
      const draft = { text: prompt, files: [] as unknown[] };
      const messageID = "p-" + ++promptNumber;
      admitted.push({ sessionID: sid, id: messageID, text: prompt });
      submitted = draft;
      lastMessageId = messageID;
      await call("session.prompt", { ...e, sessionID: sid, messageID, prompt: draft });
      return modelText(sid, messageID);
    },
    async system(sid) {
      const e = { ...contextFx, sessionID: sid, system: [{ type: "text", text: "host system" }] };
      await call("session.context", e);
      return e.system.slice(1).map((p: { text: string }) => p.text);
    },
    async compaction(sid, messages) {
      const e = { ...fx("v2", "hook_session.compaction.json"), sessionID: sid, system: [] as { text: string }[] };
      if (messages) e.messages = messages;
      await call("session.compaction", e);
      return e.system.map((p: { text: string }) => p.text);
    },
    async readCall(sid) {
      const e = { ...read, sessionID: sid, input: { ...read.input } };
      await call("tool.execute.before", e);
      const error = { _tag: "Tool.Error" };
      Object.defineProperty(error, "message", { value: "Error: file not found", enumerable: false });
      await call("tool.execute.after", { ...e, status: "error", error });
    },
    async stop(sid) {
      await call("session.experimental.idle", { sessionID: sid, background: [] });
      await emit("session.execution.succeeded", sid);
    },
    async end(sid) {
      await emit("session.deleted", sid);
    },
    async shellEnv() {
      const e = {
        ...fx("v2", "hook_shell.create.before.json"),
        env: { AIDE_SESSION_ID: "inherited", OPENCODE_SESSION_ID: "inherited" },
      };
      await call("shell.create.before", e);
      return e.env;
    },
    async toolAllowed(sid, agent) {
      const e = { ...fx("v2", "hook_permission.evaluate.json"), sessionID: sid, agent, effect: "allow" };
      await call("permission.evaluate", e);
      return e.effect === "allow";
    },
    async commands() {
      return commandDefs.map((d) => d.name);
    },
    async runCommand(sid, name, args) {
      await commandDefs.find((d) => d.name === name)!.execute({ sessionID: sid, prompt: { text: args }, delivery: "steer" });
      return modelText(sid);
    },
    continuations: async () => {
      const texts: string[] = [];
      for (const entry of synthetics) texts.push(await modelText(entry.sessionID, entry.id));
      return texts;
    },
    prompts: () => prompted.map((input) => input.text),
    commandPrompt: () => prompted.at(-1),
    submittedPrompt: () => submitted,
    lastMessageId: () => lastMessageId,
    modelText,
    contextCall,
    toolMessage,
    async toolText(sid, callId) {
      const message = toolMessage(callId);
      await contextCall(sid, [message]);
      return message.content[0].result.value;
    },
    syntheticPayloads: () => synthetics.map((entry) => entry.text),
    errorWrite: (sid: string) => call("tool.execute.after", {
      sessionID: sid, id: "failed-write", tool: "write",
      input: { path: "/project/failed.ts" }, status: "error",
      error: new Error("write failed"),
    }),
    executeCommand: (sid: string, prompt: { text: string; files: unknown[] }) =>
      commandDefs.find((command) => command.name === "aide:magic")!.execute({
        sessionID: sid, prompt, delivery: "steer",
      }),
  };
}

// ----------------------------------------------------------------- contract
const jobs = (kind: string) =>
  vi
    .mocked(enqueueObservation)
    .mock.calls.map(([j]) => j as unknown as Record<string, any>)
    .filter((j) => j.kind === kind);

it("keeps platform identity and tool conventions local to each engine", async () => {
  const host = { log: vi.fn(), continueSession: vi.fn() };
  const options = { cwd: "/tmp", worktree: "/tmp", host };
  const openCode = await createEngine(options);
  const other = await createSharedEngine(options, {
    platform: "test-host",
    canonicalToolName: () => "Bash",
    normaliseTool: (raw) => ({ raw, name: "Bash", args: { command: "pwd" } }),
    shellExitCode: (result) => result.metadata?.status,
  });
  const env: Record<string, string> = {};
  await other.shellEnv({}, { env });
  expect(env.AIDE_PLATFORM).toBe("test-host");
  await openCode.shellEnv({}, { env });
  expect(env.AIDE_PLATFORM).toBe("opencode");

  const input = { sessionID: "same-session", callID: "call", tool: "shell" };
  const result = { metadata: { exit: 1, status: 2, args: { command: "ls" } } };
  await other.toolAfter(input, result);
  expect(recordToolEvent).toHaveBeenLastCalledWith("aide", "/tmp", expect.objectContaining({
    host: "test-host", exitCode: 2, toolInput: expect.objectContaining({ command: "pwd" }),
  }));
  await openCode.toolAfter(input, result);
  expect(recordToolEvent).toHaveBeenLastCalledWith("aide", "/tmp", expect.objectContaining({
    host: "opencode", exitCode: 1, toolInput: expect.objectContaining({ command: "ls" }),
  }));
});

describe.each([
  ["v1", v1Driver],
  ["v2", v2Driver],
])("OpenCode %s host contract", (host, make) => {
  let d: Driver;
  beforeEach(async () => {
    vi.clearAllMocks();
    vi.mocked(checkPersistence).mockReturnValue(null);
    vi.mocked(getState).mockReturnValue(null);
    d = await make();
  });

  it("injects welcome context into the system prompt once a session starts", async () => {
    await d.start("ses_a", "hello");
    expect(await d.system("ses_a")).toContain("<aide-welcome>WELCOME</aide-welcome>");
  });

  it("keeps injecting on every step (V2 context fires per step)", async () => {
    await d.start("ses_a", "hello");
    await d.system("ses_a");
    expect(await d.system("ses_a")).toContain("<aide-welcome>WELCOME</aide-welcome>");
  });

  it("matches skills from the user prompt and injects them", async () => {
    expect(await d.start("ses_a", "please do magic")).toContain("<skills>SKILLBODY</skills>");
    expect((await d.system("ses_a")).join("")).not.toContain("SKILLBODY");
  });

  it("restores live context after compaction and never promotes it to system", async () => {
    const snapshot = {
      static: { decisions: ["rule"], overridingDecisions: ["priority"], project: ["project note"], global: ["preference"] },
      dynamic: { sessions: [] },
    };
    const submit = async (id: string) => {
      vi.mocked(readSessionContext).mockReturnValueOnce(snapshot);
      return d.start(id, "hello");
    };
    const initial = await submit("ses_a");
    expect(initial).toContain("Overriding decision: priority");
    expect(initial).toContain("Global preference: preference");
    expect(await submit("ses_a")).not.toContain("project note");
    expect(await submit("ses_b")).toContain("project note");
    const prefix = await d.system("ses_a");
    expect(prefix.join("")).not.toContain("project note");
    await d.compaction("ses_a");
    expect(await submit("ses_a")).toContain("project note");
    expect(await d.system("ses_a")).toEqual(prefix);
  });

  it("reminds on a return to a decision after intervening prompts and preserves the prefix", async () => {
    const submit = async (prompt: string) => {
      const rule = "**runtime-paths** Use portable paths.";
      vi.mocked(readSessionContext).mockReturnValueOnce({
        brief: true,
        static: { global: [], project: [], decisions: [rule] },
        dynamic: { sessions: [] },
        sources: [{ kind: "decision", scope: "project", id: "runtime-paths", name: "runtime-paths", content: rule }],
      });
      return d.start("ses_rules", prompt);
    };
    expect(await submit("hello")).toContain("Use portable paths.");
    const prefix = await d.system("ses_rules");
    for (let n = 0; n < 8; n++) expect(await submit("work elsewhere")).not.toContain("Use portable paths.");
    expect(await submit("check runtime-paths")).toContain("Reminder [");
    expect(await submit("check runtime-paths")).not.toContain("Reminder [");
    expect(await d.system("ses_rules")).toEqual(prefix);
  });

  it("reserves space for rules before freezing a welcome that could fill the first prompt", async () => {
    const history = "界".repeat(500);
    vi.mocked(buildWelcomeContext).mockReturnValueOnce(history);
    const submit = async (budget: number) => {
      vi.mocked(readSessionContext).mockReturnValueOnce({
        brief: true, injectionTokenBudget: budget,
        static: { global: [], project: [], decisions: [], overridingDecisions: ["Keep production data private."] },
        dynamic: { sessions: [history] },
      });
      return d.start("ses_tight", "plan");
    };
    const first = await submit(500);
    expect(first).toContain("Overriding decision: Keep production data private.");
    const prefix = await d.system("ses_tight");
    expect(prefix.join("")).toContain("decision_get");
    expect(prefix.join("")).not.toContain(history);
    expect(Buffer.byteLength([...prefix, first].join("\n\n"))).toBeLessThanOrEqual(1500);
    expect(await submit(8000)).not.toContain("Keep production data private.");
    expect(await d.system("ses_tight")).toEqual(prefix);
  });

  it("keeps the cached prefix stable as deferred decisions reach the tail", async () => {
    const submit = async (budget: number) => {
      vi.mocked(readSessionContext).mockReturnValueOnce({
        brief: true, injectionTokenBudget: budget,
        static: { global: [], project: [], decisions: ["first rule", "second " + "x".repeat(1500)] },
        dynamic: { sessions: [] },
      });
      return d.start("ses_budget", "check progress");
    };
    const first = await submit(500);
    expect(first).toContain("first rule");
    expect(first).not.toContain("second ");
    const prefix = await d.system("ses_budget");
    expect(prefix).toContain("<aide-welcome>WELCOME</aide-welcome>");
    const next = await submit(900);
    expect(next).toContain("second ");
    expect(next).not.toContain("first rule");
    expect(await d.system("ses_budget")).toEqual(prefix);
    expect(await submit(900)).not.toContain("second ");
  });

  it("adds aide context to compaction", async () => {
    await d.start("ses_a", "hello");
    vi.mocked(execFileSync).mockClear();
    expect(await d.compaction("ses_a")).toContain("<aide-welcome>WELCOME</aide-welcome>");
    expect(vi.mocked(execFileSync)).toHaveBeenCalledWith(
      "aide", ["session", "context", "--project=test", "--session-limit=2"], expect.anything(),
    );
    expect(vi.mocked(execFileSync).mock.calls.some(([, args]) =>
      Array.isArray(args) && args[0] === "session" && args[1] === "init")).toBe(false);
  });

  it("records the read's file path and canonical tool name", async () => {
    await d.start("ses_a", "hello");
    await d.readCall("ses_a");
    expect(jobs("tool-start").map((j) => j.info)).toContainEqual(
      expect.objectContaining({
        toolName: "Read",
        toolInput: expect.objectContaining({ file_path: "/nonexistent/probe-missing.txt" }),
      }),
    );
    expect(jobs("tool-stats")).toContainEqual(expect.objectContaining({ tool: "Read", session: "ses_a" }));
    expect(vi.mocked(recordToolEvent)).toHaveBeenCalledWith(
      "aide",
      "/tmp",
      expect.objectContaining({ toolName: "Read", sessionId: "ses_a", host: "opencode" }),
    );
  });

  it("continues the session when persistence is active", async () => {
    await d.start("ses_a", "hello");
    vi.mocked(checkPersistence).mockReturnValue({ reason: "KEEP GOING" } as never);
    await d.stop("ses_a");
    expect(await d.continuations()).toEqual(["KEEP GOING"]);
  });

  it("does not continue when persistence is inactive", async () => {
    await d.start("ses_a", "hello");
    await d.stop("ses_a");
    expect(await d.continuations()).toEqual([]);
  });

  it("writes a session summary and runs reflection when the agent stops", async () => {
    await d.start("ses_a", "hello");
    await d.stop("ses_a");
    expect(jobs("session-summary")).toContainEqual(expect.objectContaining({ session: "ses_a" }));
    expect(jobs("command").map((j) => j.args)).toContainEqual(["reflect", "run", "--session=ses_a"]);
  });

  it("runs `aide session end` on teardown", async () => {
    await d.start("ses_a", "hello");
    await d.end("ses_a");
    expect(vi.mocked(execFileSync)).toHaveBeenCalledWith(
      "aide",
      ["session", "end", "--session=ses_a"],
      expect.anything(),
    );
  });

  it("injects shell environment without borrowing another session's identity", async () => {
    await d.start("ses_a", "hello");
    await d.start("ses_b", "hello");
    const env = await d.shellEnv("ses_a");
    expect(env.AIDE_PLATFORM).toBe("opencode");
    expect(env.AIDE_SESSION_ID).toBe(host === "v1" ? "ses_a" : undefined);
    if (host === "v2") expect(env.OPENCODE_SESSION_ID).toBeUndefined();
  });

  it("reuses matches only within one session window and honours explicit commands", async () => {
    expect(await d.start("ses_a", "please do magic")).toContain("SKILLBODY");
    const repeat = await d.start("ses_a", "magic again");
    expect(repeat).toContain("earlier AIDE skill instructions");
    expect(repeat).not.toContain("SKILLBODY");
    expect(await d.start("ses_b", "magic")).toContain("SKILLBODY");
    expect(await d.runCommand("ses_a", "aide:magic", "now")).toContain("SKILLBODY");
    await d.compaction("ses_a");
    expect(await d.start("ses_a", "magic")).toContain("SKILLBODY");
  });

  it("keeps system bytes stable across matches, tool steps, mode changes and commands", async () => {
    await d.start("ses_a", "hello");
    const prefix = await d.system("ses_a");
    expect(await d.start("ses_a", "please do magic")).toContain("SKILLBODY");
    expect(await d.start("ses_b", "hello")).not.toContain("SKILLBODY");
    expect(await d.system("ses_a")).toEqual(prefix);
    await d.readCall("ses_a");
    expect(await d.system("ses_a")).toEqual(prefix);
    vi.mocked(getState).mockReturnValue("swarm");
    const next = await d.start("ses_a", "hello again");
    expect(next).toContain("<aide-messaging>");
    expect(next).not.toContain("SKILLBODY");
    expect(await d.system("ses_a")).toEqual(prefix);
    vi.mocked(getState).mockReturnValue(null);
    await d.runCommand("ses_a", "aide:magic", "now");
    expect(await d.system("ses_a")).toEqual(prefix);
  });

  it("enforces the requesting agent's role only in swarm mode", async () => {
    await d.start("ses_a", "hello");
    await d.start("ses_b", "hello");
    vi.mocked(getState).mockReturnValue("swarm");
    expect(await d.toolAllowed("ses_a", "architect")).toBe(false);
    expect(await d.toolAllowed("ses_b", "executor")).toBe(true);
    vi.mocked(getState).mockReturnValue(null);
    expect(await d.toolAllowed("ses_a", "architect")).toBe(true);
  });

  it("registers aide:<skill> commands and injects instructions when run", async () => {
    expect(await d.commands()).toContain("aide:magic");
    await d.start("ses_a", "hello");
    expect(await d.runCommand("ses_a", "aide:magic", "now")).toContain("<aide-instructions>");
  });
});

describe("OpenCode v2 specifics", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(checkPersistence).mockReturnValue(null);
  });

  it.each(["failed", "empty"] as const)("preserves dependency advice after a %s write result", async status => {
    const directory = mkdtempSync(join(tmpdir(), "aide-advisory-retry-"));
    mkdirSync(join(directory, ".git"));
    const driver = await v2Driver({ directory });
    try {
      const write = async () => {
        vi.mocked(listMemoriesJson).mockReturnValueOnce([{
          id: "1", category: "abandoned", content: "Use the native API.",
          tags: ["project:test", "package:npm:old"],
        }]);
        await driver.writeCall("ses_retry", "package.json", '{"dependencies":{"old":"1"}}');
      };
      vi.mocked(incrementState).mockReturnValueOnce(1);
      await write();
      await driver.writeResult("ses_retry", status);
      expect(incrementState).not.toHaveBeenCalled();
      if (status === "failed") {
        await write();
        expect(await driver.writeResult("ses_retry")).toBe("ok");
        expect(await driver.toolText("ses_retry", "write")).toContain("Use the native API.");
      } else {
        expect(await driver.start("ses_retry", "continue")).toContain("Use the native API.");
      }
      expect(incrementState).toHaveBeenCalledOnce();
      expect(await driver.start("ses_retry", "continue")).not.toContain("Use the native API.");
    } finally {
      await driver.dispose();
      rmSync(directory, { recursive: true, force: true });
    }
  });

  it("injects an abandoned-dependency advisory for a V2 manifest write", async () => {
    const directory = mkdtempSync(join(tmpdir(), "aide-opencode-advisory-"));
    mkdirSync(join(directory, ".git"));
    const driver = await v2Driver({ directory });
    try {
      vi.mocked(listMemoriesJson).mockReturnValueOnce([{
        id: "1", category: "abandoned", content: "Use the native API.",
        tags: ["project:test", "package:npm:old"],
      }]);
      vi.mocked(incrementState).mockReturnValueOnce(1);
      await driver.writeCall("ses_advisory", "package.json", '{"dependencies":{"old":"1"}}');
      // The host result stays as produced; the advice rides along with the
      // model call.
      expect(await driver.writeResult("ses_advisory")).toBe("ok");
      expect(await driver.toolText("ses_advisory", "write")).toContain("Use the native API.");
    } finally {
      await driver.dispose();
      rmSync(directory, { recursive: true, force: true });
    }
  });

  it("keeps tool-result changes out of the host result and replays them per model call", async () => {
    const directory = mkdtempSync(join(tmpdir(), "aide-opencode-tool-hidden-"));
    mkdirSync(join(directory, ".git"));
    const driver = await v2Driver({ directory });
    try {
      await driver.start("ses_tool", "hello");
      vi.mocked(listMemoriesJson).mockReturnValueOnce([{
        id: "1", category: "abandoned", content: "Use the native API.",
        tags: ["project:test", "package:npm:old"],
      }]);
      vi.mocked(incrementState).mockReturnValueOnce(1);
      await driver.writeCall("ses_tool", "package.json", '{"dependencies":{"old":"1"}}');
      expect(await driver.writeResult("ses_tool")).toBe("ok");

      const visible = await driver.toolText("ses_tool", "write");
      expect(visible).toContain("ok");
      expect(visible).toContain("Use the native API.");

      // A host that reuses the assembled message must not collect a second copy.
      const message = driver.toolMessage("write");
      await driver.contextCall("ses_tool", [message]);
      await driver.contextCall("ses_tool", [message]);
      expect(message.content[0].result.value).toBe(visible);
    } finally {
      await driver.dispose();
      rmSync(directory, { recursive: true, force: true });
    }
  });

  it("leaves tool results aide never touched alone", async () => {
    const driver = await v2Driver();
    try {
      await driver.start("ses_untouched_tool", "hello");
      const message = {
        role: "tool",
        content: [{ type: "tool-result", id: "call_other", result: { type: "text", value: "other session" } }],
      };
      await driver.contextCall("ses_untouched_tool", [message]);
      expect(message.content[0].result.value).toBe("other session");
    } finally {
      await driver.dispose();
    }
  });

  it("continues persistence without putting the reason in the transcript", async () => {
    const driver = await v2Driver();
    try {
      await driver.start("ses_persist", "hello");
      vi.mocked(checkPersistence).mockReturnValue({ reason: "KEEP GOING" } as never);
      await driver.stop("ses_persist");
      // The admitted synthetic message carries no text; the reason reaches the
      // model through the context hook.
      expect(driver.syntheticPayloads()).toEqual([""]);
      expect(await driver.continuations()).toEqual(["KEEP GOING"]);
    } finally {
      await driver.dispose();
    }
  });

  it("never falls back to visible continuation text when hidden delivery is unavailable", async () => {
    const synthetic = vi.fn(async () => undefined);
    const host = createV2Host({ session: { synthetic } } as unknown as V2Context);
    expect(await host.continueSession("ses_unknown", "PRIVATE")).toBe(false);
    expect(synthetic).not.toHaveBeenCalled();
    host.hidden.observe([]);
    // A missing synthetic ID prevents attachment. Do not enqueue more empty prompts.
    expect(await host.continueSession("ses_unknown", "PRIVATE")).toBe(false);
    expect(await host.continueSession("ses_unknown", "PRIVATE")).toBe(false);
    expect(synthetic).toHaveBeenCalledExactlyOnceWith({ sessionID: "ses_unknown", text: "", delivery: "queue" });
  });

  it.each([
    { brief: true, eventFirst: true }, { brief: false, eventFirst: true },
    { brief: true, eventFirst: false }, { brief: false, eventFirst: false },
  ])("restores guidance on the first checkpoint inference (brief=$brief, eventFirst=$eventFirst)", async ({ brief, eventFirst }) => {
    const d = await v2Driver();
    const sid = "ses_checkpoint";
    const context = {
      brief,
      static: { decisions: ["current rule"], project: [], global: [] },
      dynamic: { sessions: [] },
    };
    try {
      const original = await d.runCommand(sid, "aide:magic", "before compaction");
      expect(original).toContain("SKILLBODY");
      const prefix = await d.system(sid);
      vi.mocked(readSessionContext).mockReturnValueOnce(context);
      const assembled = (id = "checkpoint") => [
        { id, role: "user", content: [{ type: "text", text: "<conversation-checkpoint>summary" }] },
        { role: "system", content: [{ type: "text", text: "catalog update" }] },
        { id: "shell", role: "user", content: [{ type: "text", text: "shell result" }] },
      ];
      // A second compaction can fail while the previous checkpoint is still
      // the first message. Its replay must not count as a new checkpoint.
      const previous = assembled("previous");
      await d.compaction(sid, assembled("previous"));
      await d.contextCall(sid, previous);
      expect(previous).toEqual(assembled("previous"));
      await d.compactionFailed(sid);
      const first = assembled();
      await d.contextCall(sid, first);
      expect(first).toEqual(assembled());
      vi.mocked(readSessionContext).mockReturnValueOnce(context);
      await d.compaction(sid);
      await d.compacted(sid, { status: "failed" });
      await d.contextCall(sid, first);
      expect(first).toEqual(assembled());
      vi.mocked(readSessionContext).mockReturnValueOnce(context);
      await d.compaction(sid);
      if (eventFirst) await d.compacted(sid);
      const reads = vi.mocked(readSessionContext).mock.calls.length;
      await d.contextCall(sid, []);
      expect(await d.modelText(sid)).toBe(original);
      await d.contextCall(sid, first);
      expect(first[0].content.map(p => p.text).join("")).toContain("current rule");
      expect(first.slice(1)).toEqual(assembled().slice(1));
      if (!eventFirst) await d.compacted(sid);
      const next = assembled();
      await d.contextCall(sid, [...next, { role: "assistant", content: "more work" }]);
      expect(next).toEqual(first);
      expect(await d.system(sid)).toEqual(prefix);
      expect(vi.mocked(readSessionContext).mock.calls.length).toBe(reads);
      vi.mocked(readSessionContext).mockReturnValueOnce(context);
      expect(await d.start(sid, "continue")).toBe("continue");
    } finally {
      await d.dispose();
    }
  });

  it("replays progressive guidance at its original message without changing the prefix or visible prompts", async () => {
    const d = await v2Driver();
    try {
      const submit = async (text: string, decisions: string[]) => {
        vi.mocked(readSessionContext).mockReturnValueOnce({
          static: { decisions, project: [], global: [] },
          dynamic: { sessions: [] },
        });
        const context = await d.start("ses_delta", text);
        expect(d.submittedPrompt()?.text).toBe(text);
        return context;
      };
      const first = await submit("plan", ["initial rule"]);
      const firstId = d.lastMessageId();
      const prefix = await d.system("ses_delta");
      expect(first).toContain("initial rule");
      const delta = await submit("edit", ["initial rule", "edit advice"]);
      expect(delta).toContain("edit advice");
      expect(delta).not.toContain("initial rule");
      expect(await d.modelText("ses_delta", firstId)).toEqual(first);
      expect(await d.system("ses_delta")).toEqual(prefix);
      await d.compaction("ses_delta");
      await d.compacted("ses_delta");
      const restored = await submit("resume", ["initial rule", "edit advice"]);
      expect(restored).toContain("initial rule");
      expect(restored).toContain("edit advice");
      expect(await d.modelText("ses_delta", firstId)).toEqual(first);
      expect(await d.system("ses_delta")).toEqual(prefix);
    } finally {
      await d.dispose();
    }
  });

  it("attaches to a shared project with an active mode, using the location for relative paths", async () => {
    const root = mkdtempSync(join(tmpdir(), "aide-opencode-locations-"));
    const firstDir = join(root, "first");
    const secondDir = join(root, "second");
    mkdirSync(join(root, ".git"));
    mkdirSync(firstDir);
    mkdirSync(secondDir);
    writeFileSync(join(secondDir, "location-only.ts"), "");
    writeFileSync(join(root, "root-only.ts"), "");
    vi.stubEnv("AIDE_PROJECT_ROOT", undefined);
    const drivers: V2Driver[] = [];
    try {
      vi.mocked(getState).mockReturnValue(null);
      const first = await v2Driver({ directory: firstDir, project: { directory: root } });
      drivers.push(first);
      await first.start("ses_first", "hello");
      expect(runSessionInit).toHaveBeenCalledOnce();
      expect(vi.mocked(runSessionInit).mock.calls[0][1]).toBe(firstDir);

      vi.mocked(getState).mockImplementation((_binary, _cwd, key) => key === "mode" ? "swarm" : null);
      const second = await v2Driver({ directory: secondDir, project: { directory: root } });
      drivers.push(second);
      await second.start("ses_second", "hello");
      expect(readSessionContext).toHaveBeenCalledWith("aide", secondDir, "test", 2, expect.any(Object));
      expect(runSessionInit).toHaveBeenCalledOnce();
      expect(await first.toolAllowed("ses_first", "architect")).toBe(false);
      await expect(second.writeCall("ses_second", "location-only.ts")).rejects.toThrow("already exists");
      await expect(second.writeCall("ses_second", "root-only.ts")).resolves.toBeUndefined();
      expect(jobs("tool-start").at(-1)?.info).toMatchObject({
        toolInput: { file_path: join(secondDir, "root-only.ts") },
      });
    } finally {
      await Promise.all(drivers.map((driver) => driver.dispose()));
      vi.unstubAllEnvs();
      vi.mocked(getState).mockReturnValue(null);
      rmSync(root, { recursive: true, force: true });
    }
  });

  it("keeps interleaved V2 hook logs and debug sentinels in their own projects", async () => {
    const temp = mkdtempSync(join(tmpdir(), "aide-opencode-logs-"));
    const first = join(temp, "first");
    const second = join(temp, "second");
    for (const dir of [first, second]) {
      // An enclosing Git worktree takes precedence over a standalone .aide marker.
      mkdirSync(join(dir, ".git"), { recursive: true });
      mkdirSync(join(dir, ".aide"));
    }
    writeFileSync(join(first, ".aide", ".debug"), "");
    vi.stubEnv("AIDE_PROJECT_ROOT", undefined);
    vi.stubEnv("AIDE_DEBUG", undefined);
    const drivers: V2Driver[] = [];
    const log = (dir: string) => join(dir, ".aide", "_logs", "debug.log");
    try {
      const a = await v2Driver({ directory: first });
      drivers.push(a);
      const b = await v2Driver({ directory: second });
      drivers.push(b);
      await Promise.all([
        a.runCommand("ses_first", "aide:magic", "first-private-argument"),
        b.runCommand("ses_second", "aide:magic", "second-before-debug"),
      ]);
      expect(() => readFileSync(log(second), "utf8")).toThrow(/ENOENT/);
      writeFileSync(join(second, ".aide", ".debug"), "");
      await Promise.all([
        b.runCommand("ses_second", "aide:magic", "second-private-argument"),
        a.runCommand("ses_first", "aide:magic", "first-after-second-started"),
      ]);
      const firstLog = readFileSync(log(first), "utf8");
      const secondLog = readFileSync(log(second), "utf8");
      expect(firstLog).toContain("first-private-argument");
      expect(firstLog).toContain("first-after-second-started");
      expect(firstLog).not.toContain("second-private-argument");
      expect(secondLog).toContain("second-private-argument");
      expect(secondLog).not.toContain("second-before-debug");
      expect(secondLog).not.toContain("first-");
    } finally {
      await Promise.all(drivers.map((driver) => driver.dispose()));
      vi.unstubAllEnvs();
      rmSync(temp, { recursive: true, force: true });
    }
  });

  it("captures the non-enumerable tool error message", async () => {
    const d = await v2Driver();
    await d.start("ses_a", "hello");
    await d.readCall("ses_a");
    expect(vi.mocked(recordToolEvent)).toHaveBeenCalledWith(
      "aide",
      "/tmp",
      expect.objectContaining({
        toolName: "Read",
        toolResponse: expect.objectContaining({ isError: true, error: "Error: file not found" }),
      }),
    );
  });

  it("associates each command with its actual admission after a failure or a reordered prompt", async () => {
    let release!: () => void;
    let pending!: () => void;
    const ready = new Promise<void>(resolve => { pending = resolve; });
    const delayed = new Promise<void>(resolve => { release = resolve; });
    const d = await v2Driver(undefined, async text => {
      if (text === "reject") throw new Error("rejected by host");
      if (text === "wait") {
        pending();
        await delayed;
      }
    });
    try {
      await expect(d.runCommand("s", "aide:magic", "reject")).rejects.toThrow("rejected by host");
      expect(await d.runCommand("s", "aide:other", "ok")).toContain("OTHERBODY");
      const first = d.runCommand("s", "aide:magic", "wait");
      await ready;
      expect(await d.runCommand("s", "aide:other", "overtake")).toContain("OTHERBODY");
      release();
      expect(await first).toContain("SKILLBODY");
    } finally {
      release();
      await d.dispose();
    }
  });

  it("preserves command attachments and their mention offsets", async () => {
    const d = await v2Driver();
    const prompt = {
      text: " @file",
      files: [{ uri: "file:///project/file", mention: { start: 1, end: 6, text: "@file" } }],
    };
    await d.executeCommand("ses_a", prompt);
    expect(d.commandPrompt()).toMatchObject({ files: prompt.files, delivery: "steer" });
    // The command submits the user's own text untouched; the instructions
    // travel with the model call instead of the persisted prompt.
    expect(d.commandPrompt()?.text).toBe(" @file");
    expect(await d.modelText("ses_a")).toContain("<aide-instructions>");
    expect(await d.system("ses_a")).not.toContain("<skills>SKILLBODY</skills>");
  });

  it("keeps injected context out of the persisted prompt and replays it per model call", async () => {
    const d = await v2Driver();
    const visible = await d.start("ses_hidden", "please do magic");
    // What the user typed is what the host stores and renders.
    expect(d.submittedPrompt()?.text).toBe("please do magic");
    expect(d.commandPrompt()).toBeUndefined();
    expect(visible).toContain("please do magic");
    expect(visible).toContain("<skills>SKILLBODY</skills>");

    // Every step re-assembles messages from persisted history, so the block is
    // reapplied each time and the window keeps its earlier turns.
    const second = await d.start("ses_hidden", "magic again");
    expect(second).toContain("earlier AIDE skill instructions");
    expect(second).not.toContain("SKILLBODY");
    const firstId = "p-1";
    expect(await d.modelText("ses_hidden", firstId)).toContain("<skills>SKILLBODY</skills>");
    expect(await d.modelText("ses_hidden", d.lastMessageId())).toBe(second);
  });

  it("does not accumulate copies when a host reuses message objects across steps", async () => {
    const d = await v2Driver();
    await d.start("ses_reuse", "please do magic");
    const messages = [{ id: d.lastMessageId(), role: "user", content: [{ type: "text", text: "please do magic" }] }];
    await d.contextCall("ses_reuse", messages);
    await d.contextCall("ses_reuse", messages);
    await d.contextCall("ses_reuse", messages);
    const text = messages[0].content.map((p: { text: string }) => p.text).join("\n");
    expect(text.match(/<skills>SKILLBODY<\/skills>/g)).toHaveLength(1);
  });

  it("leaves messages aide never enriched untouched", async () => {
    const d = await v2Driver();
    await d.start("ses_untouched", "hello");
    const messages = [
      { id: "msg_other", role: "user", content: [{ type: "text", text: "from another session" }] },
      { id: "msg_assistant", role: "assistant", content: [{ type: "text", text: "reply" }] },
    ];
    await d.contextCall("ses_untouched", messages);
    expect(messages.map((m) => m.content.map((p: { text: string }) => p.text).join(""))).toEqual([
      "from another session",
      "reply",
    ]);
  });

  it("records a failed mutation without creating a success memory", async () => {
    const d = await v2Driver();
    await d.start("ses_a", "hello");
    await d.errorWrite("ses_a");
    expect(jobs("partial-memory")).toEqual([]);
    expect(vi.mocked(recordToolEvent)).toHaveBeenCalledWith(
      "aide", "/tmp", expect.objectContaining({
        toolName: "Write", toolResponse: expect.objectContaining({ isError: true, error: "write failed" }),
      }),
    );
  });

  it("ignores events for sessions this location never started", async () => {
    const d = await v2Driver();
    await d.stop("ses_other");
    expect(jobs("session-summary")).toEqual([]);
  });

  it("registers V2 skills with hyphenated aide- IDs without colliding with flat user skills", async () => {
    const registerWithExisting = async (existingIds: string[]) => {
      const added: Array<{ id: string; name: string }> = [];
      const existing = new Set(existingIds);
      const ctx = {
        location: { directory: "/tmp" },
        session: {
          hook: async () => ({ dispose: async () => {} }),
          prompt: async () => {},
          get: async () => ({}),
        },
        tool: {
          hook: async () => ({ dispose: async () => {} }),
          transform: async () => ({ dispose: async () => {} }),
        },
        command: { transform: async () => ({ dispose: async () => {} }) },
        skill: {
          transform: async (fn: any) => {
            fn({
              list: () => [],
              get: (id: string) => (existing.has(id) ? { id, name: id, path: "", content: "" } : undefined),
              add: (skill: { id: string; name: string }) => added.push({ id: skill.id, name: skill.name }),
            });
            return { dispose: async () => {} };
          },
        },
        event: {
          subscribe: async function* () {
            /* empty */
          },
        },
      };
      const engine = await createEngine({ cwd: "/tmp", worktree: "/tmp", host: createV2Host(ctx as any) });
      await wireV2(ctx as any, engine);
      return added;
    };

    expect(await registerWithExisting(["magic"])).toEqual([
      { id: "aide-magic", name: "aide-magic" },
      { id: "aide-other", name: "aide-other" },
    ]);
    expect(await registerWithExisting(["aide-magic", "aide-other"])).toEqual([]);
  });
});

describe("OpenCode v1 specifics", () => {
  beforeEach(() => vi.clearAllMocks());

  it("does not treat assistant text as a user prompt", async () => {
    const client = { app: { log: async () => {} } } as unknown as OpenCodeClient;
    const engine = await createEngine({ cwd: "/tmp", worktree: "/tmp", host: createV1Host(client) });
    const hooks = v1Hooks(engine);
    const sid = "ses_v1";
    await hooks.event!({ event: { type: "session.created", properties: { info: { id: sid } } } });
    await hooks.event!({
      event: { type: "message.updated", properties: { info: { id: "m_asst", role: "assistant", sessionID: sid } } },
    });
    await hooks.event!({
      event: {
        type: "message.part.updated",
        properties: { part: { id: "p1", type: "text", text: "I will do magic", sessionID: sid, messageID: "m_asst" } },
      },
    });
    const out = { system: [] as string[] };
    await hooks["experimental.chat.system.transform"]!({ sessionID: sid, model: { providerID: "p", modelID: "m" } }, out);
    expect(out.system.join("\n")).not.toContain("SKILLBODY");
  });
});
