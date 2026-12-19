import { useSearchParams } from "react-router-dom";
import { Inspector } from "../shared/Inspector";
import { useState, useMemo } from "react";
import { useParams } from "react-router-dom";
import { FilterBar } from "../shared/FilterBar";
import { LiveTailButton } from "../shared/LiveTailButton";
import { SessionFilterInput } from "../shared/SessionFilterInput";
import { useObserveEvents } from "@/hooks/useObserveEvents";
import { formatTimestamp } from "@/lib/format";

import { PathLabel } from "../shared/PathLabel";
import { ModelUsageEventGroup } from "../shared/ModelUsageEventGroup";
import { groupObserveEvents } from "@/lib/observe-groups";

const KIND_OPTIONS = [
  { value: "tool_call", label: "tool_call" },
  { value: "injection", label: "injection" },
  { value: "hook", label: "hook" },
  { value: "span", label: "span" },
  { value: "session", label: "session" },
];

const CATEGORY_OPTIONS = [
  { value: "modify", label: "modify" },
  { value: "execute", label: "execute" },
  { value: "search", label: "search" },
  { value: "consume", label: "consume" },
  { value: "inject", label: "inject" },
  { value: "coordinate", label: "coordinate" },
  { value: "navigate", label: "navigate" },
];

const KIND_COLOURS: Record<string, string> = {
  tool_call: "bg-aide-accent/10 text-aide-accent",
  injection: "bg-emerald-500/10 text-emerald-400",
  hook: "bg-violet-500/10 text-violet-400",
  span: "bg-amber-500/10 text-amber-400",
  session: "bg-sky-500/10 text-sky-400",
};

interface ObservePageProps {
  /** When set, locks the Kind filter and hides the Kind dropdown. */
  fixedKind?: string;
  /** Heading override; defaults to "Observe". */
  title?: string;
}

export function ObservePage({ fixedKind, title }: ObservePageProps = {}) {
  const { project } = useParams<{ project: string }>();

  const [kindFilter, setKindFilter] = useState(fixedKind ?? "");
  const [categoryFilter, setCategoryFilter] = useState("");
  const [params] = useSearchParams();
  const [sessionFilter, setSessionFilter] = useState(
    params.get("session") ?? "",
  );
  const [textQuery, setTextQuery] = useState("");

  const {
    events: combined,
    loading,
    error,
    streamStatus,
    liveTail,
    setLiveTail,
  } = useObserveEvents({
    project,
    filters: {
      kind: kindFilter,
      category: categoryFilter,
      session: sessionFilter,
    },
    maxEvents: 1000,
  });

  const filtered = useMemo(() => {
    if (!textQuery) return combined;
    const q = textQuery.toLowerCase();
    return combined.filter((e) => {
      const haystack = [
        e.name,
        e.file_path,
        e.session_id,
        e.subtype,
        e.error,
        e.attrs
          ? Object.entries(e.attrs)
              .map(([k, v]) => `${k}=${v}`)
              .join(" ")
          : "",
      ]
        .filter(Boolean)
        .join(" ")
        .toLowerCase();
      return haystack.includes(q);
    });
  }, [combined, textQuery]);

  const rows = useMemo(() => groupObserveEvents(filtered), [filtered]);

  const dropdowns = useMemo(() => {
    const list = [
      {
        value: categoryFilter,
        onChange: setCategoryFilter,
        options: CATEGORY_OPTIONS,
        placeholder: "All categories",
      },
    ];
    if (!fixedKind) {
      list.unshift({
        value: kindFilter,
        onChange: setKindFilter,
        options: KIND_OPTIONS,
        placeholder: "All kinds",
      });
    }
    return list;
  }, [kindFilter, categoryFilter, fixedKind]);

  return (
    <div>
      <h2 className="text-base font-semibold pb-1.5 border-b border-aide-border mb-3 flex items-center justify-between">
        <span>{title ?? "Observe"}</span>
        <span className="text-[0.65rem] font-normal text-aide-text-dim">
          {filtered.length} loaded events · {rows.length}{" "}
          {rows.length === 1 ? "row" : "rows"}
          {liveTail && <span className="ml-2">· stream: {streamStatus}</span>}
        </span>
      </h2>

      <FilterBar
        query={textQuery}
        onQueryChange={setTextQuery}
        placeholder="Filter by name, file, session, attrs..."
        dropdowns={dropdowns}
        right={
          <>
            <SessionFilterInput
              value={sessionFilter}
              onChange={setSessionFilter}
            />
            <LiveTailButton
              active={liveTail}
              onToggle={() => setLiveTail((v) => !v)}
              status={streamStatus}
            />
          </>
        }
      />

      {loading && <p className="text-aide-text-dim text-sm">Loading...</p>}
      {error && <p className="text-aide-red text-sm">{error}</p>}

      {!loading && filtered.length > 0 && (
        <Inspector
          name="Events"
          items={rows}
          id={(row) => row.id}
          label={(row) => {
            const ev = row.events[0];
            return (
              <>
                <span className="block truncate">
                  {ev.name || ev.kind}{" "}
                  {row.type === "usage" && " × " + row.events.length}
                </span>
                <small>
                  <span className={KIND_COLOURS[ev.kind]}>{ev.kind}</span>{" "}
                  {formatTimestamp(ev.timestamp)}{" "}
                  {ev.tokens ? ev.tokens + "t" : ""}
                </small>
              </>
            );
          }}
          detail={(row) => {
            if (row.type === "usage")
              return <ModelUsageEventGroup key={row.id} row={row} />;
            const ev = row.events[0],
              session = ev.session_id;
            return (
              <>
                <h3>{ev.name || ev.kind}</h3>
                {session && (
                  <button
                    className="text-aide-accent"
                    onClick={() => setSessionFilter(session)}
                  >
                    Filter session · {session.slice(0, 8)}
                  </button>
                )}
                {ev.file_path && (
                  <PathLabel
                    path={ev.file_path}
                    displayPath={ev.display_path}
                  />
                )}
                <pre className="bg-aide-surface text-xs text-aide-text-muted p-3 whitespace-pre-wrap">
                  {JSON.stringify(ev, null, 2)}
                </pre>
              </>
            );
          }}
        />
      )}

      {!loading && filtered.length === 0 && (
        <div className="text-center py-12 text-aide-text-dim text-sm">
          No observe events match the current filters.
        </div>
      )}
    </div>
  );
}
