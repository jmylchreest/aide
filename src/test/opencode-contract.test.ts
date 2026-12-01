/**
 * Host contract suite: the same aide behaviours, driven through the V1 and V2
 * adapters over one engine. Payload shapes come from captured fixtures
 * (src/test/fixtures/opencode/{v1,v2}). A behaviour added to the engine must
 * be wired on both hosts, or this suite says which one is missing.
 */
vi.mock("../lib/background-observability.js", () => ({ enqueueObservation: vi.fn(() => true), drainObservations: vi.fn(async () => true) }));
vi.mock("child_process", () => ({ execFileSync: vi.fn(() => "") }));
vi.mock("../core/mcp-sync.js", () => ({ syncMcpServers: vi.fn() }));
vi.mock("../core/session-init.js", async (original) => ({
  ...(await original<object>()),
  ensureDirectories: vi.fn(),
  loadConfig: () => ({}),
  cleanupStaleStateFiles: vi.fn(),
  resetHudState: vi.fn(),
  runSessionInit: () => ({}),
  initializeSession: (sessionId: string) => ({ sessionId, cwd: "/tmp", startedAt: "t" }),
  buildWelcomeContext: () => "<aide-welcome>WELCOME</aide-welcome>",
  getProjectName: () => "test",
}));
vi.mock("../core/aide-client.js", async (original) => ({
  ...(await original<object>()),
  findAideBinary: () => "aide",
  getState: () => null,
  setState: vi.fn(),
}));
vi.mock("../core/skill-matcher.js", () => {
  const skill = { name: "magic", description: "magic skill", path: "/s/magic/SKILL.md", content: "SKILLBODY", triggers: ["magic"] };
  return {
    discoverSkills: () => [skill],
    matchSkills: (prompt: string) => (prompt.includes("magic") ? [skill] : []),
    formatSkillsContext: () => "<skills>SKILLBODY</skills>",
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
import { readFileSync } from "fs";
import { join } from "path";
import { execFileSync } from "child_process";
import { enqueueObservation } from "../lib/background-observability.js";
import { checkPersistence } from "../core/persistence-logic.js";
import { recordToolEvent } from "../core/tool-observe.js";
import { createEngine } from "../opencode/core/engine.js";
import { v1Hooks } from "../opencode/v1.js";
import { createV1Host } from "../opencode/v1-host.js";
import { createV2Host, wireV2 } from "../opencode/v2.js";
import type { Hooks, OpenCodeClient, OpenCodeToolResult } from "../opencode/types.js";
import type { V2Context, V2Event } from "../opencode/v2-types.js";

const FIX = join(__dirname, "fixtures", "opencode");
const fx = <T = any>(host: string, name: string): T =>
  JSON.parse(readFileSync(join(FIX, host, name), "utf8"));

/** What every host adapter must let the suite do. */
interface Driver {
  /** Start a session the way the host first signals it, with a user prompt. */
  start(sessionId: string, prompt: string): Promise<void>;
  /** Run the per-request system hook; return text aide added. */
  system(sessionId: string): Promise<string[]>;
  compaction(sessionId: string): Promise<string[]>;
  /** Fixture-shaped read of a missing file: before + after (error on V2). */
  readCall(sessionId: string): Promise<void>;
  /** Host's "agent finished its turn" signal. */
  stop(sessionId: string): Promise<void>;
  /** Host's session teardown signal. */
  end(sessionId: string): Promise<void>;
  shellEnv(): Promise<Record<string, string>>;
  commands(): Promise<string[]>;
  runCommand(sessionId: string, name: string, args: string): Promise<void>;
  /** Texts the host was asked to continue the session with. */
  continuations(): string[];
  /** Texts the host was asked to send as prompts (commands). */
  prompts(): string[];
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
  return {
    async start(sid, prompt) {
      await hooks.event!({ event: { type: "session.created", properties: { info: { id: sid } } } });
      await hooks.event!({
        event: {
          type: "message.part.updated",
          properties: { part: { id: `p-${sid}`, type: "text", text: prompt, sessionID: sid, messageID: "m" } },
        },
      });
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
    async shellEnv() {
      const out = { env: {} as Record<string, string> };
      await hooks["shell.env"]!({ cwd: "/tmp" }, out);
      return out.env;
    },
    async commands() {
      const cfg: Record<string, any> = {};
      await hooks.config!(cfg);
      return Object.keys(cfg.command ?? {});
    },
    async runCommand(sid, name, args) {
      const out = { parts: [] as { type: string; text: string }[] };
      await hooks["command.execute.before"]!({ command: name, sessionID: sid, arguments: args }, out);
      commandParts.push(...out.parts.map((p) => p.text));
    },
    continuations: () => prompted,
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

async function v2Driver(): Promise<Driver> {
  const hooks = new Map<string, (e: any) => Promise<void> | void>();
  const commandDefs: { name: string; execute: (i: any) => Promise<void> }[] = [];
  const synthetic: string[] = [];
  const prompted: string[] = [];
  const events = channel<V2Event>();
  const domain = (d: string) => ({
    hook: async (name: string, fn: any) => {
      hooks.set(`${d}.${name}`, fn);
      return { dispose: async () => {} };
    },
  });
  const ctx = {
    location: fx("v2", "setup.json").location,
    session: {
      ...domain("session"),
      synthetic: async (i: { text: string }) => {
        synthetic.push(i.text);
      },
      prompt: async (i: { text: string }) => {
        prompted.push(i.text);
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
  const engine = await createEngine({ cwd: "/tmp", worktree: "/tmp", host: createV2Host(ctx) });
  await wireV2(ctx, engine);
  const call = (k: string, e: unknown) => hooks.get(k)!(e);
  const emit = async (type: string, sid: string, extra: Record<string, unknown> = {}) => {
    events.push({ type, data: { sessionID: sid, ...extra } });
    await new Promise((r) => setTimeout(r, 5));
  };
  const read = fx<any[]>("v2", "hook_tool.execute.before.json").find((c) => c.tool === "read");
  const contextFx = fx("v2", "hook_session.context.json");
  return {
    async start(sid, prompt) {
      const e = fx("v2", "hook_session.prompt.json");
      await call("session.prompt", { ...e, sessionID: sid, prompt: { text: prompt, files: [] } });
    },
    async system(sid) {
      const e = { ...contextFx, sessionID: sid, system: [{ type: "text", text: "host system" }] };
      await call("session.context", e);
      return e.system.slice(1).map((p: { text: string }) => p.text);
    },
    async compaction(sid) {
      const e = { ...contextFx, sessionID: sid, system: [] as { text: string }[] };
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
      const e = { ...fx("v2", "hook_shell.create.before.json"), env: {} as Record<string, string> };
      await call("shell.create.before", e);
      return e.env;
    },
    async commands() {
      return commandDefs.map((d) => d.name);
    },
    async runCommand(sid, name, args) {
      await commandDefs.find((d) => d.name === name)!.execute({ sessionID: sid, prompt: { text: args }, delivery: "steer" });
    },
    continuations: () => synthetic,
    prompts: () => prompted,
  };
}

// ----------------------------------------------------------------- contract
const jobs = (kind: string) =>
  vi
    .mocked(enqueueObservation)
    .mock.calls.map(([j]) => j as unknown as Record<string, any>)
    .filter((j) => j.kind === kind);

describe.each([
  ["v1", v1Driver],
  ["v2", v2Driver],
])("OpenCode %s host contract", (_host, make) => {
  let d: Driver;
  beforeEach(async () => {
    vi.clearAllMocks();
    vi.mocked(checkPersistence).mockReturnValue(null);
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
    await d.start("ses_a", "please do magic");
    expect(await d.system("ses_a")).toContain("<skills>SKILLBODY</skills>");
  });

  it("adds aide context to compaction", async () => {
    await d.start("ses_a", "hello");
    expect(await d.compaction("ses_a")).toContain("<aide-welcome>WELCOME</aide-welcome>");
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
    expect(d.continuations()).toEqual(["KEEP GOING"]);
  });

  it("does not continue when persistence is inactive", async () => {
    await d.start("ses_a", "hello");
    await d.stop("ses_a");
    expect(d.continuations()).toEqual([]);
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

  it("injects AIDE_* env into shells", async () => {
    await d.start("ses_a", "hello");
    expect(await d.shellEnv()).toMatchObject({ AIDE_PLATFORM: "opencode", AIDE_SESSION_ID: "ses_a" });
  });

  it("registers aide:<skill> commands and injects instructions when run", async () => {
    expect(await d.commands()).toContain("aide:magic");
    await d.start("ses_a", "hello");
    await d.runCommand("ses_a", "aide:magic", "now");
    expect(d.prompts().join("\n")).toContain("<aide-instructions>");
  });
});

describe("OpenCode v2 specifics", () => {
  beforeEach(() => {
    vi.clearAllMocks();
    vi.mocked(checkPersistence).mockReturnValue(null);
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

  it("ignores events for sessions this location never started", async () => {
    const d = await v2Driver();
    await d.stop("ses_other");
    expect(jobs("session-summary")).toEqual([]);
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
