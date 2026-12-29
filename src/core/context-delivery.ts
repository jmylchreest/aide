import { createHash } from "node:crypto";
import { decisionRelevance } from "./disclosure-relevance.js";
import { bytes, contextByteLimit } from "./context-budget.js";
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
  decision: boolean;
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
    result.set(id, { text, source, decision: identity[0] === "decision" });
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
  projectRevision?: string;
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
  /** Previously selected rules that have never been emitted in this window. */
  pending?: Record<string, string>;
  deferredNotice?: string;
}

interface Change {
  id: string;
  line: string;
  source?: InjectedSource;
  record?: DeliveryRecord;
}

const OPEN = "<aide-context-update>";
const CLOSE = "</aide-context-update>";
const OVERFLOW =
  "Some rules are pending. Check decision_list(effective=true) before acting.";

/** Account for both wrappers, delimiters and the recovery instruction.
 * Never include a fragment of a rule, a revision or a withdrawal. */
function fitChanges(changes: Change[], initial: boolean, limit: number) {
  if (!changes.length) return { accepted: [], text: "" };
  const header = initial
    ? [
        OPEN,
        "New AIDE context. Latest operation per ID wins. Overriding rules take priority in scope.",
        DECISION_APPLICABILITY_GUIDANCE,
      ].join("\n")
    : OPEN;
  let room = limit - bytes(header) - bytes(CLOSE) - 1;
  const cost = (c: Change) => bytes(c.line) + 1;
  const rules = changes.filter(
    (c) => !c.record || c.record.kind === "decision",
  );
  const pending =
    rules.length > 0 && rules.reduce((total, c) => total + cost(c), 0) > room;
  const notice = pending ? OVERFLOW : "";
  if (notice) room -= bytes(notice) + 1;
  const accepted = changes.filter((change) => {
    const n = cost(change);
    if (n > room) return false;
    room -= n;
    return true;
  });
  const warning = [OPEN, notice, CLOSE].join("\n");
  const text = accepted.length
    ? [header, ...accepted.map((c) => c.line), notice, CLOSE]
        .filter(Boolean)
        .join("\n")
    : notice && bytes(warning) <= limit
      ? warning
      : notice && bytes(notice) <= limit
        ? notice
        : "";
  return { accepted, text };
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

  prepare(
    context: MemoryInjection,
    prompt = "",
    limit = contextByteLimit(context.injectionTokenBudget),
  ) {
    const next = entries(context);
    const changes: Change[] = [];
    const prior = this.current.records;
    const incomplete = context.incompleteDecisionLayers ?? [];
    const uncertain = (origin: InjectedSource["origin"]) =>
      !!origin && origin !== "local" && incomplete.includes(origin);
    const records = { ...prior };
    const pending: Record<string, string> = {};
    for (const [id, revision] of Object.entries(this.current.pending ?? {})) {
      if (next.has(id) || incomplete.length || context.decisionsUnavailable)
        pending[id] = revision;
    }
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
      changes.push({
        id,
        source: this.sources.get(id),
        line:
          previous.kind === "preview"
            ? `Remove [${id}] from the selected memory previews. Check the stored record before reuse.`
            : `Remove [${id}]. Disregard its previous contents.`,
      });
    }
    for (const [id, entry] of next) {
      const source = entry.source;
      if (
        context.decisionsUnavailable &&
        source?.kind === "decision" &&
        this.current.turn
      )
        continue;
      const revision = fingerprint(
        JSON.stringify([entry.text, source?.revision]),
      );
      // An incomplete personal source can drop part of a combined assessment
      // or return an older revision. Project edits still take effect immediately.
      const projectRevision = prior[id]?.projectRevision;
      if (
        projectRevision &&
        incomplete.includes("personal") &&
        projectRevision === (source?.projectRevision ?? source?.revision)
      )
        continue;
      // Partial reads cannot promote a different rule. They may finish an
      // identical, previously selected revision left out by the last budget.
      if (
        source?.kind === "decision" &&
        this.current.turn &&
        source.origin !== "local" &&
        pending[id] !== revision &&
        (uncertain(prior[id]?.origin) ||
          uncertain(source.origin) ||
          (source.origin === "peer" && incomplete.includes("parent")) ||
          // Personal topics use global IDs, so prior[id] cannot identify
          // the project-scoped rule that normally shadows this default.
          (source.origin === "personal" &&
            (incomplete.includes("parent") || incomplete.includes("peer"))))
      )
        continue;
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
      const decision = entry.decision;
      if (decision && !previous) pending[id] = revision;
      const record: DeliveryRecord = {
        origin: source?.origin,
        revision,
        ...(source?.projectRevision && { projectRevision: source.projectRevision }),
        kind: decision ? "decision" : preview ? "preview" : "other",
        depth:
          decision && context.brief ? "rule" : preview ? "preview" : "full",
        firstAt: now,
        lastAt: now,
        lastTurn: turn,
        relevantTurn: turn,
        count: 1,
      };
      changes.push({ id, line: `Set [${id}] ${entry.text}`, source, record });
    }

    // Prefer real changes. Never truncate a rule into a different instruction.
    const isReminder = !!reminder && changes.length === 0;
    if (reminder && isReminder) {
      const { id, source } = reminder;
      const record = records[id];
      const repeated = {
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
      changes.push({
        id,
        line: `Reminder [${id}] within its stated scope — ${rule}`,
        source,
        record: repeated,
      });
    }
    const { accepted, text } = fitChanges(
      changes,
      !Object.keys(prior).length,
      limit,
    );
    const sources: InjectedSource[] = [];
    const sourceIds = new Map<InjectedSource, string>();
    for (const { id, record, source } of accepted) {
      delete pending[id];
      if (source) {
        sources.push(source);
        sourceIds.set(source, id);
      }
      if (record) {
        records[id] = record;
        if (source) nextSources.set(id, source);
      } else {
        delete records[id];
        nextSources.delete(id);
      }
    }
    // Reconsider deferred records on the next refresh. A single oversized
    // rule must not produce the same fallback warning on every prompt.
    const deferredNotice =
      !accepted.length && text
        ? fingerprint(
            JSON.stringify(changes.map((c) => [c.id, c.record?.revision])),
          )
        : undefined;
    return {
      text:
        deferredNotice && deferredNotice === this.current.deferredNotice
          ? ""
          : text,
      sources,
      sourceIds,
      isReminder,
      delivery: {
        recordIds: accepted.map((c) => c.id),
        deferredCount: changes.length - accepted.length,
        budgetBytes: limit,
      },
      acknowledge: () => {
        this.current = {
          turn,
          records,
          deferredNotice,
          ...(Object.keys(pending).length && { pending }),
        };
        this.sources = nextSources;
      },
    };
  }
}
