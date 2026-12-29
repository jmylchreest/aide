import { execFileSync } from "child_process";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, expect, it, vi } from "vitest";
import {
  fetchSubagentMemories,
  formatSubagentContext,
  prepareSubagentContext,
} from "../core/subagent-context.js";

vi.mock("child_process", () => ({ execFileSync: vi.fn() }));
afterEach(() => vi.unstubAllEnvs());

const records = {
  overridingDecisions: ["Stay in this project."],
  decisions: ["Run tests."],
  global: ["A preference."],
  project: ["A memory."],
};

it("keeps the complete section order when the whole message fits", () => {
  const text = formatSubagentContext(
    { ...records, injectionTokenBudget: 8000 },
    { includeMessaging: true },
  );
  expect(text).toMatch(/^<aide-subagent-context>\n\nDecisions without/);
  expect(text).toContain(
    "## User Preferences\n\n- A preference.\n\n## Project Context\n\n- A memory.\n\n## Overriding Decisions",
  );
  expect(text).toContain(
    "- Stay in this project.\n\n## Project Decisions\n\n- Run tests.\n\n## Agent Communication",
  );
  expect(text).toMatch(/\n\n<\/aide-subagent-context>$/);
});

it("reserves room for both decision sections ahead of memory and messaging", () => {
  const { text, delivery } = prepareSubagentContext(
    {
      ...records,
      injectionTokenBudget: 300,
      global: ["extra".repeat(100)],
      project: ["history".repeat(100)],
    },
    { includeMessaging: true },
  );
  expect(Buffer.byteLength(text)).toBeLessThanOrEqual(900);
  expect(text).toContain("Stay in this project.");
  expect(text).toContain("Run tests.");
  expect(text).not.toMatch(/extra|history|Agent Communication|decision_list/);
  expect(delivery.deferredCount).toBe(2);
});

it("omits an entire multi-byte rule and directs the child to the effective rules", () => {
  const { text, delivery } = prepareSubagentContext({
    ...records,
    injectionTokenBudget: 460,
    decisions: ["界".repeat(300), ...records.decisions],
  });
  expect(Buffer.byteLength(text)).toBeLessThanOrEqual(1380);
  expect(text).not.toContain("界");
  expect(text).toContain("Stay in this project.");
  expect(text).toContain("Run tests.");
  expect(text).toContain("decision_list(effective=true)");
  expect(delivery.deferredCount).toBe(3);
});

it("honours the snapshot budget when Antigravity uses the default formatter", () => {
  vi.stubEnv("AIDE_DISCLOSURE_MODE", "progressive");
  vi.mocked(execFileSync).mockReturnValueOnce(
    JSON.stringify({
      brief: true,
      injection_token_budget: 50,
      decisions: [{ topic: "tests", value: "Run tests." }],
      global_memories: [],
      project_memories: [],
      recent_sessions: [],
    }),
  );
  const memories = fetchSubagentMemories("aide", process.cwd(), "project");
  const text = formatSubagentContext(memories);
  expect(Buffer.byteLength(text)).toBeLessThanOrEqual(150);
  expect(text).toMatch(
    /^<aide-subagent-context>\s+.*decision_list\(effective=true\).*\s+<\/aide-subagent-context>$/,
  );
  expect(formatSubagentContext({ ...memories, injectionTokenBudget: 1 })).toBe(
    "",
  );
});

it("uses the installed Codex child hook limit even with an unlimited internal budget", () => {
  const cwd = mkdtempSync(join(tmpdir(), "aide-child-budget-"));
  try {
    vi.stubEnv("CODEX_HOME", cwd);
    writeFileSync(
      join(cwd, "hooks.json"),
      JSON.stringify({
        hooks: {
          SessionStart: [
            {
              hooks: [
                {
                  command: "aide-plugin hook session-start",
                  additionalContextLimit: 8000,
                },
              ],
            },
          ],
          SubagentStart: [
            {
              hooks: [
                {
                  command: "aide-plugin hook subagent-tracker",
                  additionalContextLimit: 100,
                },
              ],
            },
          ],
        },
      }),
    );
    const memories = { ...records, injectionTokenBudget: 0 };
    const child = prepareSubagentContext(memories, { host: "codex", cwd });
    expect(child.delivery.budgetBytes).toBe(300);
    expect(Buffer.byteLength(child.text)).toBeLessThanOrEqual(300);
    expect(child.text).toContain("decision_list(effective=true)");
    expect(
      formatSubagentContext(memories, { host: "claude-code", cwd }),
    ).toContain("Run tests.");
  } finally {
    rmSync(cwd, { recursive: true, force: true });
  }
});
