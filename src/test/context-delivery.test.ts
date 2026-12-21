import { describe, expect, it } from "vitest";
import { ContextDelivery, startupSnapshot } from "../core/context-delivery.js";
import type { MemoryInjection } from "../core/types.js";

function snapshot(rule: string, memory: string): MemoryInjection {
  return {
    static: { global: ["preference"], project: [memory], decisions: [rule] },
    dynamic: { sessions: ["prior session"] },
    sources: [
      { kind: "decision", scope: "project", id: "choice", name: "choice", content: rule },
      { kind: "memory", scope: "global", id: "pref", name: "pref", content: "preference" },
      { kind: "memory", scope: "project", id: "memory", name: "memory", content: memory },
    ],
  };
}

describe("ContextDelivery", () => {
  it("keeps live sources out of startup and retries unacknowledged changes", () => {
    const delivery = new ContextDelivery();
    const original = snapshot("old rule", "private memory");
    const startup = startupSnapshot(original);
    expect(startup.sources).toEqual([]);
    expect(startup.dynamic.sessions).toEqual(["prior session"]);
    const first = delivery.prepare(original);
    expect(first.text).toContain("private memory");
    expect(delivery.prepare(original).text).toBe(first.text);
    first.acknowledge();
    expect(delivery.prepare(original).text).toBe("");
    const changed = snapshot("new rule", "private memory");
    const update = delivery.prepare(changed);
    expect(update.text).toContain("new rule");
    expect(update.text).not.toContain("private memory");
    expect(update.sources.map(s => s.id)).toEqual(["choice"]);
    expect(delivery.prepare(changed).text).toBe(update.text);
    update.acknowledge();
    expect(delivery.prepare(changed).text).toBe("");
  });

  it("retains identity when precedence changes and removes only the revoked entry", () => {
    const delivery = new ContextDelivery();
    const current = snapshot("rule", "memory");
    const initial = delivery.prepare(current);
    initial.acknowledge();
    const id = initial.text.match(/Set (\[\w+\]) Decision: rule/)?.[1];
    expect(id).toBeDefined();
    current.static.overridingDecisions = current.static.decisions;
    current.static.decisions = [];
    const changed = delivery.prepare(current);
    expect(changed.text).toContain("Set " + id + " Overriding decision: rule");
    changed.acknowledge();
    current.static.overridingDecisions = [];
    const removed = delivery.prepare(current);
    expect(removed.text).toContain("Remove " + id);
    expect(removed.text).not.toContain("memory");
    expect(removed.sources.map(s => s.id)).toEqual(["choice"]);
  });
});
