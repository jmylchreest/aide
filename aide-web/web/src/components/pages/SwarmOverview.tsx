import { FilterBar } from "../shared/FilterBar";
import { matchFields } from "@/lib/review";
import { Inspector } from "../shared/Inspector";
import { useState, useEffect } from "react";
import { GitBranch, GitMerge, CircleCheck, AlertTriangle } from "lucide-react";
import { api } from "@/lib/api";
import {
  stages,
  groupTasks,
  currentCheck,
  type Integration,
} from "@/lib/swarm";
import type { SwarmTaskUpdate as Task } from "@/lib/types";

function useIntegration(project: string, session: string | null) {
  const [data, setData] = useState<Integration>();
  const [error, setError] = useState(false);
  useEffect(() => {
    if (session === null) return;
    const id = session;
    let stopped = false;
    let timer: number;
    async function refresh() {
      try {
        const record = await api.swarmIntegration(project, id);
        if (!stopped) {
          setData(record);
          setError(false);
        }
      } catch {
        if (!stopped) {
          setData(undefined);
          setError(true);
        }
      }
      if (!stopped) timer = window.setTimeout(refresh, 5000);
    }
    void refresh();
    return () => {
      stopped = true;
      window.clearTimeout(timer);
    };
  }, [project, session]);
  return { data, error };
}

function IntegrationPanel({ record }: { record: Integration }) {
  const check = currentCheck(record);
  const workers = record.workers || [];
  const height = workers.length * 68;
  return (
    <section aria-label="Integration" className="mt-6 font-sans">
      <h3 className="font-semibold mb-3">
        Integration into <code>{record.target}</code>
      </h3>
      <div className="flex flex-col md:flex-row items-stretch md:items-center">
        <div className="md:w-[46%] min-w-0">
          {workers.map((worker, i) => {
            const included = worker.inclusion === "included";
            return (
              <div
                key={worker.agent + i}
                className="h-[68px] flex items-center gap-2 min-w-0"
              >
                <GitBranch
                  size={17}
                  className={
                    included ? "text-aide-green" : "text-aide-text-muted"
                  }
                />
                <div className="min-w-0 flex-1">
                  <div className="truncate font-medium" title={worker.agent}>
                    {worker.agent}
                  </div>
                  <code
                    title={worker.branch + " · " + worker.commit}
                    className="text-aide-text-muted text-xs block break-all"
                  >
                    {worker.branch} · {worker.commit.slice(0, 8)}
                  </code>
                </div>
                <span
                  className={
                    included ? "text-aide-green" : "text-aide-text-muted"
                  }
                >
                  {included
                    ? "On " + record.target
                    : worker.inclusion === "unknown"
                      ? "Unknown"
                      : "Unconfirmed"}
                </span>
              </div>
            );
          })}
        </div>
        {workers.length > 0 && (
          <svg
            className="hidden md:block flex-1 min-w-0 mx-2"
            width="100%"
            height={height}
            viewBox={"0 0 180 " + height}
            preserveAspectRatio="none"
            aria-hidden="true"
          >
            {workers.map((w, i) => {
              const joined = w.inclusion === "included";
              const origin = i * 68 + 34;
              return (
                <path
                  key={w.agent + i + w.inclusion}
                  d={`M 0 ${origin} H 28 C 94 ${origin}, 86 ${height / 2}, 152 ${height / 2} H 180`}
                  fill="none"
                  stroke="currentColor"
                  strokeWidth={2}
                  vectorEffect="non-scaling-stroke"
                  className={
                    joined
                      ? "swarm-joined text-aide-green"
                      : "text-aide-text-dim"
                  }
                  strokeDasharray={joined ? undefined : "5 6"}
                />
              );
            })}
          </svg>
        )}
        <div
          className="md:w-[34%] rounded-lg border border-aide-border-light bg-aide-surface p-4"
          aria-live="polite"
        >
          <div className="flex gap-2 items-center flex-wrap">
            <GitMerge size={18} className="text-aide-accent" />
            <strong>{record.target}</strong>
            <code className="text-xs text-aide-text-muted">
              {record.head?.slice(0, 8) || "Target unavailable"}
            </code>
          </div>
          <div className="mt-2 text-sm">
            {check ? (
              <div
                className={
                  check.result === "passed"
                    ? "text-aide-green"
                    : "text-aide-red"
                }
              >
                {check.result === "passed" ? (
                  <CircleCheck className="inline" size={15} />
                ) : (
                  <AlertTriangle className="inline" size={15} />
                )}{" "}
                Reported checks {check.result}
                <p>{check.summary}</p>
              </div>
            ) : (
              <span className="text-aide-text-muted">
                {record.check
                  ? "Check does not match the current revision"
                  : "No integrated check reported"}
              </span>
            )}
          </div>
        </div>
      </div>
    </section>
  );
}

