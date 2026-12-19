import { it, expect } from "vitest";
import { groupTasks, currentCheck } from "./swarm";

it("keeps repeated stories separate by session and distinguishes owners from stories", () => {
  const task = {
    id: "t",
    title: "[parse][TEST] Check UTC",
    status: "claimed",
    parent_session_id: "one",
    claimed_by: "reader",
  };
  const groups = groupTasks([
    task,
    {
      ...task,
      id: "b",
      status: "blocked",
      title: "[parse][DEV] Need a decision",
    },
    { ...task, id: "c", parent_session_id: "two", status: "done" },
  ]);
  expect(groups).toHaveLength(2);
  expect(groups[0]).toMatchObject({
    name: "parse",
    owners: ["reader"],
    done: 0,
    focus: { label: "Need a decision" },
  });
  expect(groups[1].done).toBe(1);
  expect(groups[1].focus).toBeUndefined();
});
it("keeps ordinary task titles intact", () => {
  expect(
    groupTasks([{ id: "a", title: "[one] unstructured", status: "pending" }])[0]
      .focus?.label,
  ).toBe("[one] unstructured");
});
it("only surfaces reports tied to the current target", () => {
  const record = {
    target: "main",
    head: "abc",
    workers: [],
    check: { result: "failed", commit: "abc", summary: "UTC" },
  };
  expect(currentCheck(record)?.result).toBe("failed");
  expect(currentCheck({ ...record, head: "new" })).toBeUndefined();
  expect(currentCheck({ ...record, head: "" })).toBeUndefined();
});
