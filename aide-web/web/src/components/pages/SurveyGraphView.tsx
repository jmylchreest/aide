import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { api } from "@/lib/api";
import type {
  CodeSymbolHit,
  SurveyCallGraph,
  SurveyGraphEdge,
  SurveyGraphNode,
  SurveyItem,
  TopReferencedSymbol,
} from "@/lib/types";

// Categorical palette for module membership, validated for the dashboard's
// dark surface. Assigned to modules in size order, never cycled — modules
// beyond the palette fold into the neutral.
const MODULE_COLORS = [
  "#3987e5",
  "#199e70",
  "#c98500",
  "#9085e9",
  "#e66767",
  "#d55181",
  "#d95926",
];
const NEUTRAL = "#737373";
const ROOT_COLOR = "#ffad7a"; // aide accent marks the selected root

interface LaidNode extends SurveyGraphNode {
  x: number;
  y: number;
  vx: number;
  vy: number;
}

interface Props {
  project: string;
  modules: SurveyItem[];
}

const W = 1100;
const H = 540;

function edgeKey(e: SurveyGraphEdge): string {
  return `${e.from}\x00${e.to}\x00${e.file}:${e.line}`;
}

function hashAngle(s: string): number {
  let h = 0;
  for (const c of s) h = (h * 31 + c.charCodeAt(0)) | 0;
  return h;
}

/** Deterministic force settle: mutates node positions in place. */
function settle(nodes: LaidNode[], edges: SurveyGraphEdge[], rootName: string) {
  const byName = new Map(nodes.map((n) => [n.name, n]));
  for (let iter = 0; iter < 380; iter++) {
    const k = iter < 240 ? 0.9 : 0.4;
    for (const a of nodes) {
      for (const b of nodes) {
        if (a === b) continue;
        const dx = a.x - b.x;
        const dy = a.y - b.y;
        const d2 = dx * dx + dy * dy || 1;
        if (d2 < 9500) {
          const f = (950 / d2) * k;
          a.vx += dx * f;
          a.vy += dy * f;
        }
      }
    }
    for (const e of edges) {
      const a = byName.get(e.from);
      const b = byName.get(e.to);
      if (!a || !b) continue;
      const dx = b.x - a.x;
      const dy = b.y - a.y;
      const d = Math.sqrt(dx * dx + dy * dy) || 1;
      const f = (d - 82) * 0.03 * k;
      a.vx += (dx / d) * f;
      a.vy += (dy / d) * f;
      b.vx -= (dx / d) * f;
      b.vy -= (dy / d) * f;
    }
    const root = byName.get(rootName);
    if (root) {
      root.vx += (W / 2 - root.x) * 0.03;
      root.vy += (H / 2 - root.y) * 0.03;
    }
    for (const n of nodes) {
      n.vx += (W / 2 - n.x) * 0.006;
      n.vy += (H / 2 - n.y) * 0.0075;
      n.x = Math.max(56, Math.min(W - 56, n.x + n.vx * 0.5));
      n.y = Math.max(22, Math.min(H - 22, n.y + n.vy * 0.5));
      n.vx *= 0.62;
      n.vy *= 0.62;
    }
  }
}

