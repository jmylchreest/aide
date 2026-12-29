import { createHash } from "node:crypto";
import { DECISION_APPLICABILITY_GUIDANCE } from "./decision-context.js";
import { formatLoomGuidance } from "./session-init.js";
import type { InjectedSource, MemoryInjection } from "./types.js";

/** Only startup notices, history, estate and the code map belong in the fixed prefix. */
export function startupSnapshot(context: MemoryInjection): MemoryInjection {
  return {
    ...context,
    static: { global: [], project: [], decisions: [] },
    personalContext: [],
    sources: context.sources?.filter(s => s.kind === "session_memory" || s.kind === "module"),
  };
}

interface Entry {
  text: string;
  source?: InjectedSource;
}

/** IDs stay stable across content edits. Distinguish multiple records from the same source. */
function entries(context: MemoryInjection) {
  const result = new Map<string, Entry>();
  const counts = new Map<string, number>();
  const put = (identity: string[], text: string, source?: InjectedSource) => {
    const key = JSON.stringify(identity);
    const index = counts.get(key) ?? 0;
    counts.set(key, index + 1);
    const id = createHash("sha256").update(key).update(String(index)).digest("hex").slice(0, 16);
    result.set(id, { text, source });
  };
  const sources = context.sources ?? [];
  let decision = 0;
  const decisions = sources.filter(s => s.kind === "decision");
  for (const [label, values] of [
    ["Overriding decision", context.static.overridingDecisions],
    ["Decision", context.static.decisions],
  ] as const) {
    for (const value of values ?? []) {
      const source = decisions[decision++];
      put(["decision", source?.scope ?? "", source?.id ?? value], label + ": " + value, source);
    }
  }
  for (const scope of ["global", "project"] as const) {
    const memories = sources.filter(s => s.kind === "memory" && s.scope === scope);
    context.static[scope].forEach((value, i) => {
      const source = memories[i];
      put(["memory", scope, source?.id ?? value],
        (scope === "global" ? "Global preference: " : "Project memory: ") + value, source);
    });
  }
  if (context.static.projectOverflow) {
    put(["overflow"], "More project memories exist. Use memory_search for specific context.");
  }
  const guidance = sources.filter(s => s.kind === "guidance" || s.kind === "reference");
  let index = 0;
  for (const record of context.personalContext ?? []) {
    const source = record.kind === "memory" ? undefined : guidance[index++];
    put([record.kind, record.source_id, record.scope ?? "", record.scope_id ?? "", record.source_path ?? ""],
      formatLoomGuidance([record]).trim(), source);
  }
  return result;
}

/** Each window starts with a complete set. Later messages edit that set by record ID. */
export class ContextDelivery {
  private delivered?: Map<string, Entry>;

  prepare(context: MemoryInjection) {
    const next = entries(context);
    const changes: string[] = [];
    const sources: InjectedSource[] = [];
    for (const [id, prior] of this.delivered ?? []) {
      if (!next.has(id)) {
        // Ranking can rotate an observation out of the brief without changing
        // the underlying record. Withdraw instructions unambiguously.
        const preview = context.brief && prior.source?.kind === "memory" &&
          prior.source.scope === "project" && !prior.source.loomOrigins;
        changes.push(preview
          ? `Remove [${id}] from the selected memory previews. Check the stored record before reuse.`
          : `Remove [${id}]. Disregard its previous contents.`);
        if (prior.source) sources.push(prior.source);
      }
    }
    for (const [id, entry] of next) {
      if (this.delivered?.get(id)?.text === entry.text) continue;
      changes.push("Set [" + id + "] " + entry.text);
      if (entry.source) sources.push(entry.source);
    }
    const text = changes.length ? [
      "<aide-context-update>",
      ...(!this.delivered?.size ? [
        "Start a new AIDE context set. The latest operation for each ID replaces earlier versions.",
        "Overriding decisions take precedence within their stated applicability.",
        DECISION_APPLICABILITY_GUIDANCE,
      ] : []),
      ...changes,
      "</aide-context-update>",
    ].join("\n\n") : "";
    return { text, sources, acknowledge: () => { this.delivered = next; } };
  }
}
