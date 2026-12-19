export type Counts = [number, number, number, number];
export interface RequestUsage {
  usage: Counts;
  model?: string;
  reasoning?: number;
  effort?: string;
  cost?: number;
}
export interface ToolResult {
  name: string;
  input?: string;
  bytes?: number;
}
export interface Turn {
  incomplete?: boolean;
  requests?: RequestUsage[];
  results?: ToolResult[];
  key?: string;
  start: number;
  end: number | null;
  usage: Counts | null;
  calls: number;
  tools?: string[];
  replies: number;
  prompt: string;
  answer: string;
  aborted?: boolean;
  cost?: number;
  model?: string;
  kind?: "synthetic" | "compaction" | "unlinked";
  failures?: number;
}
export interface Conversation {
  host: string;
  key?: string;
  observed?: boolean;
  conflict?: boolean;
  snapshot?: { counts?: Counts; total: number; cost?: number };
  turns: Turn[];
}
export interface Report {
  project: string;
  version: 1;
  sessions: Conversation[];
}
function count(x: number) {
  return Number.isSafeInteger(x) && x >= 0;
}
function validPrice(x?: number) {
  return x === undefined || (Number.isFinite(x) && x >= 0);
}
function validSnapshot(snapshot: Conversation["snapshot"]) {
  if (snapshot === undefined) return true;
  if (!snapshot || !count(snapshot.total) || !validPrice(snapshot.cost))
    return false;
  const c = snapshot.counts;
  return (
    c === undefined ||
    (Array.isArray(c) &&
      c.length === 4 &&
      c.every(count) &&
      c.reduce((a, b) => a + b, 0) === snapshot.total)
  );
}
function validTurn(t: Turn) {
  return (
    t &&
    (t.kind === undefined ||
      t.kind === "unlinked" ||
      t.kind === "synthetic" ||
      t.kind === "compaction") &&
    (t.failures === undefined || count(t.failures)) &&
    (t.key === undefined || typeof t.key === "string") &&
    (t.incomplete === undefined || typeof t.incomplete === "boolean") &&
    validPrice(t.cost) &&
    (t.requests === undefined ||
      (Array.isArray(t.requests) &&
        t.requests.every(
          (r) =>
            r &&
            Array.isArray(r.usage) &&
            r.usage.length === 4 &&
            r.usage.every(count) &&
            validPrice(r.cost) &&
            (r.reasoning === undefined || count(r.reasoning)) &&
            (r.model === undefined || typeof r.model === "string") &&
            (r.effort === undefined || typeof r.effort === "string"),
        ))) &&
    (t.results === undefined ||
      (Array.isArray(t.results) &&
        t.results.every(
          (r) =>
            r &&
            typeof r.name === "string" &&
            (r.input === undefined || typeof r.input === "string") &&
            (r.bytes === undefined || count(r.bytes)),
        ))) &&
    (t.model === undefined || typeof t.model === "string") &&
    count(t.start) &&
    t.start < 8640000000000000 &&
    (t.end === null || (count(t.end) && t.end >= t.start)) &&
    (t.tools === undefined ||
      (Array.isArray(t.tools) &&
        t.tools.every((n) => typeof n === "string"))) &&
    [t.calls, t.replies].every(count) &&
    typeof t.prompt === "string" &&
    typeof t.answer === "string" &&
    (t.usage === null ||
      (Array.isArray(t.usage) && t.usage.length === 4 && t.usage.every(count)))
  );
}
export function parseReport(raw: string): Report {
  const r = JSON.parse(raw);
  if (
    r?.version !== 1 ||
    typeof r.project !== "string" ||
    !Array.isArray(r.sessions) ||
    !r.sessions.every(
      (s: Conversation) =>
        s &&
        typeof s.host === "string" &&
        validSnapshot(s.snapshot) &&
        (s.key === undefined || typeof s.key === "string") &&
        (s.conflict === undefined || typeof s.conflict === "boolean") &&
        (s.observed === undefined || typeof s.observed === "boolean") &&
        Array.isArray(s.turns) &&
        s.turns.length &&
        s.turns.every(validTurn),
    )
  )
    throw Error("Invalid AIDE session report");
  return r;
}
export function totals(turns: Turn[]) {
  const sum: Counts = [0, 0, 0, 0];
  let measured = 0;
  for (const { usage } of turns)
    if (usage) {
      measured++;
      usage.forEach((n, i) => (sum[i] += n));
    }
  return { sum, measured };
}
export function histogram(turns: Turn[]) {
  const times = turns.map((t) => t.start);
  const start = Math.min(...times),
    end = Math.max(...times);
  const width = Math.max(1000, Math.ceil((end - start + 1) / 24000) * 1000);
  const bins = Array.from({ length: 24 }, (_, i) => ({
    time: start + i * width,
    indices: [] as number[],
  }));
  times.forEach((t, i) => {
    if (!turns[i].kind) bins[Math.floor((t - start) / width)].indices.push(i);
  });
  return { bins, width };
}

export function turnMatches(turns: Turn[], query: string) {
  const terms = query.toLowerCase().trim().split(/\s+/).filter(Boolean);
  const indices: number[] = [];
  turns.forEach((t, i) => {
    if (terms.length) {
      const text = [
        t.prompt,
        t.answer,
        t.model,
        t.kind,
        ...(t.tools ?? []),
        ...(t.results ?? []).map((r) => r.input),
        ...(t.requests ?? []).map((r) => r.effort),
      ]
        .join(" ")
        .toLowerCase();
      if (!terms.every((term) => text.includes(term))) return;
    }
    indices.push(i);
  });
  return indices;
}

export function turnPage(matches: number[], selected: number) {
  const size = 24;
  const offset = Math.max(0, matches.indexOf(selected));
  const start = offset - (offset % size);
  return {
    position: matches[offset],
    visible: matches.slice(start, start + size),
    start,
    previous: matches[start - size],
    next: matches[start + size],
  };
}
