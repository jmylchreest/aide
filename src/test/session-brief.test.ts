import { afterEach, expect, it, vi } from "vitest";
import { execFileSync } from "child_process";
import {
  runSessionInit,
  readSessionContext,
  buildWelcomeContext,
} from "../core/session-init.js";
import { ContextDelivery, startupSnapshot } from "../core/context-delivery.js";
import type { SessionState } from "../core/types.js";
import {
  fetchSubagentMemories,
  formatSubagentContext,
} from "../core/subagent-context.js";

vi.mock("child_process", () => ({ execFileSync: vi.fn() }));
const state = { cwd: process.cwd(), sessionId: "test-session" } as SessionState;
const response = {
  brief: true,
  decisions: [
    {
      topic: "paths",
      value: "Use portable paths.",
      origin_kind: "parent",
      origin_name: "workspace",
      expandable: true,
    },
  ],
  global_memories: [],
  project_memories: [
    {
      id: "m123",
      category: "decision",
      created_at: "2026-04-10T16:00:00Z",
      tags: [],
      content: "Historical note…",
    },
  ],
  recent_sessions: [
    {
      session_id: "old",
      memories: [{ id: "m456", category: "session", content: "Prior work…" }],
    },
  ],
  codebase_map: [{ name: "runtime", hub: "src/runtime.ts", size: 9 }],
};

afterEach(() => {
  vi.unstubAllEnvs();
  vi.clearAllMocks();
});

it("seeds a brief with effective rules, optional experience and retrieval routes on the first model request", () => {
  vi.stubEnv("AIDE_CONTEXT_MODE", "brief");
  vi.mocked(execFileSync).mockReturnValue(JSON.stringify(response));
  const context = runSessionInit("aide", state.cwd, "project", 2);
  const text = buildWelcomeContext(state, context);
  expect(vi.mocked(execFileSync).mock.calls[0][1]).toContain("--brief");
  for (const fragment of [
    "Project brief",
    "decision_list",
    "decision_search",
    "decision_get",
    "decision_history",
    "memory_list",
    "memory_search",
    "memory_get",
    "code_search",
    "Use portable paths.",
    "workspace",
    "[more]",
    "m123",
    "2026-04-10",
    "m456",
    "src/runtime.ts",
  ]) {
    expect(text).toContain(fragment);
  }
  expect(context.sources?.find((s) => s.id === "m123")?.content).toBe(
    context.static.project[0],
  );
  expect(text).not.toContain("start with `./.aide/bin/aide decision context`");
  expect(text.indexOf("src/runtime.ts")).toBeLessThan(
    text.indexOf("Use portable paths."),
  );
  expect(text.match(/src\/runtime\.ts/g)).toHaveLength(1);
  expect(text.match(/Prior work/g)).toHaveLength(1);
  const fixed = buildWelcomeContext(state, startupSnapshot(context));
  const delivery = new ContextDelivery();
  const first = delivery.prepare(context);
  expect(fixed).toContain("decision_search");
  expect(fixed).not.toContain("Use portable paths.");
  expect(first.text).toContain("Use portable paths.");
  expect(first.text).toContain("m123");
  first.acknowledge();
  const refresh = readSessionContext("aide", state.cwd, "project", 2)!;
  expect(vi.mocked(execFileSync).mock.calls.at(-1)?.[1]).toContain("--brief");
  expect(delivery.prepare(refresh).text).toBe("");
  refresh.static.project = [];
  const rotated = delivery.prepare(refresh);
  expect(rotated.text).toContain("selected memory previews");
  expect(rotated.text).not.toContain("Disregard");
  rotated.acknowledge();
  refresh.static.decisions = [];
  expect(delivery.prepare(refresh).text).toContain("Disregard");
});

it("preserves legacy guidance when the binary does not signal support", () => {
  vi.stubEnv("AIDE_CONTEXT_MODE", "brief");
  vi.mocked(execFileSync).mockReturnValue(
    JSON.stringify({ ...response, brief: undefined }),
  );
  const text = buildWelcomeContext(
    state,
    runSessionInit("aide", state.cwd, "project", 2),
  );
  expect(text).toContain("aide decision context");
  expect(text).not.toContain("decision_search");
});

it("primes subagents from one read-only snapshot without recent session history", () => {
  vi.stubEnv("AIDE_CONTEXT_MODE", "brief");
  vi.mocked(execFileSync).mockReturnValue(JSON.stringify(response));
  const memories = fetchSubagentMemories("aide", state.cwd, "project", {
    timeoutMs: 1200,
  });
  const prompt = formatSubagentContext(memories);
  expect(vi.mocked(execFileSync)).toHaveBeenCalledExactlyOnceWith(
    "aide",
    ["session", "context", "--project=project", "--session-limit=0", "--brief"],
    expect.objectContaining({ timeout: 1200 }),
  );
  expect(prompt).toContain("decision_search");
  expect(prompt).toContain("Use portable paths.");
  expect(prompt).toContain("m123");
  expect(prompt).not.toContain("Prior work");
});

it("defaults to the full context", () => {
  vi.stubEnv("AIDE_CONTEXT_MODE", undefined);
  vi.mocked(execFileSync).mockReturnValue(
    JSON.stringify({ ...response, brief: undefined }),
  );
  runSessionInit("aide", state.cwd, "project", 2);
  expect(vi.mocked(execFileSync).mock.calls[0][1]).not.toContain("--brief");
});
