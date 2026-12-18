import { useParams, useSearchParams } from "react-router-dom";
import { LiveTailButton } from "../shared/LiveTailButton";
import { FilterBar } from "../shared/FilterBar";
import { Inspector } from "../shared/Inspector";
import { matchFields } from "@/lib/review";
import { TasksPage } from "./TasksPage";
import { StatePage } from "./StatePage";
import { SwarmOverview } from "./SwarmOverview";
import { useEffect, useMemo, useState } from "react";
import { api } from "@/lib/api";
import { useApi } from "@/hooks/use-api";
import {
  useWatchSwarmTasks,
  useWatchSwarmMessages,
  useWatchSwarmState,
} from "@/hooks/useSwarmStreams";
import { formatTimestamp } from "@/lib/format";
import type { SwarmAgentItem } from "@/lib/types";
import {
  Network,
  Pause,
  Play,
  Square,
  AlertTriangle,
  RefreshCw,
} from "lucide-react";

type Pane = "overview" | "tasks" | "messages" | "state";

const PANE_LABEL: Record<Pane, string> = {
  overview: "Overview",
  tasks: "Worker tasks",
  messages: "Messages",
  state: "Worker state",
};

export function SwarmPage() {
  const { project } = useParams<{ project: string }>();
  return project ? <ProjectSwarm key={project} project={project} /> : null;
}

