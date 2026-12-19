import { ToolFootprint } from "./TurnDetails";
import { useState } from "react";
import { Link } from "react-router-dom";
import { useObserveEvents } from "@/hooks/useObserveEvents";
import { activityFor, matchFields } from "@/lib/review";
import { Inspector } from "../shared/Inspector";
import { FilterBar } from "../shared/FilterBar";
import { formatTimestamp } from "@/lib/format";

export function SessionActivity({
  project,
  session,
  turn,
  follow,
}: {
  project: string;
  session: string;
  turn?: string;
  follow: boolean;
}) {
  const { events, error, loading } = useObserveEvents({
    project,
    filters: { session },
    initialLimit: 500,
    maxEvents: 1000,
    follow,
  });
  const [scope, choose] = useState(""),
    [kind, byKind] = useState(""),
    [query, search] = useState("");
  const all = activityFor(events, session);
  const linked = turn ? activityFor(events, session, turn) : [];
  const rows = (scope === "session" || !turn ? all : linked).filter(
    (e) =>
      (!kind || kind === e.kind) &&
      matchFields(query, [
        e.name,
        e.category,
        e.subtype,
        e.file_path,
        e.error,
        Object.values(e.attrs ?? {}),
      ]),
  );
  if (loading) return <p>Loading activity…</p>;
  if (error) return <p role="alert">Session activity unavailable</p>;
  return (
    <section className="mt-5">
      <div className="session-heading">
        <h3>Tools and injections</h3>
        <Link to={"../observe?session=" + encodeURIComponent(session)}>
          Observe session ↗
        </Link>
      </div>
      <FilterBar
        query={query}
        onQueryChange={search}
        placeholder="Search tools, files, sources and attributes"
        dropdowns={[
          ...(turn
            ? [
                {
                  value: scope,
                  onChange: choose,
                  placeholder: "Selected turn (" + linked.length + ")",
                  options: [
                    {
                      value: "session",
                      label: "Recent session (" + all.length + ")",
                    },
                  ],
                },
              ]
            : []),
          {
            value: kind,
            onChange: byKind,
            placeholder: "All events",
            options: [
              { value: "tool_call", label: "Tool calls" },
              { value: "injection", label: "Injections" },
            ],
          },
        ]}
      />
      {!scope && turn && !linked.length && all.length > 0 && (
        <button onClick={() => choose("session")}>
          No explicit links for this turn. Show {all.length} session events →
        </button>
      )}
      {!rows.length && <p>No matching activity in the loaded window.</p>}
      <Inspector
        name="Session activity"
        items={rows}
        id={(e) => e.id}
        label={(e) => (
          <>
            <b>{e.name || e.subtype}</b>
            <small>
              {formatTimestamp(e.timestamp)} ·{" "}
              {e.kind === "tool_call" ? "Tool" : "Injection"} ·{" "}
              {e.attrs?.turn_id
                ? e.attrs.turn_id === turn
                  ? "Selected turn"
                  : "Other turn"
                : "Unlinked"}
            </small>
          </>
        )}
        detail={(e) => (
          <>
            <h3>{e.name}</h3>
            {e.kind === "tool_call" &&
              /^\d+$/.test(e.attrs?.payload_bytes ?? "") &&
              Number.isSafeInteger(Number(e.attrs?.payload_bytes)) && (
                <ToolFootprint
                  results={[
                    { name: e.name, bytes: Number(e.attrs?.payload_bytes) },
                  ]}
                />
              )}
            <p>
              {[
                e.category,
                e.subtype,
                e.file_path,
                e.duration_ms != null ? e.duration_ms + " ms" : null,
                e.error,
              ]
                .filter(Boolean)
                .join(" · ")}
            </p>
            {(e.attrs?.command || e.attrs?.content_preview) && (
              <pre className="whitespace-pre-wrap mb-3">
                {e.attrs.command || e.attrs.content_preview}
              </pre>
            )}
            <dl className="grid grid-cols-2 gap-2 mb-3">
              {[
                "host",
                "raw_tool",
                "payload_bytes",
                "source_kind",
                "source_id",
                "observation_stage",
              ]
                .filter((k) => e.attrs?.[k])
                .map((k) => (
                  <div key={k}>
                    <dt>{k.replaceAll("_", " ")}</dt>
                    <dd>{e.attrs?.[k]}</dd>
                  </div>
                ))}
            </dl>
            {e.attrs && (
              <details key={e.id}>
                <summary className="cursor-pointer text-aide-accent">
                  All event attributes
                </summary>
                {Object.entries(e.attrs).map(([k, v]) => (
                  <div className="py-1" key={k}>
                    <small>{k}</small>
                    <div className="whitespace-pre-wrap">{v}</div>
                  </div>
                ))}
              </details>
            )}
          </>
        )}
      />
    </section>
  );
}
