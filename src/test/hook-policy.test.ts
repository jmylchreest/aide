import { describe, expect, it } from "vitest";
import { readFileSync } from "node:fs";
import { generateHooksJson } from "../cli/codex-config.js";
import { needsCodexHook } from "../cli/hook.js";
import { prepareHookInput } from "../lib/hook-utils.js";

describe("Codex hook routing", () => {
  it.each(["mcp__aide__decision_get", "Bash", "Read", "Grep", "WRITE", "Edit", "MultiEdit", "NotebookEdit", "mcp__other__write"])(
    "only starts handlers that can process %s",
    (tool) => {
      const { hooks } = generateHooksJson("aide-plugin hook");
      const groups = [...hooks.PreToolUse, ...hooks.PostToolUse];
      const names = (group: typeof groups[number]) =>
        group.hooks.map((hook) => hook.command.split(" ").at(-1)!);
      const started = groups.filter(({ matcher }) =>
        matcher === "*" || new RegExp(matcher).test(tool),
      ).flatMap(names);
      expect(started).toEqual(groups.flatMap(names).filter((name) => needsCodexHook(name, tool)));
      if (tool.startsWith("mcp__")) {
        expect(started).toEqual(["tool-tracker", "pre-tool-enforcer", "tool-observe", "post-tool-tracker"]);
      }
    },
  );

  it("keeps enforcement and tracking for shell commands", () => {
    const { toolName } = prepareHookInput('{"toolName":"Bash"}');
    const { hooks } = generateHooksJson("aide-plugin hook");
    const registered = [...hooks.PreToolUse, ...hooks.PostToolUse]
      .flatMap((group) => group.hooks)
      .map((hook) => hook.command.split(" ").at(-1)!);
    expect(registered).not.toContain("context-pruning");
    expect(needsCodexHook("context-pruning", toolName)).toBe(false);
    expect(registered.filter((name) => needsCodexHook(name, toolName))).toEqual([
      "tool-tracker",
      "pre-tool-enforcer",
      "tool-observe",
      "post-tool-tracker",
    ]);
  });

  it.each([
    ["write-guard", "Write"],
    ["context-guard", "Read"],
    ["search-enrichment", "Grep"],
    ["comment-checker", "Write"],
    ["comment-checker", "Edit"],
    ["comment-checker", "MultiEdit"],
    ["comment-checker", "NotebookEdit"],
  ])("dispatches %s for %s and preserves missing-name handling", (hook, tool) => {
    const { toolName } = prepareHookInput(
      JSON.stringify({ tool_name: tool.toUpperCase(), toolName: "Bash" }),
    );
    expect(needsCodexHook(hook, toolName)).toBe(true);
    expect(needsCodexHook(hook, undefined)).toBe(true);
  });
});

describe("host hook execution policy", () => {
  const claude = JSON.parse(
    readFileSync(
      new URL("../../.claude-plugin/plugin.json", import.meta.url),
      "utf8",
    ),
  );
  for (const [host, config] of [
    ["claude", claude],
    ["codex", generateHooksJson("aide-plugin hook")],
  ] as const) {
    it(`${host} keeps observation work in the background and control decisions synchronous`, () => {
      const hooks = Object.values(config.hooks).flatMap((groups: any) =>
        groups.flatMap((group: any) => group.hooks),
      );
      for (const name of [
        "tool-tracker",
        "tool-observe",
        "post-tool-tracker",
        "usage-catchup",
        "session-summary",
      ]) {
        const entries = hooks.filter((hook: any) =>
          hook.command.includes(name),
        );
        expect(entries.length).toBeGreaterThan(0);
        for (const entry of entries) expect(entry.async).toBe(true);
      }
      for (const name of [
        "skill-injector",
        "write-guard",
        "pre-tool-enforcer",
        "context-guard",
        "persistence",
        "subagent-tracker",
      ]) {
        const entries = hooks.filter((hook: any) =>
          hook.command.includes(name),
        );
        expect(entries.length).toBeGreaterThan(0);
        for (const entry of entries) expect(entry.async).not.toBe(true);
      }
    });
  }
});
