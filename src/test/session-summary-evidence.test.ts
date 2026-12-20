import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { expect, it } from "vitest";
import { buildSessionSummary } from "../core/session-summary-logic.js";
import {
  buildPartialContent,
  buildSummaryFromPartials,
  isSignificantToolUse,
} from "../core/partial-memory.js";

it("reports only confirmed writes from the supplied session transcript", () => {
  const dir = mkdtempSync(join(tmpdir(), "aide-summary-"));
  try {
    const transcript = (session: string, success: boolean) => {
      const path = join(dir, session);
      const entries = [
        {
          type: "user",
          content:
            "Investigate the session attribution regression and verify the available evidence.",
        },
        {
          type: "assistant",
          message: {
            content: [
              {
                type: "tool_use",
                id: "edit",
                name: "Edit",
                input: { file_path: session + ".ts" },
              },
            ],
          },
        },
        {
          type: "user",
          message: {
            content: [
              { type: "tool_result", tool_use_id: "edit", is_error: !success },
            ],
          },
        },
        {
          type: "assistant",
          message: {
            content: [
              {
                type: "tool_use",
                id: "pending",
                name: "Write",
                input: { file_path: "pending.ts" },
              },
            ],
          },
        },
      ];
      writeFileSync(path, entries.map((e) => JSON.stringify(e)).join("\n"));
      return buildSessionSummary(path);
    };
    expect(transcript("alice", true)).toContain("alice.ts");
    const other = transcript("bob", false);
    expect(other ?? "").not.toMatch(
      /Investigate|Files Modified|alice.ts|bob.ts|pending.ts/,
    );
    expect(
      buildPartialContent({
        toolName: "Bash",
        sessionId: "test",
        command: "deploy --password canary",
      }),
    ).not.toContain("canary");
    expect(buildSummaryFromPartials([])).toBeNull();
    expect(
      isSignificantToolUse({
        sessionId: "bob",
        toolName: "Write",
        success: false,
      }),
    ).toBe(false);
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
});
