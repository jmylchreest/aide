import { useState } from "react";
import { api } from "@/lib/api";
import { decisionBundle, readBundle, matchFields } from "@/lib/review";
import type { DecisionItem } from "@/lib/types";
type Rule = Omit<DecisionItem, "created_at">;
export function DecisionTransfer({
  project,
  rows,
  refresh,
}: {
  project: string;
  rows: DecisionItem[];
  refresh: () => void;
}) {
  const [mode, open] = useState<"export" | "import">();
  const [input, load] = useState<Rule[]>([]);
  const [chosen, choose] = useState(new Set<string>());
  const [query, filter] = useState("");
  const [busy, setBusy] = useState(false);
  const [notice, say] = useState("");
  const importing = mode === "import";
  const topics = new Set(rows.map((r) => r.topic));
  const list = importing ? input : rows;
  const visible = list.filter((d) =>
    matchFields(query, [
      d.topic,
      d.decision,
      d.rationale,
      d.decided_by,
      d.references,
    ]),
  );
  const allowed = (d: Rule) => !importing || !topics.has(d.topic);
  const selected = list.filter((d) => allowed(d) && chosen.has(d.topic));
  function change(next?: typeof mode) {
    open(next);
    choose(new Set());
    load([]);
    filter("");
    say("");
  }
  async function run() {
    if (!importing) {
      const blob = new Blob(
        [JSON.stringify(decisionBundle(selected), null, 2)],
        { type: "application/json" },
      );
      const link = document.createElement("a");
      link.href = URL.createObjectURL(blob);
      link.download = "aide-decisions.json";
      link.click();
      setTimeout(() => URL.revokeObjectURL(link.href), 1000);
      return;
    }
    setBusy(true);
    let added = 0,
      skipped = 0;
    try {
      const current = new Set(
        (await api.listDecisions(project)).map((d) => d.topic),
      );
      for (const row of selected) {
        if (current.has(row.topic)) {
          skipped++;
          continue;
        }
        await api.createDecision(project, row);
        added++;
      }
      say("Imported " + added + " · skipped " + skipped + " existing topics.");
      choose(new Set());
    } catch {
      say(
        "Imported " +
          added +
          ". Import stopped. Review the remaining topics before retrying.",
      );
    } finally {
      refresh();
      setBusy(false);
    }
  }
  return (
    <section className="transfer">
      <div className="flex gap-3">
        <button disabled={busy} onClick={() => change("export")}>
          Export decisions
        </button>
        <button disabled={busy} onClick={() => change("import")}>
          Import decisions
        </button>
        {mode && (
          <button disabled={busy} onClick={() => change()}>
            Close
          </button>
        )}
      </div>
      {mode && (
        <fieldset
          disabled={busy}
          className="space-y-2 p-3 my-2 bg-aide-surface rounded"
        >
          <p>
            {importing
              ? "Choose new topics for " +
                project +
                ". Existing topics will be skipped."
              : "Select current project decisions to save as JSON, including rationale and references."}
          </p>
          {importing && (
            <input
              type="file"
              accept=".json"
              aria-label="Decision bundle"
              onChange={async (e) => {
                const f = e.target.files?.[0];
                if (!f) return;
                setBusy(true);
                load([]);
                choose(new Set());
                say("");
                try {
                  load(readBundle(await f.text()));
                } catch {
                  say(
                    "Invalid decisions file. Check its format, fields and duplicate topics.",
                  );
                } finally {
                  setBusy(false);
                }
              }}
            />
          )}
          {!!list.length && (
            <>
              <div className="flex gap-3 flex-wrap">
                <input
                  type="search"
                  placeholder="Search topics and rationale"
                  value={query}
                  onChange={(e) => filter(e.target.value)}
                />
                <button
                  onClick={() =>
                    choose(
                      new Set([
                        ...chosen,
                        ...visible.filter(allowed).map((d) => d.topic),
                      ]),
                    )
                  }
                >
                  Select matching
                </button>
                <button onClick={() => choose(new Set())}>Clear</button>
              </div>
              <div className="max-h-60 overflow-auto">
                {visible.map((d) => (
                  <label key={d.topic} className="block py-1">
                    <input
                      type="checkbox"
                      disabled={!allowed(d)}
                      checked={allowed(d) && chosen.has(d.topic)}
                      onChange={(e) => {
                        const next = new Set(chosen);
                        if (e.target.checked) next.add(d.topic);
                        else next.delete(d.topic);
                        choose(next);
                      }}
                    />{" "}
                    <b>{d.topic}</b> {!allowed(d) ? "· Already present" : ""} ·{" "}
                    {d.decision}
                    {importing && (
                      <small className="block ml-4">
                        {[
                          d.context?.applicability !== undefined
                            ? "Applies to " + JSON.stringify(d.context.applicability)
                            : "",
                          d.context?.supersedes?.length
                            ? "Supersedes " + JSON.stringify(d.context.supersedes)
                            : "",
                          d.rationale,
                          d.details,
                          d.decided_by,
                          d.precedence != null ? "Weight " + d.precedence : "",
                          ...(d.references ?? []),
                        ]
                          .filter(Boolean)
                          .join(" · ")}
                      </small>
                    )}
                  </label>
                ))}
              </div>
              <button disabled={!selected.length} onClick={run}>
                {importing ? "Import" : "Download"} {selected.length} selected
              </button>
            </>
          )}
          <p role="status">{notice}</p>
        </fieldset>
      )}
    </section>
  );
}
