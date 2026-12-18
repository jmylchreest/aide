import { expect, it } from "vitest";
import { histogram, parseReport, totals, type Turn } from "./sessionReport";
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
