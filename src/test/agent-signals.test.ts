import { beforeEach, describe, expect, it, vi } from "vitest";

const mocks = vi.hoisted(() => ({
  readStdin: vi.fn(),
  emitHookResult: vi.fn(),
  emitInjectionEvent: vi.fn(),
  execFileSync: vi.fn(),
}));
vi.mock("child_process", () => ({ execFileSync: mocks.execFileSync }));
vi.mock("../lib/hook-utils.js", () => ({
  readStdin: mocks.readStdin,
  emitHookResult: mocks.emitHookResult,
  installHookSafetyNet: vi.fn(),
  findAideBinary: () => "aide",
}));
vi.mock("../core/read-tracking.js", () => ({
  emitInjectionEvent: mocks.emitInjectionEvent,
}));
vi.mock("../lib/logger.js", () => ({
  Logger: class {
    info = vi.fn();
    error = vi.fn();
    debug = vi.fn();
  },
}));

beforeEach(() => {
  vi.resetModules();
  vi.clearAllMocks();
});

async function preToolUse(
  signals: Record<string, unknown>,
  input: { agent_id?: string; session_id: string; tool_name?: string },
) {
  mocks.readStdin.mockResolvedValue(
    JSON.stringify({
      hook_event_name: "PreToolUse",
      cwd: "/project",
      tool_name: "Edit",
      ...input,
    }),
  );
  // Only the worker was registered by SubagentStart. Querying the parent
  // would silently pass through before checking the worker's signals.
  mocks.execFileSync.mockImplementation((_: string, args: string[]) => {
    if (args[1] === "identify") {
      return JSON.stringify(
        args.includes("--agent=worker") ? { parent_session: "lead" } : {},
      );
    }
    if (args[1] === "signals") {
      return JSON.stringify(args.includes("--agent=worker") ? signals : {});
    }
    return "";
  });
  await import("../hooks/agent-signals.js");
  await vi.waitFor(() => expect(mocks.emitHookResult).toHaveBeenCalledOnce());
  return mocks.emitHookResult.mock.calls[0][0];
}

describe("Swarm PreToolUse signals", () => {
  const worker = { session_id: "lead", agent_id: "worker" };

  it.each([{ paused: true }, { halt: true }])(
    "blocks the child when the tool event carries the parent session (%j)",
    async (signals) => {
      expect(await preToolUse(signals, worker)).toMatchObject({
        continue: false,
      });
    },
  );

  it("acknowledges priority messages for the worker and records the parent session", async () => {
    const result = await preToolUse(
      {
        high_priority_messages: [{ id: 7, from: "lead", content: "Check UTC" }],
      },
      worker,
    );
    expect(result.hookSpecificOutput?.additionalContext).toContain("Check UTC");
    expect(mocks.execFileSync).toHaveBeenCalledWith(
      "aide",
      ["message", "ack", "7", "--agent=worker"],
      expect.anything(),
    );
    expect(mocks.emitInjectionEvent).toHaveBeenCalledWith(
      "aide",
      "/project",
      expect.objectContaining({ sessionId: "lead" }),
    );
  });

  it("keeps the session fallback for hosts without a separate agent ID", async () => {
    expect(
      await preToolUse({ paused: true }, { session_id: "worker" }),
    ).toMatchObject({ continue: false });
  });

  it("leaves the orchestrator alone", async () => {
    expect(await preToolUse({ halt: true }, { session_id: "lead" })).toEqual({
      continue: true,
    });
    expect(mocks.execFileSync).toHaveBeenCalledOnce();
  });
});
