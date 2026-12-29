import { expect, it } from "vitest";
import { ContextDelivery } from "../core/context-delivery.js";
import { HookDisclosure } from "../core/hook-disclosure.js";
import {
  mkdirSync,
  mkdtempSync,
  readFileSync,
  readdirSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { join } from "node:path";
import { tmpdir } from "node:os";
import type { MemoryInjection } from "../core/types.js";

function snapshot(revision = "v1"): MemoryInjection {
  return {
    brief: true,
    static: {
      global: [],
      project: ["past example"],
      decisions: ["**runtime-paths**: Use portable paths."],
    },
    dynamic: { sessions: [] },
    sources: [
      {
        kind: "decision",
        scope: "project",
        id: "runtime-paths",
        name: "paths",
        content: "Use portable paths.",
        revision,
      },
      {
        kind: "memory",
        scope: "project",
        id: "private-id",
        name: "example",
        content: "past example",
      },
    ],
  };
}

it.each(["codex", "claude-code", "antigravity"])(
  "isolates %s hook state and restores rules on the first successful prompt after compaction",
  (host) => {
    const root = mkdtempSync(join(tmpdir(), "pd-"));
    try {
      const stateDir = join(root, ".aide", "state");
      mkdirSync(stateDir, { recursive: true });
      const hook = () => new HookDisclosure(root, host, "session");
      const start = hook().start(snapshot(), "first");
      expect(start.welcome.static.decisions).toEqual([]);
      expect(start.text).toContain("portable paths");
      expect(hook().active).toBe(false);
      start.acknowledge();
      expect(hook().active).toBe(true);
      expect(new HookDisclosure(root, host, "session", "child").active).toBe(
        false,
      );
      expect(new HookDisclosure(root, host, "session2").active).toBe(false);
      expect(new HookDisclosure(root, "other", "session").active).toBe(false);
      expect(hook().prepare(snapshot(), "runtime-paths")?.text).toBe("");
      const slow = hook().prepare(snapshot(), "early prompt");
      hook().reset("second");
      slow?.acknowledge();
      expect(hook().prepare(null, "read failed")).toBeUndefined();
      const restore = hook().prepare(snapshot(), "");
      expect(restore?.epoch).toBe("second");
      expect(restore?.text).toContain("decision_get");
      expect(restore?.text).toContain("portable paths");
      expect(restore?.text).not.toContain("past example");
      expect(hook().prepare(snapshot(), "")?.text).toBe(restore?.text);
      restore?.acknowledge();
      expect(hook().prepare(snapshot(), "")?.text).toBe("");
      const file = join(stateDir, readdirSync(stateDir)[0]);
      expect(readFileSync(file, "utf8")).not.toMatch(
        /early prompt|runtime-paths|private-id|portable paths/,
      );
      writeFileSync(file, "malformed");
      const recovered = hook().prepare(snapshot(), "");
      expect(recovered?.reason).toBe("decision-restore");
      recovered?.acknowledge();
      expect(hook().active).toBe(true);
      hook()
        .start({ ...snapshot(), brief: false })
        .acknowledge();
      expect(hook().active).toBe(false);
    } finally {
      rmSync(root, { recursive: true, force: true });
    }
  },
);

it("retains existing authority across a failed parent read or unavailable project store", () => {
  const delivery = new ContextDelivery();
  const parent = snapshot();
  parent.sources![0].origin = "parent";
  delivery.prepare(parent).acknowledge();
  const replacement = snapshot("replaced");
  replacement.sources![0].origin = "peer";
  replacement.incompleteDecisionLayers = ["parent"];
  expect(delivery.prepare(replacement).text).toBe("");
  replacement.incompleteDecisionLayers = [];
  replacement.decisionsUnavailable = true;
  expect(delivery.prepare(replacement).text).toBe("");
  replacement.decisionsUnavailable = false;
  expect(delivery.prepare(replacement).text).toContain("portable paths");
});

it.each(["parent", "peer"] as const)("keeps %s authority when a partial read returns a personal default", (origin) => {
  const previous = snapshot();
  previous.sources![0].origin = origin;
  const first = new ContextDelivery();
  first.prepare(previous).acknowledge();
  const delivery = new ContextDelivery(JSON.parse(JSON.stringify(first.snapshot())));
  const fallback = snapshot("personal-v1");
  Object.assign(fallback.sources![0], { origin: "personal", scope: "global" });
  fallback.static.decisions = ["**runtime-paths**: Personal default."];
  fallback.incompleteDecisionLayers = [origin];
  const partial = delivery.prepare(fallback);
  expect(partial.text).toBe("");
  partial.acknowledge();
  expect(delivery.snapshot().records).toEqual(first.snapshot().records);
  fallback.incompleteDecisionLayers = [];
  const confirmed = delivery.prepare(fallback);
  expect(confirmed.text).toContain("Remove [");
  expect(confirmed.text).toContain("Personal default.");
});

it("preserves a combined assessment through a personal outage without delaying project edits", () => {
  const mixed = snapshot("combined-v1");
  Object.assign(mixed.sources![0], { origin: "local", projectRevision: "project-v1" });
  mixed.static.decisions = ["Local paths under src. Personal default elsewhere."];
  const initial = new ContextDelivery();
  initial.prepare(mixed).acknowledge();
  const delivery = new ContextDelivery(JSON.parse(JSON.stringify(initial.snapshot())));
  const local = snapshot("project-v1");
  local.sources![0].origin = "local";
  local.incompleteDecisionLayers = ["personal"];
  const partial = delivery.prepare(local);
  expect(partial.text).toBe("");
  partial.acknowledge();
  const older = structuredClone(mixed);
  older.sources![0].revision = "combined-v0";
  older.incompleteDecisionLayers = ["personal"];
  expect(delivery.prepare(older).text).toBe("");
  expect(delivery.prepare(mixed).text).toBe("");
  const changed = structuredClone(local);
  changed.sources![0].revision = "project-v2";
  changed.static.decisions = ["Updated project rule"];
  expect(delivery.prepare(changed).text).toContain("Updated project rule");
  local.incompleteDecisionLayers = [];
  expect(delivery.prepare(local).text).toContain("Use portable paths.");
});

it("persists fingerprints and depth only after emission, and invalidates expanded details", () => {
  const d = new ContextDelivery();
  const first = d.prepare(snapshot());
  expect(d.snapshot().turn).toBe(0);
  first.acknowledge();
  expect(d.noteLookup({ kind: "decision", id: "runtime-paths" })).toBe(true);
  expect(d.noteLookup({ kind: "memory", id: "private-id" })).toBe(true);
  const saved = JSON.stringify(d.snapshot());
  expect(saved).not.toMatch(/portable|example|private-id|runtime-paths/);
  const restored = new ContextDelivery(JSON.parse(saved));
  expect(
    Object.values(restored.snapshot().records).map((r) => r.depth),
  ).toEqual(["full", "full"]);
  const changed = restored.prepare(snapshot("v2"));
  expect(changed.text).toContain("Use portable paths.");
  expect(changed.text).not.toContain("past example");
  changed.acknowledge();
  expect(
    Object.values(restored.snapshot().records).map((r) => r.depth),
  ).toEqual(["rule", "full"]);
});

it("reminds only after a relevant return, never on a timer, and suppresses continued matches", () => {
  const d = new ContextDelivery();
  const step = (prompt: string) => {
    const result = d.prepare(snapshot(), prompt);
    result.acknowledge();
    return result.text;
  };
  step("");
  for (let i = 0; i < 12; i++) expect(step("other work")).toBe("");
  const reminder = step("explain runtime-paths");
  expect(reminder).toContain("runtime-paths");
  expect(reminder).not.toContain("past example");
  for (let i = 0; i < 12; i++) expect(step("runtime-paths")).toBe("");
  for (let i = 0; i < 12; i++) expect(step("other work")).toBe("");
  d.noteLookup({ kind: "decision", id: "runtime-paths" });
  expect(step("runtime-paths")).toBe("");
});

it("leaves unqueried memory previews and temporarily unavailable decisions in context", () => {
  const d = new ContextDelivery();
  d.prepare(snapshot()).acknowledge();
  const partial = snapshot();
  partial.static.project = [];
  partial.decisionsOnly = true;
  partial.static.decisions = [];
  partial.decisionsUnavailable = true;
  const noData = d.prepare(partial);
  expect(noData.text).toBe("");
  noData.acknowledge();
  expect(d.prepare(snapshot()).text).toBe("");
  partial.decisionsUnavailable = false;
  const removed = d.prepare(partial);
  expect(removed.text).toContain("Remove");
  expect(removed.text).not.toContain("memory");
  expect(removed.text.match(/Remove/g)).toHaveLength(1);
});
