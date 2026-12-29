import { useMemo, useState } from "react";
import { useParams, useSearchParams } from "react-router-dom";
import { api } from "@/lib/api";
import { useApi } from "@/hooks/use-api";
import { FilterBar } from "../shared/FilterBar";
import { Inspector } from "../shared/Inspector";
import { Badge } from "../shared/ExpandableCard";

import { SurveyOverview } from "./SurveyOverview";
import { SurveyGraphView } from "./SurveyGraphView";
import { PathLabel } from "../shared/PathLabel";

const VIEWS = ["overview", "list", "graph"] as const;
type View = (typeof VIEWS)[number];

export function SurveyPage() {
  const { project } = useParams<{ project: string }>();
  const [searchParams, setSearchParams] = useSearchParams();
  const view = (
    VIEWS.includes(searchParams.get("view") as View)
      ? searchParams.get("view")
      : "overview"
  ) as View;
  const [query, setQuery] = useState(() => searchParams.get("q") ?? "");
  const entryID = view === "list" && /^[0-7][0-9a-hjkmnp-tv-z]{25}$/i.test(query)
    ? query.toUpperCase()
    : undefined;
  const [kindFilter, setKindFilter] = useState("");
  const [analyzerFilter, setAnalyzerFilter] = useState("");

  const {
    data: snapshot,
    refresh,
    loading,
    error,
  } = useApi(
    () => api.listSurvey(project!, { id: entryID }),
    [project, entryID],
  );

  const entries = snapshot?.entries;
  const [running, setRunning] = useState(false);
  const [failure, setFailure] = useState("");
  async function updateSurvey() {
    setRunning(true);
    setFailure("");
    try {
      await api.refreshSurvey(project!);
      refresh();
    } catch (e) {
      setFailure(e instanceof Error ? e.message : "Survey refresh failed");
    } finally {
      setRunning(false);
    }
  }
  const setView = (v: View) => {
    setSearchParams(
      (prev) => {
        prev.set("view", v);
        return prev;
      },
      { replace: true },
    );
  };

  const modules = useMemo(
    () =>
      (entries ?? []).filter(
        (e) => e.analyzer === "modules" && e.kind === "module",
      ),
    [entries],
  );

  const kindOptions = useMemo(() => {
    if (!entries) return [];
    const unique = [...new Set(entries.map((e) => e.kind))].sort();
    return unique.map((k) => ({ value: k, label: k }));
  }, [entries]);

  const analyzerOptions = useMemo(() => {
    if (!entries) return [];
    const unique = [...new Set(entries.map((e) => e.analyzer))].sort();
    return unique.map((a) => ({ value: a, label: a }));
  }, [entries]);

  const filtered = useMemo(() => {
    if (!entries) return [];
    const q = query.toLowerCase();
    if (entryID) return entries;
    return entries.filter((e) => {
      if (kindFilter && e.kind !== kindFilter) return false;
      if (analyzerFilter && e.analyzer !== analyzerFilter) return false;
      if (
        q &&
        !e.name.toLowerCase().includes(q) &&
        !e.kind.toLowerCase().includes(q) &&
        !e.analyzer.toLowerCase().includes(q) &&
        !e.file_path.toLowerCase().includes(q) &&
        !e.title.toLowerCase().includes(q)
      )
        return false;
      return true;
    });
  }, [entries, query, entryID, kindFilter, analyzerFilter]);

  return (
    <div>
      <div className="flex items-center justify-between pb-1.5 border-b border-aide-border mb-3">
        <h2 className="text-base font-semibold">Survey</h2>
        <div className="view-switch">
          {VIEWS.map((v) => (
            <button
              key={v}
              aria-pressed={view === v}
              onClick={() => setView(v)}
              className={`px-3 py-1 capitalize transition-colors ${
                view === v
                  ? "bg-aide-accent-dim/30 text-aide-accent-light"
                  : "text-aide-text-muted hover:text-aide-text hover:bg-aide-surface-hover"
              }`}
            >
              {v}
            </button>
          ))}
        </div>
      </div>

      <div className="flex flex-wrap items-center gap-3 mb-3 text-sm text-aide-text-muted">
        {snapshot && !entryID &&
          ["entrypoints", "topology", "modules", "churn"].map((name) => {
            const rows = snapshot.entries.filter((e) => e.analyzer === name);
            const commit = rows[0]?.metadata?.run_commit;
            if (name === "churn" && !rows.length) return null;
            let state = "no results";
            if (rows.length) {
              if (name === "entrypoints") state = "per file";
              else if (!commit || !snapshot.head) state = "unknown revision";
              else
                state = commit === snapshot.head ? "at HEAD" : "older commit";
            }
            return (
              <span
                key={name}
                title={name === "entrypoints" ? undefined : commit}
              >
                {name} · {rows.length} · {state}
              </span>
            );
          })}
        <button
          className="control ml-auto"
          disabled={running || loading}
          onClick={updateSurvey}
        >
          {running ? "Refreshing…" : "Refresh survey"}
        </button>
      </div>
      {failure && <p role="alert">{failure}</p>}
      {loading && <p className="text-aide-text-dim text-sm">Loading...</p>}
      {error && <p className="text-aide-red text-sm">{error}</p>}

      {!loading && !error && view === "overview" && (
        <SurveyOverview
          entries={entries ?? []}
          onModuleSelect={(topDir) => {
            setQuery(topDir);
            setView("list");
          }}
        />
      )}

      {!loading && !error && view === "list" && (
        <>
          <FilterBar
            query={query}
            onQueryChange={setQuery}
            placeholder="Filter survey entries..."
            dropdowns={[
              {
                value: kindFilter,
                onChange: setKindFilter,
                options: kindOptions,
                placeholder: "All kinds",
              },
              {
                value: analyzerFilter,
                onChange: setAnalyzerFilter,
                options: analyzerOptions,
                placeholder: "All analyzers",
              },
            ]}
          />
          <Inspector
            name="Survey entries"
            items={filtered}
            id={(r) => String(r.id)}
            label={(r) => (
              <>
                <b>{r.name || r.title}</b>
                <small>
                  {r.analyzer} · {r.kind} · {r.file_path}
                </small>
              </>
            )}
            detail={(r) => (
              <>
                <Badge label={r.kind} />
                <h3 className="my-2">{r.title || r.name}</h3>
                <PathLabel path={r.file_path} />
                <p className="my-2 whitespace-pre-wrap">{r.detail}</p>
                {Object.entries(r.metadata ?? {}).map(([k, v]) => (
                  <div key={k}>
                    <small className="text-aide-accent">{k}</small> {v}
                  </div>
                ))}
              </>
            )}
          />
          {!filtered.length && <p>No survey entries found.</p>}
        </>
      )}

      {!loading && !error && view === "graph" && (
        <SurveyGraphView project={project!} modules={modules} />
      )}
    </div>
  );
}
