import type { CodeSymbolHit, DecisionItem, ObserveEventItem, SurveyGraphEdge } from "./types";

type Rule = Omit<DecisionItem, "created_at">;
function portable({
  context,
  topic,
  decision,
  rationale,
  details,
  references,
  decided_by,
  precedence,
}: Rule) {
  return {
    context,
    topic,
    decision,
    rationale,
    details,
    references,
    decided_by,
    precedence,
  };
}
export function decisionBundle(rows: Rule[]) {
  return { format: "aide-decisions-v1", decisions: rows.map(portable) };
}
export function readBundle(raw: string): Rule[] {
  const data = JSON.parse(raw);
  if (
    data?.format !== "aide-decisions-v1" ||
    !Array.isArray(data.decisions) ||
    !data.decisions.length
  )
    throw Error("Expected an AIDE decisions export.");
  const seen = new Set<string>();
  return data.decisions.map((row: Rule) => {
    if (
      !row ||
      (row.context !== undefined &&
        (!row.context ||
          typeof row.context !== "object" ||
          Array.isArray(row.context) ||
          Object.keys(row.context).some(
            (key) => !["applicability", "supersedes"].includes(key),
          ))) ||
      typeof row.topic !== "string" ||
      !row.topic.trim() ||
      row.topic !== row.topic.trim() ||
      typeof row.decision !== "string" ||
      !row.decision.trim() ||
      seen.has(row.topic) ||
      [row.rationale, row.details, row.decided_by].some(
        (v) => v != null && typeof v !== "string",
      ) ||
      (row.references != null &&
        (!Array.isArray(row.references) ||
          row.references.some((v) => typeof v !== "string"))) ||
      (row.precedence != null && !Number.isSafeInteger(row.precedence))
    )
      throw Error(
        "Check for duplicate topics, missing decisions or invalid metadata.",
      );
    seen.add(row.topic);
    return portable(row);
  });
}
export function activityFor(
  events: ObserveEventItem[],
  session: string,
  turn?: string,
) {
  return events.filter(
    (e) =>
      e.session_id === session &&
      ["tool_call", "injection"].includes(e.kind) &&
      (turn === undefined || (!!turn && e.attrs?.turn_id === turn)),
  );
}
export function matchFields(q: string, fields: unknown[]) {
  const values = fields.flat().join(" ").toLowerCase();
  return q
    .trim()
    .toLowerCase()
    .split(/\s+/)
    .every((word) => values.includes(word));
}
export function symbolKey(row: CodeSymbolHit) {
  return JSON.stringify([row.name, row.kind, row.file, row.line]);
}

// Keep backend relevance order and append extra matches from the browse preview.
export function mergeSymbolHits(ranked: CodeSymbolHit[], preview: CodeSymbolHit[]) {
  if (!ranked.length) return preview;
  const seen = new Set(ranked.map(symbolKey));
  return [...ranked, ...preview.filter((row) => !seen.has(symbolKey(row)))];
}

export function neighbors(
  root: string,
  edges: Pick<SurveyGraphEdge, "from" | "to">[],
) {
  return {
    incoming: [
      ...new Set(edges.filter((e) => e.to === root).map((e) => e.from)),
    ],
    outgoing: [
      ...new Set(edges.filter((e) => e.from === root).map((e) => e.to)),
    ],
  };
}
