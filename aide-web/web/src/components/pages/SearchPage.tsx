import { useState } from "react";
import { Search } from "lucide-react";
import { api } from "@/lib/api";
import { Inspector } from "../shared/Inspector";
import { Badge } from "../shared/ExpandableCard";
import type { SearchResult } from "@/lib/types";

export function SearchPage() {
  const [query, setQuery] = useState("");
  const [results, setResults] = useState<SearchResult[]>([]);
  const [loading, setLoading] = useState(false);
  const [searched, setSearched] = useState(false);

  const [notice, setNotice] = useState("");
  const handleSearch = async () => {
    if (loading || !query.trim()) return;
    setLoading(true);
    setSearched(true);
    try {
      const r = await api.search(query);
      setResults(r.results ?? []);
      setNotice(
        !r.connected ? "No projects are connected. Start an AIDE daemon to search." :
        r.unavailable?.length ? "Incomplete results. Could not search " + r.unavailable.join(", ") + "." : ""
      );
      choose("");
      limit("");
    } catch {
      setResults([]);
      setNotice("Search failed. Check the connection and try again.");
    } finally {
      setLoading(false);
    }
  };

  const [project, choose] = useState(""),
    [type, limit] = useState("");
  const indexedResults = results
    .filter(
      (r) => (!project || r.instance === project) && (!type || r.type === type),
    )
    .map((r, i) => ({ ...r, _idx: i }));

  return (
    <div>
      <h2 className="text-base font-semibold pb-1.5 border-b border-aide-border mb-3">
        Cross-Instance Search
      </h2>

      <div className="flex items-center gap-2 mb-3">
        <div className="relative flex-1">
          <Search className="absolute left-2 top-1/2 -translate-y-1/2 w-3.5 h-3.5 text-aide-text-dim pointer-events-none" />
          <input
            type="search"
            placeholder="Search across all instances..."
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            onKeyDown={(e) => e.key === "Enter" && handleSearch()}
            className="w-full bg-aide-surface border border-aide-border rounded pl-7 pr-2 py-1.5 text-xs text-aide-text placeholder:text-aide-text-dim focus:border-aide-accent focus:ring-2 focus:ring-aide-accent/20 outline-hidden transition"
          />
        </div>
        <button
          onClick={handleSearch}
          disabled={loading}
          className="border border-aide-accent text-aide-accent px-3 py-1.5 rounded-sm text-xs font-semibold hover:bg-aide-accent hover:text-aide-bg transition-all disabled:opacity-50 disabled:cursor-not-allowed"
        >
          Search
        </button>
      </div>

      {loading && <p className="text-aide-text-dim text-sm">Searching...</p>}

      {!loading && searched && (
        <>
          <div className="flex gap-2 flex-wrap mb-3">
            <select
              aria-label="Project"
              value={project}
              onChange={(e) => choose(e.target.value)}
            >
              <option value="">All projects</option>
              {[...new Set(results.map((r) => r.instance))].map((v) => (
                <option key={v}>{v}</option>
              ))}
            </select>
            <select
              aria-label="Result type"
              value={type}
              onChange={(e) => limit(e.target.value)}
            >
              <option value="">All types</option>
              {[...new Set(results.map((r) => r.type))].map((v) => (
                <option key={v}>{v}</option>
              ))}
            </select>
          </div>
          {notice && <p role="status">{notice}</p>}
          {!indexedResults.length && !notice && <p>No results found.</p>}
          <Inspector
            name="Results"
            items={indexedResults}
            id={(r) => JSON.stringify([r.instance, r.type, r.title, r._idx])}
            label={(r) => (
              <>
                <b>{r.title}</b>
                <small>
                  {r.instance} · {r.type}
                </small>
              </>
            )}
            detail={(r) => (
              <>
                <Badge label={r.type} />
                <h3 className="my-2 text-lg">{r.title}</h3>
                <p className="whitespace-pre-wrap mb-4">{r.detail}</p>
                {r.link && (
                  <a className="text-aide-accent" href={r.link}>
                    Open in {r.instance} ↗
                  </a>
                )}
              </>
            )}
          />
        </>
      )}

      {!loading && !searched && (
        <div className="text-center py-12 text-aide-text-dim">
          <p>
            Enter a query above to search across memories, decisions, tasks, and
            more.
          </p>
        </div>
      )}
    </div>
  );
}
