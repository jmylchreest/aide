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
    buildWelcomeContext: () => "<aide-welcome>WELCOME</aide-welcome>",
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
import { runSessionInit, readSessionContext } from "../core/session-init.js";
import { recordToolEvent } from "../core/tool-observe.js";
import { createEngine } from "../opencode/core/engine.js";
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
  compaction(sessionId: string): Promise<string[]>;
  /** Fixture-shaped read of a missing file: before + after (error on V2). */
  readCall(sessionId: string): Promise<void>;
  /** Host's "agent finished its turn" signal. */
  stop(sessionId: string): Promise<void>;
  /** Host's session teardown signal. */
  end(sessionId: string): Promise<void>;
  shellEnv(sessionId: string): Promise<Record<string, string>>;
  toolAllowed(sessionId: string, agent: string): Promise<boolean>;
  commands(): Promise<string[]>;
  runCommand(sessionId: string, name: string, args: string): Promise<void>;
  /** Texts the host was asked to continue the session with. */
  continuations(): string[];
  /** Texts the host was asked to send as prompts (commands). */
  prompts(): string[];
}

interface V2Driver extends Driver {
  dispose(): Promise<void>;
  writeResult(sessionId: string, status?: "failed" | "empty"): Promise<string>;
  writeCall(sessionId: string, path: string, content?: string): Promise<void>;
  commandPrompt(): Parameters<V2Context["session"]["prompt"]>[0] | undefined;
  errorWrite(sessionId: string): Promise<void> | void;
  executeCommand(sessionId: string, prompt: { text: string; files: unknown[] }): Promise<void>;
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

async function v2Driver(location?: V2Context["location"]): Promise<V2Driver> {
  const hooks = new Map<string, (e: any) => Promise<void> | void>();
  const commandDefs: { name: string; execute: (i: any) => Promise<void> }[] = [];
  const synthetic: string[] = [];
  const prompted: Array<Parameters<V2Context["session"]["prompt"]>[0]> = [];
  const events = channel<V2Event>();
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
      synthetic: async (i: { text: string }) => {
        synthetic.push(i.text);
      },
      prompt: async (input: Parameters<V2Context["session"]["prompt"]>[0]) => {
        prompted.push(input);
        await hooks.get("session.prompt")?.({
          sessionID: input.sessionID,
          messageID: `p-${++promptNumber}`,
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
  return {
    dispose,
    async writeResult(sid, status) {
      if (status === "failed") {
        await call("tool.execute.after", { sessionID: sid, id: "write", tool: "write", input: {}, status: "error", error: new Error("failed") });
        return "";
      }
      const result = { content: status === "empty" ? [] : [{ type: "text", text: "ok" }] };
      await call("tool.execute.after", { sessionID: sid, id: "write", tool: "write", input: {}, status: "completed", result });
      return result.content[0]?.text ?? "";
    },
    async writeCall(sid, path, content) {
      await call("tool.execute.before", { sessionID: sid, id: "write", tool: "write", input: { path, content } });
    },
    async start(sid, prompt) {
      const e = fx("v2", "hook_session.prompt.json");
      const submitted = { text: prompt, files: [] };
      await call("session.prompt", {
        ...e, sessionID: sid, messageID: "p-" + ++promptNumber, prompt: submitted,
      });
      return submitted.text;
    },
    async system(sid) {
      const e = { ...contextFx, sessionID: sid, system: [{ type: "text", text: "host system" }] };
      await call("session.context", e);
      return e.system.slice(1).map((p: { text: string }) => p.text);
    },
    async compaction(sid) {
      const e = { ...fx("v2", "hook_session.compaction.json"), sessionID: sid, system: [] as { text: string }[] };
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
    },
    continuations: () => synthetic,
    prompts: () => prompted.map((input) => input.text),
    commandPrompt: () => prompted.at(-1),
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
    await d.runCommand("ses_a", "aide:magic", "now");
    expect(d.prompts().join("")).toContain("SKILLBODY");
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
    await d.runCommand("ses_a", "aide:magic", "now");
    expect(d.prompts().join("\n")).toContain("<aide-instructions>");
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
        expect(await driver.writeResult("ses_retry")).toContain("Use the native API.");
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
      expect(await driver.writeResult("ses_advisory")).toContain("Use the native API.");
    } finally {
      await driver.dispose();
      rmSync(directory, { recursive: true, force: true });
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

      vi.mocked(getState).mockImplementation((_binary, _cwd, key) => key === "mode" ? "swarm" : null);
      const second = await v2Driver({ directory: secondDir, project: { directory: root } });
      drivers.push(second);
      await second.start("ses_second", "hello");
      expect(readSessionContext).toHaveBeenCalledWith("aide", expect.stringContaining("aide-opencode-locations-"), "test", 2);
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

  it("preserves command attachments and their mention offsets", async () => {
    const d = await v2Driver();
    const prompt = {
      text: " @file",
      files: [{ uri: "file:///project/file", mention: { start: 1, end: 6, text: "@file" } }],
    };
    await d.executeCommand("ses_a", prompt);
    expect(d.commandPrompt()).toMatchObject({ files: prompt.files, delivery: "steer" });
    expect(d.commandPrompt()?.text).toMatch(/^ @file\n\n<aide-instructions>/);
    expect(await d.system("ses_a")).not.toContain("<skills>SKILLBODY</skills>");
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
    ]);
    expect(await registerWithExisting(["aide-magic"])).toEqual([]);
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
