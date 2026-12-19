import { expect, it } from "vitest";
import { estimateOutput } from "./TurnDetails";
import { parseReport } from "../../lib/sessionReport";

it("prices only an explicitly supplied hypothetical input rate", () => {
  expect(estimateOutput(1295, "")).toEqual({ tokens: 324, cost: undefined });
  expect(estimateOutput(1295, "1").cost).toBe(0.000324);
  expect(estimateOutput(1295, "-1").cost).toBeUndefined();
});
it("rejects malformed request and result fields in a local report", () => {
  const turn = {
    start: 1,
    end: null,
    usage: null,
    calls: 0,
    replies: 0,
    prompt: "",
    answer: "",
  };
  for (const extra of [
    { requests: [{ usage: [1, 2, 3, 4], cost: -1 }] },
    { results: [{ name: "read", bytes: -2 }] },
  ]) {
    expect(() =>
      parseReport(
        JSON.stringify({
          version: 1,
          project: "a",
          sessions: [{ host: "test", turns: [{ ...turn, ...extra }] }],
        }),
      ),
    ).toThrow();
  }
});
