/**
 * V1 event handling: user prompts come from `message.part.updated` text
 * parts, which carry no role. Assistant text must not be matched as a prompt.
 */
vi.mock("../lib/background-observability.js", () => ({ enqueueObservation: vi.fn(() => true) }));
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

import { describe, expect, it, vi } from "vitest";
import { createHooks } from "../opencode/v1.js";
import type { OpenCodeClient } from "../opencode/types.js";

async function session(text: string, role: "user" | "assistant") {
  const hooks = await createHooks("/tmp", "/tmp", { app: { log: async () => {} } } as unknown as OpenCodeClient);
  const sid = "ses_v1";
  await hooks.event!({ event: { type: "session.created", properties: { info: { id: sid } } } });
  await hooks.event!({ event: { type: "message.updated", properties: { info: { id: "m1", role, sessionID: sid } } } });
  await hooks.event!({
    event: { type: "message.part.updated", properties: { part: { id: "p1", type: "text", text, sessionID: sid, messageID: "m1" } } },
  });
  const out = { system: [] as string[] };
  await hooks["experimental.chat.system.transform"]!({ sessionID: sid, model: { providerID: "p", modelID: "m" } }, out);
  return out.system.join("\n");
}

describe("V1 prompt detection", () => {
  it("matches skills from user text", async () => {
    expect(await session("please do magic", "user")).toContain("SKILLBODY");
  });

  it("does not treat assistant text as a user prompt", async () => {
    expect(await session("I will do magic", "assistant")).not.toContain("SKILLBODY");
  });
});
