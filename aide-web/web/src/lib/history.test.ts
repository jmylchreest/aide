import { expect, it } from "vitest";
import { historyPage } from "./history";
import { groupTasks } from "./swarm";
const entry = (id: string) => ({
  id,
  timestamp: "2026-12-18T12:00:00.000321Z",
  kind: "session",
  name: "model_usage",
});
it("retains IDs across overlapping inclusive history windows", () => {
  const next = historyPage(
    [entry("a"), entry("b")],
    [entry("b"), entry("c")],
    2,
  );
  expect(next.rows.map((e) => e.id)).toEqual(["a", "b", "c"]);
  expect(next.status).toBe("more");
  expect(historyPage(next.rows, [entry("b"), entry("c")], 2).status).toBe(
    "stalled",
  );
  expect(historyPage(next.rows, [entry("c")], 2).status).toBe("end");
});
it("does not declare a story complete between stages", () => {
  const tasks = ["DESIGN", "TEST", "DEV", "VERIFY", "DOCS"].map((stage, i) => ({
    id: String(i),
    status: "done",
    title: "[demo][" + stage + "] step",
  }));
  expect(groupTasks(tasks.slice(0, 1))[0].summary).toBe("Design done");
  expect(groupTasks(tasks)[0].summary).toBe("Complete");
});
