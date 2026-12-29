import { it, expect } from "vitest";
import {
  decisionBundle,
  readBundle,
  activityFor,
  matchFields,
  mergeSymbolHits,
  neighbors,
} from "./review";
const rule = {
  topic: "paths",
  decision: "Use relative paths",
  decided_by: "team",
  created_at: "yesterday",
  rationale: "portable",
  precedence: 110,
  references: ["docs"],
  _idx: 3,
};
it("round trips portable fields without local identifiers", () => {
  const [d] = readBundle(JSON.stringify(decisionBundle([rule])));
  expect(d.precedence).toBe(110);
  expect(d).not.toHaveProperty("_idx");
  expect(d).not.toHaveProperty("created_at");
});
it("preserves applicability and supersession across projects", () => {
  const context = {
    applicability: {
      kind: "context" as const,
      any_of: [{ paths: ["apps/admin/**"] }],
    },
    supersedes: ["base-paths"],
  };
  const bundle = decisionBundle([{ ...rule, context }]);
  expect(readBundle(JSON.stringify(bundle))[0].context).toEqual(context);
});
it("rejects duplicate topics or invalid metadata before writes", () => {
  for (const rows of [
    [rule, rule],
    [{ ...rule, context: { applies: "apps/admin/**" } }],
    [{ ...rule, references: [1] }],
    [{ ...rule, topic: " " }],
  ]) {
    expect(() =>
      readBundle(
        JSON.stringify({ format: "aide-decisions-v1", decisions: rows }),
      ),
    ).toThrow();
  }
});
it("keeps unlinked evidence and other sessions out of a turn", () => {
  const e = {
    kind: "tool_call",
    name: "Read",
    session_id: "s",
    id: "1",
    timestamp: "2026-01-01T00:00:00Z",
    attrs: { turn_id: "t" },
  };
  const list = [
    e,
    { ...e, id: "2", kind: "injection", attrs: {} },
    { ...e, id: "3", session_id: "x" },
  ];
  expect(activityFor(list, "s", "t").map((x) => x.id)).toEqual(["1"]);
  expect(activityFor(list, "s").map((x) => x.id)).toEqual(["1", "2"]);
});
it("searches independent fields including tags", () =>
  expect(matchFields("cache HELLO", ["Hello", ["cache"]])).toBe(true));
it("separates incoming and outgoing edges", () => {
  const edges = [
    { from: "a", to: "b" },
    { from: "b", to: "c" },
    { from: "a", to: "c" },
  ];
  expect(neighbors("b", edges)).toEqual({ incoming: ["a"], outgoing: ["c"] });
});

it("keeps the exact indexed symbol ahead of partial matches in the preview", () => {
  const exact = {
    name: "Orchard", file: "late.go", line: 5, kind: "function", language: "go", signature: "",
  };
  const partial = { ...exact, name: "OtherOrchard" };
  const other = { ...exact, file: "early.go" };
  expect(mergeSymbolHits([exact, other], [partial, { ...other }])).toEqual([
    exact, other, partial,
  ]);
});
