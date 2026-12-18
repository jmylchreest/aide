import { expect, it } from "vitest";
import {
  turnPage,
  turnMatches,
  histogram,
  parseReport,
  totals,
  type Turn,
} from "./sessionReport";
const row: Turn = {
  start: 0,
  end: null,
  calls: 1,
  replies: 1,
  prompt: "",
  answer: "",
  usage: [100, 20, 3, 4],
};
it("counts measured turns without substituting zero usage", () => {
  expect(totals([row, { ...row, usage: null }, row])).toEqual({
    measured: 2,
    sum: [200, 40, 6, 8],
  });
});
it("places the final turn inside the last activity bin", () => {
  const { bins } = histogram([row, { ...row, start: 60 * 60 * 1000 }]);
  expect(bins[23].indices).toEqual([1]);
  expect(bins[0].indices).toEqual([0]);
});
it("rejects invalid counter data", () => {
  const report = {
    version: 1,
    project: "test",
    sessions: [{ host: "test", turns: [{ ...row, usage: [-1, 1, 2, 3] }] }],
  };
  expect(() => parseReport(JSON.stringify(report))).toThrow();
});
it("separates responses a few seconds apart", () => {
  const { bins, width } = histogram([row, { ...row, start: 3200 }]);
  expect(width).toBe(1000);
  expect(bins[3].indices).toEqual([1]);
});

it("keeps 600 turns addressable through bounded pages, search and the activity strip", () => {
  const turns = Array.from({ length: 600 }, (_, i) => ({
    ...row,
    start: i * 1000,
    key: "key" + i,
    prompt: "Request " + i,
    tools: i === 582 ? ["Read"] : [],
    answer: i === 582 ? "Found a marker" : "",
  }));
  const all = turnMatches(turns, "");
  expect(all).toHaveLength(600);
  const last = turnPage(all, 599);
  expect(last.visible).toHaveLength(24);
  expect(last.visible.at(-1)).toBe(599);
  expect(last.next).toBeUndefined();
  expect(last.previous).toBe(552);
  expect(turnPage(all, 0).next).toBe(24);
  expect(turnMatches(turns, "read MARKER")).toEqual([582]);
  expect(turnPage([582], 20).position).toBe(582);
  expect(turnPage([], 20).position).toBeUndefined();
  expect(histogram(turns).bins.at(-1)?.indices.at(-1)).toBe(599);
});
