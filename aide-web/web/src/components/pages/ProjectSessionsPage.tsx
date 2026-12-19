import { LiveTailButton } from "../shared/LiveTailButton";
import { SessionActivity } from "./SessionActivity";
import { historyPage } from "../../lib/history";
import { api } from "../../lib/api";
import { useState, useMemo } from "react";
import { useParams } from "react-router-dom";
import { useObserveEvents } from "../../hooks/useObserveEvents";
import { sessionsFromEvents } from "../../lib/liveSessions";
import { SessionsPage } from "./SessionsPage";

export function ProjectSessionsPage() {
  const { project } = useParams<{ project: string }>();
  return project ? <ProjectHistory key={project} project={project} /> : null;
}
function ProjectHistory({ project }: { project: string }) {
  const [history, setHistory] = useState<ReturnType<typeof historyPage>>();
  const [pending, request] = useState(false);
  const [failed, mark] = useState(false);
  const { events, loading, error, liveTail, setLiveTail, streamStatus } =
    useObserveEvents({
      project,
      filters: { kind: "session" },
      initialLimit: 500,
      maxEvents: 1000,
    });
  const rows = history?.rows ?? events;
  async function older() {
    const until = rows.at(-1)?.timestamp;
    if (!until || pending || liveTail) return;
    request(true);
    mark(false);
    try {
      const page = await api.listObserveEvents(project, {
        kind: "session",
        limit: 500,
        until,
      });
      setHistory(historyPage(rows, page, 500));
    } catch {
      mark(true);
    } finally {
      request(false);
    }
  }
  const sessions = useMemo(() => sessionsFromEvents(rows), [rows]);
  return (
    <>
      <div className="sessions">
        <div className="session-heading">
          <small>
            {error
              ? "Could not load project events"
              : loading
                ? "Loading…"
                : rows.length +
                  " session events" +
                  (history?.status === "stalled"
                    ? " · Cannot page past this timestamp"
                    : history?.status === "end"
                      ? " · End of available history"
                      : rows.length >= 500
                        ? " · Earlier turns may be outside this window"
                        : "")}
          </small>
          {!liveTail &&
            rows.length >= 500 &&
            (!history || history.status === "more") && (
              <button disabled={pending} onClick={older}>
                {pending
                  ? "Loading…"
                  : failed
                    ? "Retry older events"
                    : "Load older events"}
              </button>
            )}
          {history ? (
            <button
              onClick={() => {
                setHistory(undefined);
                mark(false);
              }}
            >
              Back to recent events
            </button>
          ) : (
            <LiveTailButton
              active={liveTail}
              disabled={pending}
              status={streamStatus}
              onToggle={() => setLiveTail(!liveTail)}
            />
          )}
        </div>
      </div>
      <SessionsPage
        key={project}
        activity={(session, turn) => (
          <SessionActivity
            key={session}
            session={session}
            turn={turn}
            project={project}
            follow={liveTail}
          />
        )}
        recent={{ version: 1, project: project ?? "", sessions }}
      />
    </>
  );
}
