import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
  bytes,
  configuredContextBudget,
  contextByteLimit,
  joinContext,
} from "../core/context-budget.js";
import { ContextDelivery } from "../core/context-delivery.js";
import { HookDisclosure } from "../core/hook-disclosure.js";
import type { MemoryInjection } from "../core/types.js";

let root: string;
beforeEach(() => {
  root = mkdtempSync(join(tmpdir(), "aide-context-budget-"));
  vi.stubEnv("AIDE_MEMORY_INJECTION_TOKEN_BUDGET", undefined);
  vi.stubEnv("AIDE_CONTEXT_INJECTION_TOKEN_BUDGET", undefined);
  vi.stubEnv("CODEX_HOME", join(root, "codex-home"));
  mkdirSync(join(root, ".aide/state"), { recursive: true });
  mkdirSync(join(root, ".aide/config"));
});
afterEach(() => {
  vi.unstubAllEnvs();
  rmSync(root, { recursive: true, force: true });
});

function install(limit?: number, dir = "codex-home", handler = "session-start") {
  mkdirSync(join(root, dir), { recursive: true });
  writeFileSync(
    join(root, dir, "hooks.json"),
    JSON.stringify({
      hooks: {
        [handler === "session-start" ? "SessionStart" : "UserPromptSubmit"]: [
          {
            hooks: [
              {
                command: "another-plugin hook session-start",
                additionalContextLimit: 1,
              },
              {
                command: "bun '/project/src/cli/index.ts' hook " + handler,
                additionalContextLimit: limit,
              },
            ],
          },
        ],
      },
    }),
  );
}

it("uses the launching checkout's registration but shares delivery with the main store", () => {
  const metadata = join(root, ".git", "worktrees", "linked");
  const checkout = join(root, "linked");
  const cwd = join(checkout, "subdir");
  mkdirSync(metadata, { recursive: true });
  mkdirSync(cwd, { recursive: true });
  writeFileSync(join(checkout, ".git"), "gitdir: " + metadata);
  writeFileSync(join(metadata, "gitdir"), join(checkout, ".git"));
  vi.stubEnv("AIDE_PROJECT_ROOT", root);
  install(8000, ".codex");
  install(500, "linked/.codex");
  const disclosure = () => new HookDisclosure(root, "codex", "worktree", undefined, cwd);
  const context = rules("first", "long " + "x".repeat(1800));
  const start = disclosure().start(context);
  expect(start.limit).toBe(1500);
  expect(start.text).not.toContain("long ");
  start.acknowledge();
  expect(new HookDisclosure(root, "codex", "worktree").active).toBe(true);
  install(600, "linked/.codex", "skill-injector");
  const small = disclosure().prepare(context, "")!;
  expect(small.limit).toBe(1800);
  expect(small.text).not.toContain("long ");
  small.acknowledge();
  install(2000, "linked/.codex", "skill-injector");
  const retry = disclosure().prepare(context, "")!;
  expect(retry.text).toContain("long ");
  expect(retry.text).not.toContain("Decision: first");
});

function rules(...texts: string[]): MemoryInjection {
  return {
    brief: true,
    injectionTokenBudget: 8000,
    static: { global: [], project: [], decisions: texts },
    dynamic: { sessions: [] },
    sources: texts.map((content, index) => ({
      id: "topic-" + index,
      name: "name",
      scope: "project",
      kind: "decision",
      content,
    })),
  };
}

it("accounts for both the runtime setting and the installed Codex handler", () => {
  writeFileSync(
    join(root, ".aide/config/aide.json"),
    JSON.stringify({ memory: { injection_token_budget: 5200 } }),
  );
  expect(configuredContextBudget(root)).toBe(5200);
  vi.stubEnv("AIDE_MEMORY_INJECTION_TOKEN_BUDGET", "6300");
  expect(configuredContextBudget(root)).toBe(6300);
  expect(contextByteLimit(undefined, "codex", root)).toBe(2500 * 3);
  install();
  expect(contextByteLimit(8000, "codex", root)).toBe(2500 * 3);
  install(8000);
  expect(contextByteLimit(undefined, "codex", root)).toBe(6300 * 3);
  expect(contextByteLimit(0, "codex", root)).toBe(8000 * 3);
  expect(contextByteLimit(0, "opencode", root)).toBe(Infinity);
  install(1600, ".codex");
  expect(contextByteLimit(8000, "codex", root)).toBe(1600 * 3);
  expect(contextByteLimit(8000, "claude-code", root)).toBe(8000 * 3);
  expect(contextByteLimit(8000, "codex", root, "skill-injector")).toBe(
    2500 * 3,
  );
});

