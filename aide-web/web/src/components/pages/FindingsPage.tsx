import { Inspector } from "../shared/Inspector";
import { useState, useMemo } from "react";
import { Link, useParams, useSearchParams } from "react-router-dom";
import { api } from "@/lib/api";
import { useApi } from "@/hooks/use-api";
import { cn } from "@/lib/utils";
import { FilterBar } from "../shared/FilterBar";
import { SortableTable, type Column } from "../shared/SortableTable";
import { Badge } from "../shared/ExpandableCard";
import { CodeViewer } from "../shared/CodeViewer";
import { PathLabel } from "../shared/PathLabel";
import { Eye, EyeOff, Check } from "lucide-react";
import type { FindingItem } from "@/lib/types";

const severityStyles: Record<string, string> = {
  critical: "text-aide-red font-semibold",
  high: "text-orange-400 font-medium",
  warning: "text-aide-yellow",
  info: "text-aide-text-dim",
};

const severityOrder: Record<string, number> = {
  critical: 0,
  high: 1,
  warning: 2,
  info: 3,
};

const severityOptions = [
  { value: "critical", label: "Critical" },
  { value: "high", label: "High" },
  { value: "warning", label: "Warning" },
  { value: "info", label: "Info" },
];

function ReviewEvidence({ finding }: { finding: FindingItem }) {
  if (finding.analyzer !== "review") return null;
  return (
    <div className="mb-3 space-y-2 break-words">
      {finding.decision && (
        <p className="text-aide-accent">Decision · {finding.decision}</p>
      )}
      <h4 className="font-semibold">Review evidence</h4>
      <p className="whitespace-pre-wrap">{finding.evidence}</p>
      <code className="text-xs text-aide-text-dim">{finding.id}</code>
    </div>
  );
}