export function SurveyGraphView({ project, modules }: Props) {
  const [searchParams, setSearchParams] = useSearchParams();
  const [symbolInput, setSymbolInput] = useState(
    () => searchParams.get("symbol") ?? "",
  );
  const [direction, setDirection] = useState("both");
  const [topSymbols, setTopSymbols] = useState<TopReferencedSymbol[]>([]);
  const [suggestions, setSuggestions] = useState<CodeSymbolHit[]>([]);
  const [suggestOpen, setSuggestOpen] = useState(false);
  const [rootName, setRootName] = useState<string | null>(null);
  const [nodes, setNodes] = useState<LaidNode[]>([]);
  const [edges, setEdges] = useState<SurveyGraphEdge[]>([]);
  const [selected, setSelected] = useState<SurveyGraphNode | null>(null);
  const [hovered, setHovered] = useState<string | null>(null);
  const [expanded, setExpanded] = useState<Set<string>>(new Set());
  const request = useRef(0);
  const [notice, setNotice] = useState("");
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const wrapRef = useRef<HTMLDivElement>(null);

  // file path -> module name, and module -> color, from the modules analyzer.
  const { fileModule, moduleColor } = useMemo(() => {
    const fm = new Map<string, string>();
    const mc = new Map<string, string>();
    const sorted = [...modules].sort(
      (a, b) => Number(b.metadata?.size ?? 0) - Number(a.metadata?.size ?? 0),
    );
    sorted.forEach((m, i) => {
      mc.set(m.name, i < MODULE_COLORS.length ? MODULE_COLORS[i] : NEUTRAL);
      try {
        for (const f of JSON.parse(m.metadata?.members ?? "[]") as string[]) {
          fm.set(f, m.name);
        }
      } catch {
        // members metadata is best-effort
      }
    });
    return { fileModule: fm, moduleColor: mc };
  }, [modules]);

  const nodeColor = useCallback(
    (n: SurveyGraphNode) => {
      if (n.name === rootName) return ROOT_COLOR;
      const mod = fileModule.get(n.file);
      return mod ? (moduleColor.get(mod) ?? NEUTRAL) : NEUTRAL;
    },
    [rootName, fileModule, moduleColor],
  );

  /** Merge a fetched neighborhood into the accumulated graph and re-settle. */
  const merge = useCallback(
    (graph: SurveyCallGraph, fresh: boolean) => {
      const base = fresh ? [] : nodes.map((n) => ({ ...n }));
      const known = new Map(base.map((n) => [n.name, n]));
      const anchor =
        known.get(graph.root) ?? ({ x: W / 2, y: H / 2 } as LaidNode);
      for (const n of graph.nodes) {
        if (!known.has(n.name)) {
          const a = hashAngle(n.name);
          const laid: LaidNode = {
            ...n,
            x: anchor.x + Math.sin(a) * 70,
            y: anchor.y + Math.cos(a * 1.7) * 55,
            vx: 0,
            vy: 0,
          };
          base.push(laid);
          known.set(n.name, laid);
        }
      }

      const all = fresh ? [] : [...edges];
      const seen = new Set(all.map(edgeKey));
      for (const e of graph.edges) {
        if (!seen.has(edgeKey(e))) {
          seen.add(edgeKey(e));
          all.push(e);
        }
      }
      settle(base, all, fresh ? graph.root : (rootName ?? graph.root));
      setNodes(base);
      setEdges(all);
      if (!fresh) {
        const added = base.length - nodes.length;
        setNotice(
          added || all.length !== edges.length
            ? "Added " +
                added +
                " nodes and " +
                (all.length - edges.length) +
                " edges around " +
                graph.root +
                "."
            : "All indexed neighbors of " +
                graph.root +
                " are already visible.",
        );
      }
    },
    [rootName, nodes, edges],
  );

  const load = useCallback(
    async (
      symbol: string,
      fresh: boolean,
      origin?: { file: string; line: number },
    ) => {
      const id = ++request.current;
      setNotice("");
      setLoading(true);
      setError(null);
      try {
        const graph = await api.surveyGraph(
          project,
          symbol,
          direction,
          1,
          80,
          origin,
        );
        if (id !== request.current) return;
        // A fuzzy name search can resolve to another function. A code link
        // must keep the exact definition that the developer selected.
        const file = origin?.file;
        const line = origin?.line;
        const root = graph.nodes?.[0];
        if (
          file &&
          (graph.root !== symbol ||
            root?.file !== file ||
            (line && root.line !== line))
        ) {
          setError(
            "No exact graph for this definition. Check the code index or choose another symbol.",
          );
          return;
        }
        if (fresh) {
          setRootName(graph.root);
          setSymbolInput(graph.root);
          setSearchParams(
            (prev) => {
              prev.set("symbol", graph.root);
              if (root?.file && root.line) {
                prev.set("file", root.file);
                prev.set("line", String(root.line));
              } else {
                prev.delete("file");
                prev.delete("line");
              }
              return prev;
            },
            { replace: true },
          );
          setSelected(null);
          setExpanded(new Set([graph.root]));
        } else {
          setExpanded((prev) => new Set(prev).add(symbol));
        }
        merge({ ...graph, edges: graph.edges ?? [] }, fresh);
      } catch (e) {
        if (id !== request.current) return;
        setError(
          e instanceof Error && e.message.startsWith("API 404")
            ? "No graph available for this symbol. Check the code index and try again."
            : e instanceof Error
              ? e.message
              : String(e),
        );
      } finally {
        if (id === request.current) setLoading(false);
      }
    },
    [project, direction, merge, setSearchParams],
  );

  // Deeplink: ?view=graph&symbol=X loads on arrival.
  const autoloaded = useRef(false);
  useEffect(() => {
    const sym = searchParams.get("symbol");
    if (sym && !autoloaded.current) {
      autoloaded.current = true;
      const file = searchParams.get("file");
      void load(
        sym,
        true,
        file ? { file, line: Number(searchParams.get("line")) } : undefined,
      );
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    api
      .codeTopReferences(project, 10)
      .then(setTopSymbols)
      .catch(() => setTopSymbols([]));
  }, [project]);

  // Fuzzy autocomplete against the symbol index, debounced. Bleve handles
  // the fuzziness server-side; we just rank exact-prefix hits first.
  useEffect(() => {
    const q = symbolInput.trim();
    if (q.length < 2 || q === rootName) {
      setSuggestions([]);
      return;
    }
    const t = setTimeout(() => {
      api
        .codeSearchSymbols(project, q)
        .then((hits) => {
          const lower = q.toLowerCase();
          const ranked = [...hits].sort((a, b) => {
            const ap = a.name.toLowerCase().startsWith(lower) ? 0 : 1;
            const bp = b.name.toLowerCase().startsWith(lower) ? 0 : 1;
            return ap - bp || a.name.length - b.name.length;
          });
          const seen = new Set<string>();
          setSuggestions(
            ranked
              .filter(
                (h) => !seen.has(h.name) && seen.add(h.name) !== undefined,
              )
              .slice(0, 8),
          );
          setSuggestOpen(true);
        })
        .catch(() => setSuggestions([]));
    }, 180);
    return () => clearTimeout(t);
  }, [symbolInput, project, rootName]);

  const chooseSymbol = (name: string) => {
    setSuggestOpen(false);
    const exact = nodes.find((n) => n.name === name);
    void load(name, true, exact);
  };

  const byName = useMemo(() => new Map(nodes.map((n) => [n.name, n])), [nodes]);
  const degree = useMemo(() => {
    const d = new Map<string, number>();
    for (const e of edges) {
      d.set(e.from, (d.get(e.from) ?? 0) + 1);
      d.set(e.to, (d.get(e.to) ?? 0) + 1);
    }
    return d;
  }, [edges]);

  const legendModules = useMemo(() => {
    const present = new Set(
      nodes.map((n) => fileModule.get(n.file)).filter(Boolean) as string[],
    );
    return [...moduleColor.entries()].filter(([name]) => present.has(name));
  }, [nodes, fileModule, moduleColor]);

  return (
    <div>
      <form
        className="filter-bar mb-3"
        onSubmit={(e) => {
          e.preventDefault();
          if (symbolInput.trim()) chooseSymbol(symbolInput.trim());
        }}
      >
        <div className="relative min-w-0 flex-1 basis-44">
          <input
            value={symbolInput}
            onChange={(e) => setSymbolInput(e.target.value)}
            onBlur={() => setTimeout(() => setSuggestOpen(false), 150)}
            onFocus={() => suggestions.length > 0 && setSuggestOpen(true)}
            placeholder="Symbol to graph, e.g. RunModules"
            className="w-full bg-aide-surface border border-aide-border rounded px-3 py-1.5 text-sm text-aide-text placeholder:text-aide-text-dim focus:outline-none focus:border-aide-accent-dim"
          />
          {suggestOpen && suggestions.length > 0 && (
            <div className="absolute z-10 top-full left-0 right-0 mt-1 bg-aide-surface border border-aide-border rounded-md shadow-lg overflow-hidden">
              {suggestions.map((s) => (
                <button
                  key={`${s.name}:${s.file}:${s.line}`}
                  type="button"
                  onMouseDown={(e) => {
                    e.preventDefault();
                    setSuggestOpen(false);
                    void load(s.name, true, s);
                  }}
                  className="w-full flex items-baseline gap-2 px-3 py-1.5 text-left hover:bg-aide-surface-hover"
                >
                  <span className="text-sm text-aide-text font-medium">
                    {s.name}
                  </span>
                  <span className="text-xs text-aide-text-dim">{s.kind}</span>
                  <code className="ml-auto bg-transparent px-0 text-[11px] text-aide-text-dim truncate max-w-[45%]">
                    {s.file}
                  </code>
                </button>
              ))}
            </div>
          )}
        </div>
        <select
          value={direction}
          onChange={(e) => setDirection(e.target.value)}
          className="bg-aide-surface border border-aide-border rounded px-2 py-1.5 text-sm text-aide-text"
        >
          <option value="both">both</option>
          <option value="callers">callers</option>
          <option value="callees">callees</option>
        </select>
        <button
          type="submit"
          disabled={loading || !symbolInput.trim()}
          className="px-3 py-1.5 text-sm rounded bg-aide-accent-dim/30 border border-aide-accent-dim text-aide-accent-light hover:bg-aide-accent-dim/50 disabled:opacity-40"
        >
          {loading ? "Loading…" : "Graph"}
        </button>
      </form>

      {notice && (
        <p role="status" className="text-aide-text-muted mb-2">
          {notice}
        </p>
      )}
      {error && <p className="text-aide-red text-sm mb-2">{error}</p>}

      {nodes.length === 0 && !error && (
        <div className="flex flex-col gap-3">
          <p className="text-aide-text-dim text-sm">
            Enter a symbol to draw its call neighborhood. Click a node to
            inspect it; double-click to expand its own callers and callees in
            place.
          </p>
          {symbolInput.trim() === "" && topSymbols.length > 0 && (
            <div>
              <div className="text-xs text-aide-text-dim mb-1.5">
                Most-referenced symbols — good starting points:
              </div>
              <div className="flex flex-wrap gap-1.5">
                {topSymbols.map((t) => (
                  <button
                    key={t.symbol}
                    onClick={() => chooseSymbol(t.symbol)}
                    title={t.file ? `${t.file}` : undefined}
                    className="inline-flex items-baseline gap-1.5 px-2.5 py-1 rounded border border-aide-border bg-aide-surface text-xs text-aide-text hover:border-aide-accent-dim transition-colors"
                  >
                    {t.symbol}
                    <span className="text-aide-text-dim tabular-nums">
                      {t.count}
                    </span>
                  </button>
                ))}
              </div>
            </div>
          )}
        </div>
      )}

      {nodes.length > 0 && (
        <>
          <div
            ref={wrapRef}
            className="relative bg-aide-surface border border-aide-border rounded-md"
          >
            <svg
              viewBox={`0 0 ${W} ${H}`}
              className="w-full"
              role="group"
              aria-label={`Call graph around ${rootName ?? ""}`}
            >
              <defs>
                <marker
                  id="sg-arrow"
                  viewBox="0 0 8 8"
                  refX="7.5"
                  refY="4"
                  markerWidth="6"
                  markerHeight="6"
                  orient="auto-start-reverse"
                >
                  <path d="M0,0.6 L7.5,4 L0,7.4 z" fill="#525252" />
                </marker>
              </defs>
              {edges.map((e) => {
                const a = byName.get(e.from);
                const b = byName.get(e.to);
                if (!a || !b) return null;
                const active =
                  hovered !== null && (e.from === hovered || e.to === hovered);
                return (
                  <line
                    key={edgeKey(e)}
                    x1={a.x}
                    y1={a.y}
                    x2={b.x}
                    y2={b.y}
                    stroke={active ? "#a3a3a3" : "#404040"}
                    strokeWidth={active ? 1.8 : 1.1}
                    opacity={hovered === null ? 0.55 : active ? 0.95 : 0.15}
                    markerEnd="url(#sg-arrow)"
                  />
                );
              })}
              {nodes.map((n) => {
                const deg = degree.get(n.name) ?? 0;
                const r =
                  n.name === rootName ? 11 : Math.min(9, 4.5 + deg * 0.55);
                const showLabel =
                  n.name === rootName ||
                  deg >= 3 ||
                  hovered === n.name ||
                  selected?.name === n.name ||
                  expanded.has(n.name);
                return (
                  <g
                    key={n.name}
                    aria-label={n.name}
                    tabIndex={0}
                    role="button"
                    aria-pressed={selected?.name === n.name}
                    onKeyDown={(event) => {
                      if (event.key === "Enter" || event.key === " ") {
                        event.preventDefault();
                        setSelected(n);
                      }
                    }}
                    className="cursor-pointer"
                    onMouseEnter={() => setHovered(n.name)}
                    onMouseLeave={() => setHovered(null)}
                    onClick={() => setSelected(n)}
                    onDoubleClick={() => void load(n.name, false, n)}
                  >
                    <circle
                      cx={n.x}
                      cy={n.y}
                      r={r}
                      fill={nodeColor(n)}
                      stroke={selected?.name === n.name ? "#22d3ee" : "#0a0a0a"}
                      strokeWidth={selected?.name === n.name ? 2.5 : 2}
                      opacity={0.95}
                    />
                    {expanded.has(n.name) && n.name !== rootName && (
                      <circle
                        cx={n.x}
                        cy={n.y}
                        r={r + 3.5}
                        fill="none"
                        stroke="#525252"
                        strokeWidth={1}
                      />
                    )}
                    {showLabel && (
                      <text
                        x={n.x}
                        y={n.y - r - 5}
                        textAnchor="middle"
                        className="fill-aide-text-muted"
                        style={{ font: "10px ui-monospace, monospace" }}
                      >
                        {n.name.length > 28
                          ? n.name.slice(0, 26) + "…"
                          : n.name}
                      </text>
                    )}
                  </g>
                );
              })}
            </svg>
          </div>

          <div className="flex flex-wrap items-center gap-x-4 gap-y-1 mt-2 text-xs text-aide-text-muted">
            <span className="inline-flex items-center gap-1.5">
              <span
                className="w-2.5 h-2.5 rounded-full inline-block"
                style={{ background: ROOT_COLOR }}
              />
              root
            </span>
            {legendModules.map(([name, color]) => (
              <span key={name} className="inline-flex items-center gap-1.5">
                <span
                  className="w-2.5 h-2.5 rounded-full inline-block"
                  style={{ background: color }}
                />
                {name}
              </span>
            ))}
            <span className="inline-flex items-center gap-1.5">
              <span
                className="w-2.5 h-2.5 rounded-full inline-block"
                style={{ background: NEUTRAL }}
              />
              unclustered
            </span>
            <span className="text-aide-text-dim">
              {nodes.length} nodes · {edges.length} edges · double-click expands
            </span>
          </div>

          {selected && (
            <div className="mt-3 p-3 bg-aide-surface border border-aide-border rounded-md text-sm flex flex-wrap items-center gap-x-5 gap-y-1">
              <span className="font-medium text-aide-text">
                {selected.name}
              </span>
              <span className="text-aide-text-dim">{selected.kind}</span>
              <code className="text-aide-text-muted bg-transparent px-0">
                {selected.file}:{selected.line}
              </code>
              {fileModule.get(selected.file) && (
                <span className="text-aide-text-dim">
                  module{" "}
                  <span className="text-aide-text-muted">
                    {fileModule.get(selected.file)}
                  </span>
                </span>
              )}
              <button
                onClick={() => void load(selected.name, false, selected)}
                disabled={loading}
                className="control"
              >
                Expand neighborhood
              </button>
              <button
                onClick={() => {
                  void load(selected.name, true, selected);
                }}
                disabled={loading}
                className="control"
              >
                Re-root here
              </button>
            </div>
          )}
        </>
      )}
    </div>
  );
}