function ProjectSwarm({ project }: { project: string }) {
  const [params, setParams] = useSearchParams();
  const pane =
    (Object.keys(PANE_LABEL) as Pane[]).find((k) => k === params.get("view")) ??
    "overview";
  const manage = (pane === "tasks" || pane === "state") && params.has("manage");
  const [live, setLive] = useState(true);
  function switchView(next: Pane, edit = false) {
    setParams(edit ? { view: next, manage: "1" } : { view: next });
    setLive(true);
  }
  // Selection is a single state: clicking a parent header selects the
  // whole swarm; clicking an agent narrows further. Either being empty
  // means "everything for this project".
  const [parentSession, setParentSession] = useState<string>("");
  const [selectedAgent, setSelectedAgent] = useState<string>("");
  const [includeStale, setIncludeStale] = useState(false);

  const {
    data: agents,
    loading,
    refresh: refreshAgents,
  } = useApi<SwarmAgentItem[]>(
    () =>
      project
        ? api.listSwarmAgents(project, undefined, includeStale)
        : Promise.resolve([]),
    [project, includeStale],
  );

  useEffect(() => {
    if (!live) return;
    const timer = window.setInterval(refreshAgents, 10000);
    return () => window.clearInterval(timer);
  }, [refreshAgents, live]);

  const solo = "(orchestrator / solo)";
  const sessionId = parentSession === solo ? "" : parentSession;
  const { tasks, status: tasksStatus } = useWatchSwarmTasks({
    enabled: live,
    project,
  });
  const { messages, status: messagesStatus } = useWatchSwarmMessages({
    project,
    parentSession: sessionId || undefined,
    agent: selectedAgent || undefined,
    enabled: live && !manage && pane === "messages",
  });
  const { entries: stateEntries, status: stateStatus } = useWatchSwarmState({
    project,
    agent: selectedAgent || undefined,
    enabled: live && !manage && pane === "state",
  });

  // Keep the project stream open so task-only workers stay discoverable.
  const visibleTasks = tasks.filter(
    (t) =>
      (!parentSession || (t.parent_session_id || solo) === parentSession) &&
      (!selectedAgent || t.claimed_by === selectedAgent),
  );
  const parents = new Set(visibleTasks.map((t) => t.parent_session_id || ""));
  const run = parentSession
    ? sessionId
    : parents.size > 1
      ? null
      : [...parents][0] || "";
  const controllable = agents?.some(
    (a) =>
      a.agent === selectedAgent && (a.parent_session || solo) === parentSession,
  );

  // Group agents by parent_session for the tree view. Chronological order
  // (newest startedAt first) inside each group; sessions ordered by their
  // most-recent agent. Server returns the same order, this re-sort is just
  // defensive.
  const tree = useMemo(() => {
    const byParent: Record<string, SwarmAgentItem[]> = Object.create(null);
    for (const a of agents ?? []) {
      const key = a.parent_session || solo;
      (byParent[key] ??= []).push(a);
    }
    for (const task of tasks) {
      const key = task.parent_session_id || solo;
      const group = (byParent[key] ??= []);
      if (task.claimed_by && !group.some((a) => a.agent === task.claimed_by))
        group.push({
          agent: task.claimed_by,
          parent_session: task.parent_session_id,
        });
    }
    for (const k of Object.keys(byParent)) {
      byParent[k].sort((a, b) => {
        const ta = a.started_at ? Date.parse(a.started_at) : 0;
        const tb = b.started_at ? Date.parse(b.started_at) : 0;
        if (ta !== tb) return tb - ta;
        return a.agent.localeCompare(b.agent);
      });
    }
    return byParent;
  }, [agents, tasks]);

  const sessions = useMemo(() => {
    const keys = Object.keys(tree);
    keys.sort((a, b) => {
      const newest = (k: string) =>
        tree[k].reduce(
          (max, x) =>
            Math.max(max, x.started_at ? Date.parse(x.started_at) : 0),
          0,
        );
      const ta = newest(a);
      const tb = newest(b);
      if (ta !== tb) return tb - ta;
      return a.localeCompare(b);
    });
    return keys;
  }, [tree]);

  const sendControl = async (
    action: "halt" | "pause" | "resume" | "deadline",
    agent: string,
    extras: { reason?: string; duration?: string } = {},
  ) => {
    if (!project || !agent) return;
    try {
      await api.agentControl(project, { agent, action, ...extras });
      refreshAgents();
    } catch (err) {
      // eslint-disable-next-line no-console
      console.error("agent control failed", err);
    }
  };

  return (
    <div className="flex flex-col lg:flex-row gap-6 h-full">
      <div className="w-full lg:w-[185px] shrink-0 lg:border-r border-aide-border lg:pr-4">
        <div className="flex flex-wrap gap-2 items-center justify-between mb-3">
          <h2 className="text-sm font-semibold flex items-center gap-2">
            <Network className="w-4 h-4" />
            Swarms
          </h2>

          <button
            className="control"
            aria-label="Refresh agents"
            onClick={refreshAgents}
            title="Refresh agent list"
          >
            <RefreshCw className="w-3.5 h-3.5" />
          </button>
        </div>
        <div className="mb-2 flex items-center justify-between text-xs">
          <button
            onClick={() => {
              setParentSession("");
              setSelectedAgent("");
            }}
            className={`px-2 py-0.5 rounded ${
              !parentSession && !selectedAgent
                ? "bg-aide-accent/10 text-aide-accent font-semibold"
                : "text-aide-text-muted hover:text-aide-text"
            }`}
          >
            All
          </button>
          <label className="flex items-center gap-1 text-aide-text-muted">
            <input
              type="checkbox"
              checked={includeStale}
              onChange={(e) => setIncludeStale(e.target.checked)}
              className="w-3 h-3"
            />
            stale
          </label>
        </div>
        {loading && !agents && (
          <p className="text-xs text-aide-text-muted">loading…</p>
        )}
        {!loading && sessions.length === 0 && (
          <p className="text-xs text-aide-text-muted">
            No registered agents. Task claims still appear in the overview.
          </p>
        )}
        <ul className="space-y-3 text-xs">
          {sessions.map((sid) => (
            <li key={sid}>
              <button
                className={`w-full text-left truncate px-1 py-0.5 rounded ${
                  parentSession === sid && !selectedAgent
                    ? "bg-aide-accent/10 text-aide-accent font-semibold"
                    : "text-aide-text-muted hover:text-aide-text"
                }`}
                title={sid}
                onClick={() => {
                  setParentSession(sid);
                  setSelectedAgent("");
                }}
              >
                {sid.length > 24 ? `${sid.slice(0, 8)}…${sid.slice(-8)}` : sid}
                <span className="ml-1 opacity-60">({tree[sid].length})</span>
              </button>
              <ul className="ml-3 mt-1 space-y-1">
                {tree[sid].map((a) => (
                  <li key={a.agent}>
                    <button
                      className={`w-full text-left flex items-center justify-between px-2 py-1 rounded cursor-pointer ${
                        parentSession === sid && selectedAgent === a.agent
                          ? "bg-aide-accent/10 text-aide-accent"
                          : "hover:bg-aide-bg-elevated"
                      }`}
                      onClick={() => {
                        setSelectedAgent(a.agent);
                        setParentSession(sid);
                      }}
                    >
                      <span className="truncate flex-1" title={a.agent}>
                        {a.agent.length > 16
                          ? `${a.agent.slice(0, 8)}…${a.agent.slice(-4)}`
                          : a.agent}
                      </span>
                      <span className="flex items-center gap-1">
                        {a.halt && (
                          <span title={a.halt_reason || "halted"}>
                            <AlertTriangle className="w-3 h-3 text-red-400" />
                          </span>
                        )}
                        {a.paused && (
                          <span title="paused">
                            <Pause className="w-3 h-3 text-amber-400" />
                          </span>
                        )}
                        {a.status === "running" && !a.halt && !a.paused && (
                          <span className="w-2 h-2 rounded-full bg-emerald-400" />
                        )}
                      </span>
                    </button>
                  </li>
                ))}
              </ul>
            </li>
          ))}
        </ul>
      </div>

      <div className="w-full flex-1 min-w-0">
        <div className="flex flex-wrap gap-2 items-center justify-between mb-3">
          <div className="view-switch" role="group" aria-label="Swarm views">
            {(Object.keys(PANE_LABEL) as Pane[]).map((p) => (
              <button
                key={p}
                onClick={() => switchView(p)}
                aria-pressed={pane === p}
              >
                {PANE_LABEL[p]}
              </button>
            ))}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            {(pane === "tasks" || pane === "state") && (
              <button
                className="control"
                onClick={() => switchView(pane, !manage)}
              >
                {manage ? "Back to workers" : "Manage project " + pane}
              </button>
            )}
            {!manage && (
              <LiveTailButton
                active={live}
                onToggle={() => setLive((v) => !v)}
                status={
                  pane === "state"
                    ? stateStatus
                    : pane === "messages"
                      ? messagesStatus
                      : tasksStatus
                }
              />
            )}
          </div>
          {selectedAgent && controllable && (
            <div className="flex items-center gap-1 text-xs">
              <span className="text-aide-text-muted mr-2">
                {selectedAgent.slice(0, 8)}…
              </span>
              <button
                onClick={() =>
                  sendControl("halt", selectedAgent, {
                    reason: "halted from dashboard",
                  })
                }
                className="flex items-center gap-1 px-2 py-1 rounded bg-red-500/10 text-red-400 hover:bg-red-500/20"
              >
                <Square className="w-3 h-3" /> Halt
              </button>
              <button
                onClick={() => sendControl("pause", selectedAgent)}
                className="flex items-center gap-1 px-2 py-1 rounded bg-amber-500/10 text-amber-400 hover:bg-amber-500/20"
              >
                <Pause className="w-3 h-3" /> Pause
              </button>
              <button
                onClick={() => sendControl("resume", selectedAgent)}
                className="flex items-center gap-1 px-2 py-1 rounded bg-emerald-500/10 text-emerald-400 hover:bg-emerald-500/20"
              >
                <Play className="w-3 h-3" /> Resume
              </button>
            </div>
          )}
        </div>

        {(selectedAgent || parentSession) && (
          <div className="mb-2 text-xs text-aide-text-muted">
            Filter:{" "}
            {selectedAgent ? (
              <>
                agent <code>{selectedAgent.slice(0, 12)}…</code>
              </>
            ) : parentSession ? (
              <>
                swarm <code>{parentSession.slice(0, 12)}…</code>
              </>
            ) : (
              <>all (no filter)</>
            )}
          </div>
        )}

        {pane === "overview" && project && (
          <SwarmOverview
            key={JSON.stringify([project, run])}
            project={project}
            session={run}
            tasks={visibleTasks}
            live={live}
            status={tasksStatus}
          />
        )}
        {manage ? (
          pane === "tasks" ? (
            <TasksPage />
          ) : (
            <StatePage />
          )
        ) : (
          pane !== "overview" && (
            <WorkerRecords
              key={JSON.stringify([pane, parentSession, selectedAgent])}
              pane={pane}
              rows={
                pane === "tasks"
                  ? visibleTasks.map((t) => ({
                      id: t.id,
                      title: t.title,
                      group: t.status,
                      meta: t.claimed_by || "Unassigned",
                      content: t.result || "No result reported yet.",
                      extra: t.worktree,
                      time: t.completed_at || t.claimed_at || t.created_at,
                    }))
                  : pane === "messages"
                    ? messages.map((m) => ({
                        id: String(m.id),
                        title: m.from + " → " + (m.to || "Everyone"),
                        group: m.type || "Message",
                        meta: m.content,
                        content: m.content,
                        extra: m.priority,
                        time: m.created_at,
                      }))
                    : stateEntries.map((e) => ({
                        id: e.key,
                        title: e.key.split(":").pop() || e.key,
                        group:
                          e.agent ||
                          (e.key.startsWith("agent:")
                            ? e.key.split(":")[1]
                            : "Project"),
                        meta: e.value || "—",
                        content: e.value || "—",
                        extra: e.key,
                        time: e.updated_at,
                      }))
              }
            />
          )
        )}
      </div>
    </div>
  );
}
interface WorkerRecord {
  id: string;
  title: string;
  group: string;
  meta: string;
  content: string;
  extra?: string;
  time?: string;
}
function WorkerRecords({ rows, pane }: { rows: WorkerRecord[]; pane: Pane }) {
  const name = PANE_LABEL[pane];
  const [query, search] = useState("");
  const [group, filter] = useState("");
  const visible = rows.filter(
    (row) =>
      (!group || row.group === group) && matchFields(query, Object.values(row)),
  );
  return (
    <>
      <FilterBar
        query={query}
        onQueryChange={search}
        placeholder={"Search " + name.toLowerCase()}
        dropdowns={[
          {
            placeholder:
              pane === "tasks"
                ? "All statuses"
                : pane === "messages"
                  ? "All types"
                  : "All agents",
            value: group,
            onChange: filter,
            options: [...new Set(rows.map((r) => r.group))].map((value) => ({
              value,
              label: value,
            })),
          },
        ]}
      />
      {!visible.length && (
        <p className="text-aide-text-muted">No matching records.</p>
      )}
      <Inspector
        name={name}
        items={visible}
        id={(r) => r.id}
        label={(r) => (
          <>
            <b>{r.title}</b>
            <small>
              {r.group} · {r.meta}
            </small>
          </>
        )}
        detail={(r) => (
          <div className="space-y-2">
            <h3>{r.title}</h3>
            <small>
              {r.group} {r.time && " · " + formatTimestamp(r.time)}
            </small>
            {pane === "tasks" && <p>{r.meta}</p>}
            <p className="whitespace-pre-wrap">{r.content}</p>
            {r.extra && <small>{r.extra}</small>}
          </div>
        )}
      />
    </>
  );
}