export function FindingsPage() {
  const { project } = useParams<{ project: string }>();
  const [searchParams] = useSearchParams();
  const [query, setQuery] = useState(() => searchParams.get("q") ?? "");
  const findingID = /^[0-7][0-9a-hjkmnp-tv-z]{25}$/i.test(query) ? query.toUpperCase() : undefined;
  const [severityFilter, setSeverityFilter] = useState("");
  const [analyzerFilter, setAnalyzerFilter] = useState("");
  const [showAccepted, setShowAccepted] = useState(false);
  const [viewerFile, setViewerFile] = useState<string | null>(null);
  const [viewerLine, setViewerLine] = useState<number | undefined>();
  const [viewerTitle, setViewerTitle] = useState<string | undefined>();

  const {
    data: findings,
    loading,
    error,
    refresh,
  } = useApi(
    () =>
      api.listFindings(
        project!,
        analyzerFilter || undefined,
        severityFilter || undefined,
        showAccepted,
        findingID,
      ),
    [project, analyzerFilter, severityFilter, showAccepted, findingID],
  );

  const [acceptError, setAcceptError] = useState("");
  async function handleAccept(id: string) {
    try {
      setAcceptError("");
      await api.acceptFindings(project!, [id]);
      refresh();
    } catch {
      setAcceptError("Could not accept this finding. Refresh and try again.");
    }
  }

  const [table, showTable] = useState(false);
  const columns: Column<FindingItem>[] = [
    {
      key: "severity",
      label: "Severity",
      width: "6rem",
      sortValue: (row: FindingItem) => severityOrder[row.severity] ?? 99,
      render: (row: FindingItem) => (
        <span
          className={cn(
            "text-xs",
            severityStyles[row.severity] ?? "text-aide-text-muted",
          )}
        >
          {row.severity}
        </span>
      ),
    },
    {
      key: "analyzer",
      label: "Source",
      width: "7rem",
      render: (row: FindingItem) => (
        <Badge
          label={row.analyzer === "review" ? "Review" : row.analyzer}
          variant="accent"
        />
      ),
    },
    {
      key: "category",
      label: "Category",
      width: "8rem",
      render: (row: FindingItem) => (
        <Badge
          label={
            row.analyzer === "review"
              ? row.category.toUpperCase()
              : row.category
          }
          variant="muted"
        />
      ),
    },
    {
      key: "title",
      label: "Title",
      render: (row: FindingItem) => (
        <>
          <span
            className={cn(
              "font-medium",
              row.accepted
                ? "text-aide-text-dim line-through"
                : "text-aide-text",
            )}
          >
            {row.title}
          </span>
          <ReviewEvidence finding={row} />
        </>
      ),
    },
    {
      key: "file_path",
      label: "File",
      width: "36%",
      render: (row: FindingItem) => (
        <button
          onClick={() => {
            setViewerFile(row.file_path);
            setViewerLine(row.line);
            setViewerTitle(row.title);
          }}
          className="block w-full min-w-0 bg-transparent px-0 text-aide-text-dim hover:text-aide-accent transition-colors text-left text-[inherit]"
        >
          <PathLabel path={row.file_path} />
        </button>
      ),
    },
    {
      key: "line",
      label: "Line",
      width: "4rem",
      sortValue: (row: FindingItem) => row.line,
    },
    {
      key: "_actions",
      width: "3rem",
      label: "",
      sortable: false,
      className: "w-8",
      render: (row: FindingItem) =>
        row.accepted ? (
          <span className="text-aide-green" title="Accepted">
            <Check className="w-3.5 h-3.5" />
          </span>
        ) : (
          <button
            onClick={() => handleAccept(row.id)}
            className="p-1 rounded-sm text-aide-text-dim hover:text-aide-green hover:bg-aide-green/10 transition-colors"
            title="Accept finding"
          >
            <Check className="w-3.5 h-3.5" />
          </button>
        ),
    },
  ];

  // Server-side filters must stay selectable even when the first page has no reviews.
  const analyzerOptions = useMemo(() => {
    const sources = new Set([
      "review",
      "clones",
      "complexity",
      "coupling",
      "deadcode",
      "secrets",
      "security",
      "todos",
    ]);
    findings?.forEach((f) => sources.add(f.analyzer));
    if (analyzerFilter) sources.add(analyzerFilter);
    return [...sources]
      .sort()
      .map((a) => ({ value: a, label: a === "review" ? "Review" : a }));
  }, [findings, analyzerFilter]);

  const filtered = useMemo(() => {
    if (!findings) return [];
    const q = query.toLowerCase();
    if (findingID) return findings;
    return findings.filter((f) => {
      if (!showAccepted && f.accepted) return false;
      if (severityFilter && f.severity !== severityFilter) return false;
      if (analyzerFilter && f.analyzer !== analyzerFilter) return false;
      if (
        q &&
        !f.title.toLowerCase().includes(q) &&
        !f.evidence?.toLowerCase().includes(q) &&
        !f.decision?.toLowerCase().includes(q) &&
        !f.file_path.toLowerCase().includes(q) &&
        !f.analyzer.toLowerCase().includes(q) &&
        !f.category.toLowerCase().includes(q) &&
        !f.severity.toLowerCase().includes(q)
      )
        return false;
      return true;
    });
  }, [findings, query, findingID, severityFilter, analyzerFilter, showAccepted]);

  return (
    <div>
      <h2 className="text-base font-semibold pb-1.5 border-b border-aide-border mb-3">
        Findings
        <button
          className="float-right text-xs font-normal text-aide-accent"
          onClick={refresh}
        >
          Refresh
        </button>
      </h2>

      <FilterBar
        query={query}
        onQueryChange={setQuery}
        placeholder="Filter findings..."
        dropdowns={[
          {
            value: severityFilter,
            onChange: setSeverityFilter,
            options: severityOptions,
            placeholder: "All severities",
          },
          {
            value: analyzerFilter,
            onChange: setAnalyzerFilter,
            options: analyzerOptions,
            placeholder: "All sources",
          },
        ]}
        right={
          <button
            onClick={() => setShowAccepted((v) => !v)}
            className={cn(
              "flex items-center gap-1.5 px-2.5 py-1.5 text-xs font-medium rounded-sm border transition-colors shrink-0",
              showAccepted
                ? "text-aide-accent border-aide-accent/30 bg-aide-accent/10"
                : "text-aide-text-dim border-aide-border hover:text-aide-text-muted",
            )}
            title={
              showAccepted
                ? "Showing accepted findings"
                : "Accepted findings hidden"
            }
          >
            {showAccepted ? (
              <Eye className="w-3.5 h-3.5" />
            ) : (
              <EyeOff className="w-3.5 h-3.5" />
            )}
            Accepted
          </button>
        }
      />

      {acceptError && (
        <p role="alert" className="text-aide-red">
          {acceptError}
        </p>
      )}
      {loading && <p className="text-aide-text-dim text-sm">Loading...</p>}
      {error && <p className="text-aide-red text-sm">{error}</p>}

      {!loading && !error && filtered.length > 0 && (
        <>
          <button
            className="text-aide-accent mb-3"
            onClick={() => showTable(!table)}
          >
            {table ? "Inspect findings" : "Sortable table"}
          </button>
          {!table ? (
            <Inspector
              name="Findings"
              items={filtered}
              id={(r) => r.id}
              label={(r) => (
                <>
                  <b>
                    <span className={severityStyles[r.severity]}>
                      {r.severity}{" "}
                    </span>
                    {r.title}
                  </b>
                  <small className="truncate">
                    {r.analyzer} · {r.file_path}:{r.line}
                  </small>
                </>
              )}
              detail={(r) => (
                <>
                  <Badge label={r.analyzer} />{" "}
                  {r.category !== r.analyzer && (
                    <Badge
                      label={
                        r.analyzer === "review"
                          ? r.category.toUpperCase()
                          : r.category
                      }
                    />
                  )}
                  <h3 className="font-semibold my-3">{r.title}</h3>
                  <ReviewEvidence finding={r} />
                  <button
                    className="block text-aide-accent mb-3"
                    onClick={() => {
                      setViewerFile(r.file_path);
                      setViewerLine(r.line);
                      setViewerTitle(r.title);
                    }}
                  >
                    {r.file_path}:{r.line} →
                  </button>
                  <Link
                    className="block mb-3 text-aide-accent"
                    to={
                      "/instances/" +
                      encodeURIComponent(project!) +
                      "/code?file=" +
                      encodeURIComponent(r.file_path)
                    }
                  >
                    Explore file symbols and callers →
                  </Link>
                  {r.accepted ? (
                    "Accepted"
                  ) : (
                    <button onClick={() => handleAccept(r.id)}>
                      Accept finding
                    </button>
                  )}
                </>
              )}
            />
          ) : (
            <SortableTable
              data={filtered}
              columns={columns}
              minWidth="56rem"
              keyFn={(row) => row.id}
              emptyMessage="No findings match your filters."
            />
          )}
        </>
      )}

      {!loading && !error && filtered.length === 0 && (
        <div className="text-center py-12 text-aide-text-dim">
          {query ||
          analyzerFilter ||
          severityFilter ||
          (findings && findings.length > 0) ? (
            <p>No findings match your filters.</p>
          ) : (
            <>
              <p>No findings yet.</p>
              <p className="mt-1 text-[0.7rem]">
                Run{" "}
                <code className="text-aide-accent-light bg-aide-accent/10 px-1.5 py-0.5 rounded">
                  aide findings run all
                </code>{" "}
                or record a review with <code>aide findings report</code>.
              </p>
            </>
          )}
        </div>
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
