import { useState, useMemo } from "react";
import { useParams } from "react-router-dom";
import { api } from "@/lib/api";
import { useApi } from "@/hooks/use-api";
import { FilterBar } from "../shared/FilterBar";
import { Inspector } from "../shared/Inspector";
import { ConfirmDialog } from "../shared/Modal";
import { Trash2 } from "lucide-react";
import type { StateItem } from "@/lib/types";

export function StatePage() {
  const { project } = useParams<{ project: string }>();
  const [query, setQuery] = useState("");
  const [deleteTarget, setDeleteTarget] = useState<StateItem | null>(null);
  const [deleting, setDeleting] = useState(false);

  const {
    data: states,
    loading,
    error,
    refresh,
  } = useApi(() => api.listState(project!), [project]);

  async function handleDelete() {
    if (!deleteTarget) return;
    setDeleting(true);
    try {
      await api.deleteState(project!, deleteTarget.key);
      setDeleteTarget(null);
      refresh();
    } catch {
      // error surfaced by api layer
    } finally {
      setDeleting(false);
    }
  }

  const [agent, byAgent] = useState("");
  const filtered = useMemo(() => {
    if (!states) return [];
    const q = query.toLowerCase();

    return states.filter(
      (s) =>
        (!agent || s.agent === agent) &&
        (s.key.toLowerCase().includes(q) ||
          s.value.toLowerCase().includes(q) ||
          (s.agent && s.agent.toLowerCase().includes(q))),
    );
  }, [states, query, agent]);

  return (
    <div>
      <h2 className="text-base font-semibold pb-1.5 border-b border-aide-border mb-3">
        State
      </h2>

      <FilterBar
        query={query}
        dropdowns={[
          {
            value: agent,
            onChange: byAgent,
            placeholder: "All agents",
            options: [
              ...new Set(
                (states ?? []).map((s) => s.agent || "").filter(Boolean),
              ),
            ].map((value) => ({ value, label: value })),
          },
        ]}
        onQueryChange={setQuery}
        placeholder="Filter by key, value, or agent..."
      />

      {loading && <p className="text-aide-text-dim text-sm">Loading...</p>}
      {error && <p className="text-aide-red text-sm">{error}</p>}

      {!loading &&
        !error &&
        (filtered.length ? (
          <Inspector
            name="Agent state"
            items={filtered}
            id={(r) => r.key}
            label={(r) => (
              <>
                <b>{r.key}</b>
                <small>
                  {r.agent || "Shared"} · {r.value}
                </small>
              </>
            )}
            detail={(r) => (
              <>
                <button
                  className="float-right"
                  aria-label="Delete state"
                  onClick={() => setDeleteTarget(r)}
                >
                  <Trash2 size={16} />
                </button>
                <h3>{r.key}</h3>
                <p className="text-aide-accent">{r.agent || "Shared"}</p>
                <pre className="mt-3 whitespace-pre-wrap">{r.value}</pre>
              </>
            )}
          />
        ) : (
          <p>No state entries found.</p>
        ))}

      <ConfirmDialog
        open={!!deleteTarget}
        onClose={() => setDeleteTarget(null)}
        onConfirm={handleDelete}
        title="Delete State Entry"
        message={`Delete state key "${deleteTarget?.key ?? ""}"? This cannot be undone.`}
        confirmLabel="Delete"
        loading={deleting}
      />
    </div>
  );
}
