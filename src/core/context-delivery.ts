import { createHash } from "node:crypto";
import { decisionRelevance } from "./disclosure-relevance.js";
import { DECISION_APPLICABILITY_GUIDANCE } from "./decision-context.js";
import { formatLoomGuidance } from "./session-init.js";
import type { InjectedSource, MemoryInjection } from "./types.js";

/** Only startup notices, history, estate and the code map belong in the fixed prefix. */
export function startupSnapshot(context: MemoryInjection): MemoryInjection {
  return {
    ...context,
    static: { global: [], project: [], decisions: [] },
    personalContext: [],
    sources: context.sources?.filter(
      (s) => s.kind === "session_memory" || s.kind === "module",
    ),
  };
}

interface Entry {
  text: string;
  source?: InjectedSource;
}

function fingerprint(value: string) {
  return createHash("sha256").update(value).digest("hex");
}

function recordId(identity: string[], index = 0) {
  return fingerprint(JSON.stringify(identity) + index).slice(0, 16);
}

/** IDs stay stable across content edits. Distinguish multiple records from the same source. */
function entries(context: MemoryInjection) {
  const result = new Map<string, Entry>();
  const counts = new Map<string, number>();
  const put = (identity: string[], text: string, source?: InjectedSource) => {
    const key = JSON.stringify(identity);
    const index = counts.get(key) ?? 0;
    counts.set(key, index + 1);
    const id = recordId(identity, index);
    result.set(id, { text, source });
  };
  const sources = context.sources ?? [];
  let decision = 0;
  const decisions = sources.filter((s) => s.kind === "decision");
  for (const [label, values] of [
    ["Overriding decision", context.static.overridingDecisions],
    ["Decision", context.static.decisions],
  ] as const) {
    for (const value of values ?? []) {
      const source = decisions[decision++];
      put(
        ["decision", source?.scope ?? "", source?.id ?? value],
        label + ": " + value,
        source,
      );
    }
  }
  for (const scope of ["global", "project"] as const) {
    const memories = sources.filter(
      (s) => s.kind === "memory" && s.scope === scope,
    );
    context.static[scope].forEach((value, i) => {
      const source = memories[i];
      put(
        ["memory", scope, source?.id ?? value],
        (scope === "global" ? "Global preference: " : "Project memory: ") +
          value,
        source,
      );
    });
  }
  if (context.static.projectOverflow) {
    put(
      ["overflow"],
      "More project memories exist. Use memory_search for specific context.",
    );
  }
  const guidance = sources.filter(
    (s) => s.kind === "guidance" || s.kind === "reference",
  );
  let index = 0;
  for (const record of context.personalContext ?? []) {
    const source = record.kind === "memory" ? undefined : guidance[index++];
    put(
      [
        record.kind,
        record.source_id,
        record.scope ?? "",
        record.scope_id ?? "",
        record.source_path ?? "",
      ],
      formatLoomGuidance([record]).trim(),
      source,
    );
  }
  return result;
}

interface DeliveryRecord {
  origin?: InjectedSource["origin"];
  revision: string;
  kind: "decision" | "preview" | "other";
  depth: "rule" | "preview" | "full";
  firstAt: number;
  lastAt: number;
  lastTurn: number;
  relevantTurn: number;
  count: number;
}

/** Safe to carry across hook processes. No prompt, record text or topic names. */
export interface DeliveryState {
  turn: number;
  records: Record<string, DeliveryRecord>;
}

type Lookup = { kind: "decision" | "memory"; id: string };

// A cooldown alone never causes delivery. The decision must become relevant
// again after intervening work, rather than matching continuously.
const MIN_TURNS_AWAY = 8;

/** Each window starts with a complete set. Later messages edit that set by record ID. */
export class ContextDelivery {
  private current: DeliveryState;
  private sources = new Map<string, InjectedSource>();

  constructor(previous?: DeliveryState) {
    this.current = previous ?? { turn: 0, records: {} };
  }

  snapshot(): DeliveryState {
    return this.current;
  }

  /** Only a confirmed full lookup of an already supplied record counts. */
  noteLookup(lookup: Lookup): boolean {
    for (const scope of lookup.kind === "decision"
      ? ["project", "global"]
      : ["project"]) {
      const id = recordId([lookup.kind, scope, lookup.id]);
      const prior = this.current.records[id];
      if (!prior || prior.kind === "other") continue;
      this.current.records[id] = {
        ...prior,
        depth: "full",
        lastAt: Date.now(),
        lastTurn: this.current.turn,
        relevantTurn: this.current.turn,
        count: prior.count + 1,
      };
      return true;
    }
    return false;
  }