it("fits complete UTF-8 records at the exact boundary, including update wrappers", () => {
  const snapshot = rules("🚀".repeat(350));
  const d = new ContextDelivery();
  const exact = d.prepare(snapshot).text;
  const first = d.prepare(snapshot, "", bytes(exact) - 1);
  expect(first.text).toContain("decision_list");
  expect(first.text).not.toContain("🚀");
  expect(first.sources).toHaveLength(0);
  first.acknowledge();
  expect(d.snapshot().records).toEqual({});
  expect(d.prepare(snapshot, "", bytes(exact) - 1).text).toBe("");
  const second = d.prepare(snapshot, "", bytes(exact));
  expect(second.text).toBe(exact);
  second.acknowledge();
  expect(Object.keys(d.snapshot().records)).toEqual(second.delivery.recordIds);
});

it("retries only outstanding rules in the existing update format across processes", () => {
  install(800);
  const snapshot = rules(
    "first " + "x".repeat(1000),
    "second " + "y".repeat(1000),
  );
  const hook = () => new HookDisclosure(root, "codex", "sid");
  const start = hook().start(snapshot, "window", () => "orientation");
  const text = joinContext(start.prefix, start.text);
  expect(bytes(text)).toBeLessThanOrEqual(2400);
  expect(text).toContain("first ");
  expect(text).not.toContain("second ");
  expect(start.sources?.map((s) => s.id)).toEqual(["topic-0"]);
  expect(start.deferredCount).toBe(1);
  start.acknowledge();
  const retry = hook().prepare(snapshot, "")!;
  expect(retry.text).toContain("<aide-context-update>");
  expect(retry.text).toMatch(/Set \[[a-f0-9]+\] Decision: second/);
  expect(retry.text).not.toContain("first ");
  expect(retry.event().attrs).toMatchObject({
    content_boundary: "appended_text",
    injection_channel: "prompt",
    injection_reason: "decision-update",
    context_epoch: "window",
    record_count: "1",
    deferred_count: "0",
    delivery_outcome: "emitted",
    payload_bytes: String(bytes(retry.text)),
  });
  expect(retry.text).toContain("[" + retry.event().attrs?.record_ids + "]");
  expect(hook().prepare(snapshot, "")!.text).toBe(retry.text);
  retry.acknowledge();
  expect(hook().prepare(snapshot, "")!.text).toBe("");
});

it("can finish a deferred personal rule from a partial read without admitting a new version", () => {
  const d = new ContextDelivery();
  const initial = rules("project rule", "personal " + "x".repeat(1200));
  initial.sources![1].origin = "personal";
  initial.incompleteDecisionLayers = ["personal"];
  const first = d.prepare(initial, "", 1100);
  expect(first.text).toContain("project rule");
  expect(first.text).not.toContain("personal ");
  first.acknowledge();
  expect(Object.keys(d.snapshot().pending ?? {})).toHaveLength(1);
  const changed = structuredClone(initial);
  changed.static.decisions[1] = "different authority";
  expect(d.prepare(changed).text).toBe("");
  const retry = d.prepare(initial);
  expect(retry.text).toContain("personal ");
  retry.acknowledge();
  expect(d.snapshot().pending).toBeUndefined();
});

it("keeps omitted updates and removals pending without crediting the new revision", () => {
  const d = new ContextDelivery();
  d.prepare(rules("old", "withdrawn")).acknowledge();
  const before = d.snapshot().records;
  const changed = rules("new");
  const tiny = d.prepare(changed, "", 8);
  expect(tiny.text).toBe("");
  tiny.acknowledge();
  expect(d.snapshot().records).toEqual(before);
  const retry = d.prepare(changed);
  expect(retry.text).toContain("Remove [");
  expect(retry.text).toContain("Decision: new");
  retry.acknowledge();
  expect(d.prepare(changed).text).toBe("");
});

it("reserves prompt space for adjacent sections on restoration", () => {
  const context = rules("restored");
  context.injectionTokenBudget = 1000;
  const hook = new HookDisclosure(root, "antigravity", "sid");
  const result = hook.prepare(context, "", "x".repeat(2998))!;
  expect(result.text).toBe("");
  result.acknowledge();
  expect(hook.prepare(context, "")?.text).toContain("restored");
});

it("honours native plugin declarations and tighter inline registrations", () => {
  const plugin = join(root,"installed");
  vi.stubEnv("PLUGIN_ROOT",plugin);
  install(8000,"installed/hooks");
  expect(contextByteLimit(9000,"codex",root)).toBe(24000);
  mkdirSync(join(root,".codex"));
  writeFileSync(join(root,".codex/config.toml"),'[[hooks.SessionStart]]\n[[hooks.SessionStart.hooks]]\ncommand = "aide-plugin hook session-start"\nadditionalContextLimit = 1234\n');
  expect(contextByteLimit(9000,"codex",root)).toBe(3702);
});
