import { SessionActivity } from "./SessionActivity";
import { useMemo } from "react";
import { useParams } from "react-router-dom";
import { useObserveEvents } from "../../hooks/useObserveEvents";
import { sessionsFromEvents } from "../../lib/liveSessions";
import { SessionsPage } from "./SessionsPage";

export function ProjectSessionsPage() {
  const { project } = useParams<{ project: string }>();
  const { events, loading, error, liveTail, setLiveTail, streamStatus } =
    useObserveEvents({
      project,
      filters: { kind: "session" },
      initialLimit: 500,
      maxEvents: 1000,
    });
  const sessions = useMemo(() => sessionsFromEvents(events), [events]);
  return (
    <>
      <div className="sessions">
        <div className="session-heading">
          <small>
            {error
              ? "Could not load project events"
              : loading
                ? "Loading…"
                : events.length +
                  " recent session events · Older turns may be outside this window"}
          </small>
          <button
            aria-pressed={liveTail}
            onClick={() => setLiveTail(!liveTail)}
          >
            {liveTail ? "Pause · " + streamStatus : "Follow events"}
          </button>
        </div>
      </div>
      <SessionsPage
        key={project}
        activity={(session, turn) => (
          <SessionActivity
            key={session}
            session={session}
            turn={turn}
            project={project!}
            follow={liveTail}
          />
        )}
        recent={{ version: 1, project: project ?? "", sessions }}
      />
    </>
  );
}