export function SwarmOverview({
  project,
  session,
  tasks,
  status,
}: {
  project: string;
  session: string | null;
  tasks: Task[];
  status: string;
}) {
  const { data, error } = useIntegration(project, session);
  const groups = groupTasks(tasks);
  const [selection, select] = useState<string>();
  const [query, search] = useState(""),
    [taskStatus, byStatus] = useState("");
  const selected = groups.find((g) => g.key === selection) ?? groups[0];
  const done = tasks.filter((t) => t.status === "done").length;
  return (
    <div className="font-sans break-words">
      <div className="flex gap-3 items-center flex-wrap mb-4">
        <h2 className="text-lg font-semibold">{session || "Project tasks"}</h2>
        <span className="text-aide-text-muted">
          {done} of {tasks.length} tasks done
        </span>
        <span
          className={
            status === "open"
              ? "ml-auto text-xs text-aide-green"
              : "ml-auto text-xs text-aide-yellow"
          }
        >
          {status === "open" ? "● Live" : status}
        </span>
      </div>
      {!groups.length && (
        <p className="py-6 text-aide-text-muted">
          {status === "open"
            ? "No tasks in this view yet."
            : "Waiting for task updates…"}
        </p>
      )}
      <div className="divide-y divide-aide-border mb-5">
        {groups.map(({ key, rows, name, owners, summary, done }) => (
          <button
            type="button"
            aria-pressed={key === selected.key}
            onClick={() => select(key)}
            key={key}
            className="grid gap-3 items-center text-left w-full py-2 px-2 lg:grid-cols-[1fr_2fr_1fr] aria-pressed:bg-aide-accent/10 hover:bg-aide-surface"
          >
            <span>
              <strong>{name}</strong> {done}/{rows.length}
              {owners.join(", ") !== name && (
                <small className="block">{owners.join(", ")}</small>
              )}
              {!session && rows[0].parent_session_id && (
                <small className="block">{rows[0].parent_session_id}</small>
              )}
            </span>
            {rows[0].stage ? (
              <div className="flex gap-1.5 ">
                {stages.map((stage) => {
                  const matches = rows.filter((r) => r.stage === stage);
                  const state = !matches.length
                    ? "absent"
                    : matches.some((r) => r.status === "blocked")
                      ? "blocked"
                      : matches.every((r) => r.status === "done")
                        ? "done"
                        : matches.some((r) => r.status === "claimed")
                          ? "active"
                          : "waiting";
                  const colour = {
                    absent: "text-aide-text-dim",
                    blocked: "text-aide-red",
                    done: "text-aide-green",
                    active: "text-aide-accent",
                    waiting: "text-aide-text-muted",
                  }[state];
                  return (
                    <div
                      key={stage}
                      data-stage={state}
                      className={"flex-1 min-w-0 text-xs " + colour}
                      title={stage + " · " + state}
                    >
                      <div
                        className={
                          "mb-1.5 rounded-full h-1 transition-colors motion-reduce:transition-none " +
                          (state === "absent" || state === "waiting"
                            ? "bg-aide-border"
                            : "bg-current")
                        }
                      />
                      {state === "done"
                        ? "✓ "
                        : state === "active"
                          ? "● "
                          : state === "blocked"
                            ? "! "
                            : ""}
                      {stage.slice(0, 1) + stage.slice(1).toLowerCase()}
                      <span className="sr-only"> {state}</span>
                    </div>
                  );
                })}
              </div>
            ) : (
              <span>Shared tasks</span>
            )}
            <span className="text-xs">{summary}</span>
          </button>
        ))}
      </div>
      {selected && (
        <>
          <FilterBar
            query={query}
            onQueryChange={search}
            placeholder="Search worker tasks, stages and results"
            dropdowns={[
              {
                value: taskStatus,
                onChange: byStatus,
                placeholder: "All statuses",
                options: [...new Set(tasks.map((t) => t.status))].map(
                  (value) => ({ value, label: value }),
                ),
              },
            ]}
          />
          <Inspector
            name="Worker tasks"
            preferredId={selected.focus?.id ?? selected.rows.at(-1)?.id}
            key={selected.key}
            items={selected.rows.filter(
              (r) =>
                (!taskStatus || r.status === taskStatus) &&
                matchFields(query, Object.values(r)),
            )}
            id={(r) => String(r.id)}
            label={(r) => (
              <>
                <strong>
                  {r.stage} {r.status}
                </strong>
                <span className="block">{r.label}</span>
              </>
            )}
            detail={(r) => (
              <>
                <h3 className="font-semibold">{r.label}</h3>
                <p>
                  {r.claimed_by || "Unassigned"} · {r.status}
                </p>
                {r.worktree && <code>{r.worktree}</code>}
                <p className="mt-2 whitespace-pre-wrap">
                  {r.result || "No result reported yet."}
                </p>
              </>
            )}
          />
        </>
      )}
      {error && (
        <p className="mt-4 flex gap-2 items-center">
          <AlertTriangle size={14} />
          Git evidence unavailable
        </p>
      )}
      {session === null && (
        <p className="mt-4 text-aide-text-muted">
          Select a swarm to see its integration status.
        </p>
      )}
      {data?.target ? (
        <IntegrationPanel record={data} />
      ) : (
        data && (
          <p className="mt-4 text-aide-text-muted">
            No integration record for{" "}
            {session ? "this swarm" : "this project view"}.
          </p>
        )
      )}
    </div>
  );
}
