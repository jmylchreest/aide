import { useState } from "react";
import { ChevronLeft, ChevronRight } from "lucide-react";
import { neighbors } from "@/lib/review";
import type { SurveyCallGraph } from "@/lib/types";
import "./symbol-flow.css";

type Direction = "incoming" | "outgoing";
const pageSize = 6;
const rowHeight = 42;

// Each edge column is centered alongside its own stack, even when the
// opposite side has more rows. Only the horizontal SVG axis scales.
export function edgePath(side: Direction, index: number, rows: number) {
  const y = (index + 0.5) * rowHeight,
    mid = (rows * rowHeight) / 2;
  const [start, end] = side === "incoming" ? [y, mid] : [mid, y];
  return `M0 ${start} C50 ${start} 50 ${end} 100 ${end}`;
}
type Props = {
  graph: SurveyCallGraph;
  openViewer: (file: string, line: number, name: string) => void;
};

function Branches({
  side,
  names,
  graph,
  openViewer,
}: Props & { side: Direction; names: string[] }) {
  const [page, setPage] = useState(0);
  const [active, select] = useState<string>();
  const start = page * pageSize;
  const rows = names.slice(start, start + pageSize);
  const incoming = side === "incoming";
  const title = incoming ? "Callers" : "Calls";
  const multi = names.length > pageSize;
  return (
    <section className={"symbol-branches " + side} aria-label={title}>
      <div className="symbol-nodes">
        <div className="symbol-caption" aria-live="polite">
          {title} · {multi ? `${start + 1}–${start + rows.length} / ` : ""}
          {names.length}
        </div>
        {rows.length === 0 && <small>None indexed</small>}
        {rows.map((name) => {
          const n = graph.nodes.find((node) => node.name === name);
          return (
            <div
              key={name}
              className="symbol-node"
              style={{ height: rowHeight }}
              onMouseEnter={() => select(name)}
              onMouseLeave={() => select(undefined)}
            >
              {n?.file ? (
                <button
                  title={n.file + ":" + n.line}
                  onFocus={() => select(name)}
                  onBlur={() => select(undefined)}
                  onClick={() => openViewer(n.file, n.line, n.name)}
                >
                  <b>{name}</b>
                  <small>
                    {n.file.split("/").pop()}:{n.line}
                  </small>
                </button>
              ) : (
                <span title={name}>{name}</span>
              )}
            </div>
          );
        })}
        {multi && (
          <div className="symbol-pages">
            <button
              disabled={!page}
              aria-label={"Previous " + title.toLowerCase()}
              onClick={() => setPage(page - 1)}
            >
              <ChevronLeft size={15} />
            </button>
            <button
              disabled={start + pageSize >= names.length}
              aria-label={"Next " + title.toLowerCase()}
              onClick={() => setPage(page + 1)}
            >
              <ChevronRight size={15} />
            </button>
          </div>
        )}
      </div>
      {rows.length > 0 && (
        <svg
          className="symbol-edges"
          aria-hidden="true"
          height={rows.length * rowHeight}
          viewBox={`0 0 100 ${rows.length * rowHeight}`}
          preserveAspectRatio="none"
        >
          {rows.map((name, i) => (
            <path
              key={name}
              className={name === active ? "tracing" : ""}
              d={edgePath(side, i, rows.length)}
              vectorEffect="non-scaling-stroke"
            />
          ))}
          {(incoming
            ? [(rows.length * rowHeight) / 2]
            : rows.map((_, i) => (i + 0.5) * rowHeight)
          ).map((y) => (
            <polygon key={y} points={`79,${y - 3} 100,${y} 79,${y + 3}`} />
          ))}
        </svg>
      )}
    </section>
  );
}
export function SymbolFlow({ graph, openViewer }: Props) {
  const links = neighbors(
    graph.root,
    (graph.edges ?? []).filter((e) => e.kind === "call"),
  );
  const root = graph.nodes[0];
  return (
    <div className="symbol-flow">
      <Branches
        side="incoming"
        names={links.incoming}
        graph={graph}
        openViewer={openViewer}
      />
      <button
        className="symbol-root"
        title={graph.root}
        onClick={() => openViewer(root.file, root.line, root.name)}
      >
        {graph.root}
      </button>
      <Branches
        side="outgoing"
        names={links.outgoing}
        graph={graph}
        openViewer={openViewer}
      />
    </div>
  );
}
