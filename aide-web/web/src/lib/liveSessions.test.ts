import { expect, it } from "vitest";
import { sessionsFromEvents, accounting } from "./liveSessions";
const entry = (id: string, n: number, snapshot = false) => ({
  id,
  session_id: "s",
  timestamp: "2026-12-18T12:00:00Z",
  kind: "session",
  name: snapshot ? "usage_snapshot" : "model_usage",
  attrs: {
    usage_id: id,
    turn_id: "t",
    host: "opencode",
    usage_source: snapshot ? "opencode.session.v2" : "opencode.step_finish.v1",
    uncached_input_tokens: String(n),
    cache_read_input_tokens: "0",
    cache_write_input_tokens: "0",
    reported_output_tokens: "0",
    cost_usd: String(n / 1e6),
  },
});
it("uses the last snapshot once, de-duplicates steps, and reconciles by session", () => {
  const a = entry("a", 300);
  const [s] = sessionsFromEvents([
    entry("snap", 3295, true),
    a,
    a,
    entry("b", 2093),
    { ...entry("old", 120, true), timestamp: "2026-12-18T11:59:59Z" },
  ]);
  expect(s.turns).toHaveLength(1);
  expect(accounting(s)).toMatchObject({
    seen: 2393,
    total: 3295,
    gap: 902,
    cost: 0.003295,
  });
});
it("does not fabricate an adjustment for partial, stale or conflicting evidence", () => {
  const a = entry("a", 10);
  for (const events of [
    [a],
    [a, entry("s", 5, true)],
    [a, entry("a", 11), entry("s", 90, true)],
  ]) {
    const [s] = sessionsFromEvents(events);
    expect(accounting(s).gap).toBeUndefined();
  }
});
it("never counts a cumulative snapshot as an assistant reply", () => {
  expect(sessionsFromEvents([entry("snap", 50, true)])).toHaveLength(0);
});
it("keeps host identities separate and rejects delayed snapshots", () => {
  const a = entry("a", 10);
  const stale = { ...entry("s", 50, true), timestamp: "2026-12-18T11:59:58Z" };
  const codex = {
    ...a,
    attrs: {
      ...a.attrs,
      host: "codex",
      usage_source: "codex.token_usage_record.v1",
      output_tokens: "2",
      session_total_tokens: "12",
    },
  };
  const sessions = sessionsFromEvents([a, stale, codex]);
  expect(sessions.map((s) => accounting(s).gap)).toEqual([undefined, 0]);
});
it("retains cost differences at session level and leaves unlinked responses out of turns", () => {
  const a = entry("a", 528);
  a.attrs.turn_id = "";
  const [session] = sessionsFromEvents([a, entry("s", 660, true)]);
  expect(accounting(session).pricedGap).toBeCloseTo(0.000132, 8);
  expect(session.turns[0]).toMatchObject({ kind: "unlinked", cost: 0.000528 });
});

it("orders requests and keeps missing costs distinct from zero", () => {
  const earlier = entry("a", 0);
  earlier.timestamp = "2026-12-18T11:59:50Z";
  const later = entry("b", 20);
  Object.assign(later.attrs, {
    cost_usd: undefined,
    reasoning_effort: "high",
    reasoning_output_tokens: "5",
  });
  const [session] = sessionsFromEvents([later, earlier, later]);
  expect(session.turns[0].cost).toBeUndefined();
  expect(session.turns[0].requests).toMatchObject([
    { cost: 0 },
    { effort: "high", reasoning: 5, usage: [0, 20, 0, 0] },
  ]);
});