  prepare(context: MemoryInjection, prompt = "") {
    const next = entries(context);
    const changes: string[] = [];
    const sources: InjectedSource[] = [];
    const prior = this.current.records;
    const incomplete = context.incompleteDecisionLayers ?? [];
    const uncertain = (origin: InjectedSource["origin"]) =>
      !!origin && origin !== "local" && incomplete.includes(origin);
    const records = { ...prior };
    const nextSources = new Map(this.sources);
    const turn = this.current.turn + 1;
    const now = Date.now();
    let reminder:
      { id: string; score: number; source: InjectedSource } | undefined;
    for (const [id, previous] of Object.entries(prior)) {
      if (next.has(id)) continue;
      if (uncertain(previous.origin)) continue;
      if (context.decisionsOnly && previous.kind !== "decision") continue;
      if (context.decisionsUnavailable && previous.kind === "decision")
        continue;
      changes.push(
        previous.kind === "preview"
          ? `Remove [${id}] from the selected memory previews. Check the stored record before reuse.`
          : `Remove [${id}]. Disregard its previous contents.`,
      );
      const source = this.sources.get(id);
      if (source) sources.push(source);
      delete records[id];
      nextSources.delete(id);
    }
    for (const [id, entry] of next) {
      const source = entry.source;
      if (
        context.decisionsUnavailable &&
        source?.kind === "decision" &&
        this.current.turn
      )
        continue;
      // A missing parent must not silently promote a lower-ranked peer.
      if (
        source?.kind === "decision" &&
        this.current.turn &&
        source.origin !== "local" &&
        (uncertain(prior[id]?.origin) ||
          uncertain(source.origin) ||
          (source.origin === "peer" && incomplete.includes("parent")))
      )
        continue;
      if (source) nextSources.set(id, source);
      const revision = fingerprint(
        JSON.stringify([entry.text, source?.revision]),
      );
      const previous = prior[id];
      if (previous?.revision === revision) {
        if (
          context.brief &&
          source?.kind === "decision" &&
          prompt &&
          !context.decisionsUnavailable
        ) {
          const score = decisionRelevance(
            prompt,
            source.id,
            source.applicability,
          );
          if (score > 0) {
            if (
              turn - Math.max(previous.lastTurn, previous.relevantTurn) >
                MIN_TURNS_AWAY &&
              score > (reminder?.score ?? 0)
            ) {
              reminder = { id, source, score };
            }
            records[id] = { ...previous, relevantTurn: turn };
          }
        }
        continue;
      }
      const preview =
        context.brief &&
        source?.kind === "memory" &&
        source.scope === "project" &&
        !source.loomOrigins;
      const decision = source?.kind === "decision";
      records[id] = {
        origin: source?.origin,
        revision,
        kind: decision ? "decision" : preview ? "preview" : "other",
        depth:
          decision && context.brief ? "rule" : preview ? "preview" : "full",
        firstAt: now,
        lastAt: now,
        lastTurn: turn,
        relevantTurn: turn,
        count: 1,
      };
      changes.push(`Set [${id}] ${entry.text}`);
      if (source) sources.push(source);
    }

    // Prefer real changes. Never truncate a rule into a different instruction.
    const isReminder = !!reminder && changes.length === 0;
    if (reminder && isReminder) {
      const { id, source } = reminder;
      const record = records[id];
      records[id] = {
        ...record,
        lastTurn: turn,
        lastAt: now,
        count: record.count + 1,
      };
      const currentRule = next.get(id)!.text;
      const rule =
        currentRule.length <= 240
          ? currentRule
          : `Review **${source.id}** with decision_get (effective=true) before acting.`;
      changes.push(`Reminder [${id}] within its stated scope — ${rule}`);
      sources.push(source);
    }
    const text = changes.length
      ? [
          "<aide-context-update>",
          ...(!Object.keys(prior).length
            ? [
                "Start a new AIDE context set. The latest operation for each ID replaces earlier versions.",
                "Overriding decisions take precedence within their stated applicability.",
                DECISION_APPLICABILITY_GUIDANCE,
              ]
            : []),
          ...changes,
          "</aide-context-update>",
        ].join("\n\n")
      : "";
    return {
      text,
      sources,
      isReminder,
      acknowledge: () => {
        this.current = { turn, records };
        this.sources = nextSources;
      },
    };
  }
}
