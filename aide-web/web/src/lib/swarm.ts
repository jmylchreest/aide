import type { SwarmTaskUpdate as Task } from "./types";

export interface Integration {
  target: string;
  head: string;
  workers:
    | {
        agent: string;
        branch: string;
        commit: string;
        inclusion: "included" | "unconfirmed" | "unknown";
      }[]
    | null;
  check?: { commit: string; result: string; summary: string };
}

export const stages = ["DESIGN", "TEST", "DEV", "VERIFY", "DOCS"] as const;
export function describeTask(task: Task) {
  const match = /^\[([^\]]+)\]\[(DESIGN|TEST|DEV|VERIFY|DOCS)\]\s*(.+)$/i.exec(
    task.title,
  );
  return {
    ...task,
    story: match?.[1],
    stage: match?.[2].toUpperCase(),
    label: match?.[3] || task.title,
  };
}

export function groupTasks(tasks: Task[]) {
  const groups = new Map<string, ReturnType<typeof describeTask>[]>();
  for (const task of tasks) {
    const row = describeTask(task);
    // Story names are planning labels. Only a claim identifies a worker.
    const key = JSON.stringify([
      task.parent_session_id || "",
      row.story || "",
      row.story ? "" : task.claimed_by || "",
    ]);
    const group = groups.get(key) || [];
    group.push(row);
    groups.set(key, group);
  }
  return Array.from(groups, ([key, rows]) => {
    const owners = [
      ...new Set(rows.map((r) => r.claimed_by).filter((s): s is string => !!s)),
    ];
    const focus =
      rows.find((r) => r.status === "blocked") ||
      rows.find((r) => r.status === "claimed") ||
      rows.find((r) => r.status !== "done");
    const last = stages
      .slice()
      .reverse()
      .find((stage) => rows.some((r) => r.stage === stage));
    const complete =
      !focus &&
      (!last || stages.every((stage) => rows.some((r) => r.stage === stage)));
    const summary = focus
      ? focus.status + " · " + focus.label
      : complete || !last
        ? "Complete"
        : last[0] + last.slice(1).toLowerCase() + " done";
    return {
      summary,
      key,
      rows,
      owners,
      focus,
      name: rows[0].story || owners[0] || "Unassigned",
      done: rows.filter((r) => r.status === "done").length,
    };
  });
}
export function currentCheck(record: Integration) {
  const { head, check } = record;
  if (
    !head ||
    !check ||
    check.commit !== head ||
    !["passed", "failed"].includes(check.result)
  )
    return undefined;
  return check;
}
