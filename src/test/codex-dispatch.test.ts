import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { spawnSync } from "node:child_process";
import { mkdtempSync, rmSync, writeFileSync, mkdirSync } from "node:fs";
import { join, resolve } from "node:path";
import { tmpdir } from "node:os";
import { generateHooksJson } from "../cli/codex-config.js";

const cli = resolve("src/cli/index.ts");
let cwd: string;
beforeEach(() => {
  cwd = mkdtempSync(join(tmpdir(), "aide-codex-dispatch-"));
  mkdirSync(join(cwd, ".aide"));
  writeFileSync(join(cwd, "existing.ts"), "const old = 1;\n");
});
afterEach(() => rmSync(cwd, { recursive: true, force: true }));

function run(name: string, tool: string, command: string, extra: object = {}) {
  const event = name === "comment-checker" ? "PostToolUse" : "PreToolUse";
  const result = spawnSync("bun", [cli, "hook", name], {
    cwd,
    encoding: "utf8",
    timeout: 10000,
    env: {
      ...process.env,
      HOME: cwd,
      USERPROFILE: cwd,
      AIDE_CODE_WATCH: "1",
      AIDE_PLATFORM: "codex",
      AIDE_MCP_SYNC: "0",
    },
    input: JSON.stringify({
      hook_event_name: event,
      session_id: "dispatch",
      cwd,
      tool_name: tool,
      tool_input: { command },
      ...extra,
    }),
  });
  expect(result.status, result.error?.message ?? result.stderr).toBe(0);
  return JSON.parse(result.stdout);
}

const patch = [
  "*** Begin Patch",
  "*** Delete File: gone.ts",
  "*** Update File: original.ts",
  "*** Move to: moved.ts",
  "@@",
  "-// Set the old variable",
  "+// Set the variable",
  "@@",
  "+// Return the value",
  "*** Update File: untouched.ts",
  "@@",
  " // Set the variable",
  "-// Return the value",
  "+return 1;",
  "*** Add File: existing.ts",
  "+// Set the variable",
  "+// Return the value",
  "*** Add File: fresh.ts",
  "+const a = 2;",
  "*** End Patch",
].join("\r\n");

describe("Codex native hooks", () => {
  it("registers patch checks for the canonical name without depending on aliases", () => {
    const { hooks } = generateHooksJson("aide-plugin hook");
    for (const [event, name] of [
      ["PreToolUse", "write-guard"],
      ["PostToolUse", "comment-checker"],
    ]) {
      const matched = hooks[event].filter((g) =>
        new RegExp(g.matcher === "*" ? ".*" : g.matcher).test("apply_patch"),
      );
      expect(
        matched
          .flatMap((g) => g.hooks)
          .filter((h) => h.command.endsWith(" hook " + name)),
      ).toHaveLength(1);
    }
  });
  it("warns only about adds overwriting files, with guidance for Codex", () => {
    const { hookSpecificOutput: output } = run(
      "write-guard",
      "apply_patch",
      patch,
    );
    expect(output?.additionalContext).toContain(
      'File "existing.ts" already exists.',
    );
    expect(output.additionalContext).toContain("Update File");
    expect(output.additionalContext).not.toMatch(/fresh|gone|moved/);
    expect(
      run(
        "write-guard",
        "apply_patch",
        "*** Begin Patch\n*** Update File: existing.ts\n@@\n+x\n*** End Patch",
      ),
    ).toEqual({ continue: true });
  });
  it("checks additions across files and hunks, using move destinations and one response", () => {
    const { hookSpecificOutput: output } = run(
      "comment-checker",
      "apply_patch",
      patch,
    );
    expect(output?.additionalContext).toContain("moved.ts");
    expect(output.additionalContext).toContain("existing.ts");
    expect(
      output.additionalContext.match(/\[aide:comment-checker\]/g),
    ).toHaveLength(2);
    expect(output.additionalContext).not.toMatch(
      /gone|untouched|old variable|original|fresh/,
    );
  });
  it("ignores incomplete patches and failed operations", () => {
    expect(run("comment-checker", "apply_patch", patch.slice(0, -16))).toEqual({
      continue: true,
    });
    expect(
      run("comment-checker", "apply_patch", patch, {
        tool_response: { success: false },
      }),
    ).toEqual({ continue: true });
  });
  it("advises on unbounded Bash reads without changing enforcement or running commands", () => {
    writeFileSync(join(cwd, "big.ts"), "const abc = 0;\n".repeat(500));
    const result = run("pre-tool-enforcer", "Bash", "rtk proxy cat big.ts");
    expect(result.hookSpecificOutput?.additionalContext).toContain(
      "[aide:context]",
    );
    for (const command of [
      "head -10 big.ts",
      "cat big.ts && echo bad",
      "echo cat big.ts",
    ]) {
      expect(run("pre-tool-enforcer", "Bash", command)).toEqual({
        continue: true,
      });
    }
    expect(
      run("pre-tool-enforcer", "Bash", "cat big.ts", { agent_name: "explore" })
        .continue,
    ).toBe(false);
    expect(
      run("pre-tool-enforcer", "apply_patch", patch, { agent_name: "explore" })
        .continue,
    ).toBe(false);
  });
});
