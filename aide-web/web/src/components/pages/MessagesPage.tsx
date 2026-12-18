import { matchFields } from "@/lib/review";
import { Inspector } from "../shared/Inspector";
import { useState } from "react";
import { useParams } from "react-router-dom";
import { api } from "@/lib/api";
import { useApi } from "@/hooks/use-api";
import { FilterBar } from "../shared/FilterBar";
import { Badge } from "../shared/ExpandableCard";

const typeVariant: Record<string, "accent" | "muted" | "green" | "yellow"> = {
  request: "accent",
  response: "green",
  broadcast: "yellow",
};

export function MessagesPage() {
  const { project } = useParams<{ project: string }>();
  const {
    data: messages,
    loading,
    error,
  } = useApi(() => api.listMessages(project!), [project]);

  const [query, setQuery] = useState("");

  const [sender, bySender] = useState(""),
    [recipient, byRecipient] = useState(""),
    [type, byType] = useState("");
  const options = (key: "from" | "to" | "type") =>
    Array.from(new Set((messages ?? []).map((m) => m[key]).filter(Boolean)))
      .sort()
      .map((value) => ({ value, label: value }));
  const filtered = (messages ?? []).filter(
    (m) =>
      (!sender || sender === m.from) &&
      (!recipient || recipient === m.to) &&
      (!type || type === m.type) &&
      matchFields(query, [m.from, m.to, m.content, m.type]),
  );
  return (
    <div>
      <h2 className="text-base font-semibold pb-1.5 border-b border-aide-border mb-3">
        Messages
      </h2>

      <FilterBar
        query={query}
        onQueryChange={setQuery}
        placeholder="Search messages"
        dropdowns={[
          {
            placeholder: "All senders",
            value: sender,
            onChange: bySender,
            options: options("from"),
          },
          {
            placeholder: "All recipients",
            value: recipient,
            onChange: byRecipient,
            options: options("to"),
          },
          {
            placeholder: "All types",
            value: type,
            onChange: byType,
            options: options("type"),
          },
        ]}
      />

      {loading && <p className="text-aide-text-dim text-sm">Loading...</p>}
      {error && <p className="text-aide-red text-sm">{error}</p>}

      {!loading && filtered.length > 0 && (
        <Inspector
          items={filtered}
          name="Messages"
          id={(m) => String(m.id)}
          label={(m) => (
            <>
              <b>
                {m.from} → {m.to || "Everyone"} · {m.type}
              </b>
              <span className="line-clamp-1">{m.content}</span>
            </>
          )}
          detail={(m) => (
            <>
              <div className="flex flex-wrap items-center gap-2">
                <strong>{m.from}</strong>
                <span className="text-aide-accent">→</span>
                <strong>
                  {m.to || "Everyone"} · {m.type}
                </strong>
                <Badge
                  label={m.type}
                  variant={typeVariant[m.type.toLowerCase()] ?? "muted"}
                />
              </div>
              <p className="whitespace-pre-wrap mt-4">{m.content}</p>
              <small>Message {m.id}</small>
            </>
          )}
        />
      )}

      {!loading && filtered.length === 0 && !error && (
        <div className="text-center py-12 text-aide-text-dim">
          <p>No messages found.</p>
        </div>
      )}
    </div>
  );
}
