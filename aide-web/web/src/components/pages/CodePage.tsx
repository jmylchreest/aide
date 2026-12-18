import { useState, useEffect, useMemo } from "react";
import { Link, useParams, useSearchParams } from "react-router-dom";
import { RefreshCw } from "lucide-react";
import { FilterBar } from "../shared/FilterBar";
import { Inspector } from "../shared/Inspector";
import { neighbors, matchFields } from "@/lib/review";
import type { SurveyCallGraph } from "@/lib/types";
import { Badge } from "../shared/ExpandableCard";
import { CodeViewer } from "../shared/CodeViewer";

import { api } from "../../lib/api";

interface CodeSymbol {
  name: string;
  kind: string;
  language: string;
  file: string;
  line: number;
  signature: string;
}

export function CodePage() {
  const { project } = useParams<{ project: string }>();
  const [params] = useSearchParams();
  const file = params.get("file");
  const [filter, setFilter] = useState("");
  const [allSymbols, setAllSymbols] = useState<CodeSymbol[]>([]);
  const [loading, setLoading] = useState(true);
  const [indexing, setIndexing] = useState(false);
  const [indexResult, setIndexResult] = useState<{
    files_indexed: number;
    symbols_indexed: number;
    files_skipped: number;
  } | null>(null);
  const [indexError, setIndexError] = useState<string | null>(null);
  const [viewerFile, setViewerFile] = useState<string | null>(null);
  const [viewerLine, setViewerLine] = useState<number | undefined>();
  const [viewerTitle, setViewerTitle] = useState<string | undefined>();

  function openViewer(file: string, line: number, name: string) {
    setViewerFile(file);
    setViewerLine(line);
    setViewerTitle(name);
  }

  const [kind, byKind] = useState(""),
    [lang, byLang] = useState("");
  const options = (key: "language" | "kind") =>
    Array.from(new Set(allSymbols.map((x) => x[key]).filter(Boolean)))
      .sort()
      .map((value) => ({ value, label: value }));
  const fetchSymbols = async () => {
    setLoading(true);
    try {
      setIndexError(null);
      const res = await fetch(
        `/instances/${encodeURIComponent(project!)}/code/search.json?q=*${file ? "&file=" + encodeURIComponent(file) : ""}`,
      );
      if (!res.ok) throw Error("Could not load symbols");
      const data = await res.json();
      setAllSymbols(data.symbols ?? []);
    } catch {
      setAllSymbols([]);
      setIndexError("Could not load symbols for this selection.");
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    fetchSymbols();
  }, [project, file]);

  const handleIndex = async () => {
    if (!project) return;
    setIndexing(true);
    setIndexResult(null);
    setIndexError(null);
    try {
      const stats = await api.runCodeIndex(project);
      setIndexResult(stats);
      // Refresh the symbol list after indexing
      fetchSymbols();
    } catch (e) {
      setIndexError(e instanceof Error ? e.message : "Indexing failed");
    } finally {
      setIndexing(false);
    }
  };

  const filtered = useMemo(
    () =>
      allSymbols.filter(
        (s) =>
          (!kind || kind === s.kind) &&
          (!lang || s.language === lang) &&
          matchFields(filter, [
            s.name,
            s.file,
            s.kind,
            s.language,
            s.signature,
          ]),
      ),
    [allSymbols, filter, kind, lang],
  );
  const [matches, setMatches] = useState<CodeSymbol[]>([]);
  const term = filter.trim();
  useEffect(() => {
    setMatches([]);
    if (file || !term || filtered.length || !project) return;
    let active = true;
    const timer = setTimeout(
      () =>
        api
          .codeSearchSymbols(project, term.split(/\s+/)[0])
          .then((rows) => {
            if (active)
              setMatches(
                rows.filter(
                  (s) =>
                    (!kind || kind === s.kind) &&
                    (!lang || s.language === lang) &&
                    matchFields(term, [
                      s.name,
                      s.file,
                      s.kind,
                      s.language,
                      s.signature,
                    ]),
                ),
              );
          })
          .catch(() => {
            if (active) setIndexError("Symbol search failed.");
          }),
      180,
    );
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [term, filtered, file, project, kind, lang]);
  const shown = filtered.length ? filtered : matches;
  const [limit, more] = useState(120);
  return (
    <div>
      <h2 className="text-base font-semibold pb-1.5 border-b border-aide-border mb-3">
        Symbols
        {!loading && (
          <span className="text-xs font-normal text-aide-text-dim ml-2">
            {allSymbols.length} symbols
          </span>
        )}
      </h2>

      {file && (
        <div className="mb-3">
          {file} ·{" "}
          <Link
            className="text-aide-accent"
            to={"/instances/" + encodeURIComponent(project!) + "/code"}
          >
            All files
          </Link>
        </div>
      )}
      <FilterBar
        query={filter}
        dropdowns={[
          {
            placeholder: "All kinds",
            value: kind,
            onChange: byKind,
            options: options("kind"),
          },
          {
            placeholder: "All languages",
            value: lang,
            onChange: byLang,
            options: options("language"),
          },
        ]}
        onQueryChange={setFilter}
        placeholder="Filter symbols by name, kind, language, or file..."
        right={
          <button
            onClick={handleIndex}
            disabled={indexing}
            className="border border-aide-border text-aide-text-dim px-3 py-1.5 rounded-sm text-xs font-semibold hover:border-aide-accent hover:text-aide-accent transition-all disabled:opacity-50 flex items-center gap-1.5 shrink-0"
          >
            <RefreshCw
              className={`w-3 h-3 ${indexing ? "animate-spin" : ""}`}
            />
            {indexing ? "Indexing..." : "Run Index"}
          </button>
        }
      />

      {indexResult && (
        <div className="mb-3 px-3 py-2 rounded border border-aide-accent/30 bg-aide-accent/5 text-xs text-aide-text">
          Index complete:{" "}
          <span className="font-semibold">{indexResult.files_indexed}</span>{" "}
          files indexed,{" "}
          <span className="font-semibold">{indexResult.symbols_indexed}</span>{" "}
          symbols indexed,{" "}
          <span className="font-semibold">{indexResult.files_skipped}</span>{" "}
          files skipped.
        </div>
      )}

      {indexError && (
        <div className="mb-3 px-3 py-2 rounded border border-red-500/30 bg-red-500/5 text-xs text-red-400">
          {indexError}
        </div>
      )}

      {loading && (
        <p className="text-aide-text-dim text-sm">Loading symbols...</p>
      )}

      {!loading && (
        <>
          <Inspector
            name="Symbols"
            items={shown.slice(0, limit)}
            id={(r) => JSON.stringify([r.name, r.kind, r.file, r.line])}
            label={(r) => (
              <>
                <b>{r.name}</b>
                <small title={r.file}>
                  {r.kind} · {r.language} · {r.file.split("/").pop()}:{r.line}
                </small>
              </>
            )}
            detail={(r) => (
              <SymbolDetail
                key={JSON.stringify([project, r.name, r.file, r.line])}
                row={r}
                project={project!}
                openViewer={openViewer}
              />
            )}
          />
          {!shown.length && (
            <p>
              {allSymbols.length
                ? "No matching symbols."
                : "No indexed symbols for this selection."}
            </p>
          )}
          {shown.length > limit && (
            <button
              className="text-aide-accent py-2"
              onClick={() => more(limit + 120)}
            >
              Show more · {limit} of {shown.length}
            </button>
          )}
        </>
      )}
      {viewerFile && (
        <CodeViewer
          open={!!viewerFile}
          onClose={() => setViewerFile(null)}
          project={project!}
          filePath={viewerFile}
          line={viewerLine}
          title={viewerTitle}
        />
      )}
    </div>
  );
}
function SymbolDetail({
  project,
  row,
  openViewer,
}: {
  project: string;
  row: CodeSymbol;
  openViewer: (file: string, line: number, name: string) => void;
}) {
  const [graph, show] = useState<SurveyCallGraph>();
  const [error, fail] = useState("");
  useEffect(() => {
    let active = true;
    const timer = setTimeout(
      () =>
        api
          .surveyGraph(project, row.name, "both", 1, 48)
          .then((g) => {
            if (!active) return;
            const root = g.nodes?.[0];
            if (
              g.root !== row.name ||
              root?.file !== row.file ||
              root.line !== row.line
            ) {
              fail("The index could not resolve this exact definition.");
              return;
            }
            show(g);
          })
          .catch(() => {
            if (active) fail("Call graph unavailable for this project.");
          }),
      120,
    );
    return () => {
      active = false;
      clearTimeout(timer);
    };
  }, [project, row.name, row.line, row.file]);
  const calls = neighbors(
    row.name,
    (graph?.edges ?? []).filter((e) => e.kind === "call"),
  );
  function column(title: string, list: string[]) {
    return (
      <div>
        <small>
          {title} · {list.length}
        </small>
        {list.map((name) => {
          const n = graph?.nodes?.find((node) => node.name === name);
          return n?.file ? (
            <button
              key={name}
              title={n.file + ":" + n.line}
              onClick={() => openViewer(n.file, n.line, n.name)}
            >
              {name}
            </button>
          ) : (
            <span key={name}>{name}</span>
          );
        })}
      </div>
    );
  }
  return (
    <>
      <div className="flex gap-2 items-center flex-wrap">
        <h3 className="font-semibold text-lg">{row.name}</h3>
        <Badge label={row.kind} />
        <small>{row.language}</small>
      </div>
      <button
        onClick={() => openViewer(row.file, row.line, row.name)}
        className="text-aide-accent text-sm break-all"
      >
        {row.file}:{row.line} ↗
      </button>
      {row.signature && (
        <pre className="text-xs my-3 whitespace-pre-wrap bg-aide-bg p-3">
          {row.signature}
        </pre>
      )}
      {error ? (
        <p>{error}</p>
      ) : !graph ? (
        <p>Loading relationships…</p>
      ) : (
        <div className="symbol-map">
          {column("Callers", calls.incoming)}
          <b>→</b>
          <strong>{row.name}</strong>
          <b>→</b>
          {column("Calls", calls.outgoing)}
        </div>
      )}
      <Link
        className="text-aide-accent text-sm"
        to={`/instances/${project}/survey?view=graph&symbol=${encodeURIComponent(row.name)}&file=${encodeURIComponent(row.file)}&line=${row.line}`}
      >
        Explore in Survey ↗
      </Link>
    </>
  );
}
