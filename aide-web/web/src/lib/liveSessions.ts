import type { ObserveEventItem } from "./types";
import {
  totals,
  type Conversation,
  type Counts,
  type Turn,
} from "./sessionReport";

type Attrs = Record<string, string>;
type Reader = { name: string; source: string; output: string };
const readers: Record<string, Reader> = {
  codex: {
    name: "Codex",
    source: "codex.token_usage_record.v1",
    output: "output_tokens",
  },
  opencode: {
    name: "OpenCode",
    source: "opencode.step_finish.v1",
    output: "reported_output_tokens",
  },
};

function counter(raw: string | undefined) {
  if (!raw || !/^\d+$/.test(raw)) return;
  const n = Number(raw);
  if (Number.isSafeInteger(n)) return n;
}

function counts(a: Attrs, reader: Reader): Counts | undefined {
  const read = counter(a.cache_read_input_tokens);
  const write = counter(a.cache_write_input_tokens);
  const input = counter(a.uncached_input_tokens);
  const output = counter(a[reader.output]);
  if (
    a.usage_invalid ||
    read === undefined ||
    write === undefined ||
    input === undefined ||
    output === undefined
  )
    return;
  if (
    a.input_tokens !== undefined &&
    counter(a.input_tokens) !== read + write + input
  )
    return;
  if (
    a.total_tokens !== undefined &&
    counter(a.total_tokens) !== read + write + input + output
  )
    return;
  return [read, input, write, output];
}
function price(a: Attrs) {
  if (!a.cost_usd?.trim()) return;
  const n = Number(a.cost_usd);
  if (Number.isFinite(n) && n >= 0) return n;
}
const sum = (values: Counts) => values.reduce((a, b) => a + b, 0);

export function accounting(s: Conversation) {
  const { sum: mix } = totals(s.turns);
  const seen = sum(mix);
  const snapshot = s.snapshot;
  const partial = {
    seen,
    total: seen,
    gap: undefined,
    cost: undefined,
    mix,
    pricedGap: undefined,
  };
  if (!snapshot || s.conflict || snapshot.total < seen) return partial;
  if (snapshot.counts && snapshot.counts.some((n, i) => n < mix[i]))
    return partial;
  if (snapshot.total === seen && s.turns.some((t) => t.incomplete))
    return partial;
  const prices = s.turns.map((t) => t.cost);
  const observed = prices.reduce<number>((n, v) => n + (v ?? 0), 0);
  const delta =
    snapshot.cost !== undefined && prices.every((v) => v !== undefined)
      ? snapshot.cost - observed
      : undefined;
  return {
    seen,
    total: snapshot.total,
    gap: snapshot.total - seen,
    cost: snapshot.cost,
    mix: snapshot.counts ?? mix,
    pricedGap:
      delta !== undefined && delta >= -1e-10 ? Math.max(0, delta) : undefined,
  };
}

function conversation(key: string, reader: Reader, events: ObserveEventItem[]) {
  const result: Conversation = {
    host: reader.name,
    key,
    turns: [],
    observed: true,
  };
  const turns = new Map<string, Turn>();
  const seen = new Map<string, { fingerprint: string; turnId: string }>();
  const incomplete = new Set<string>();
  let latestStep = 0,
    snapshotTime = 0;
  for (const event of events
    .slice()
    .sort((a, b) => Date.parse(a.timestamp) - Date.parse(b.timestamp))) {
    const a = event.attrs!;
    const time = Date.parse(event.timestamp);
    if (!Number.isFinite(time)) continue;
    const values = counts(a, reader);
    if (
      a.host === "opencode" &&
      event.name === "usage_snapshot" &&
      a.usage_source === "opencode.session.v2"
    ) {
      if (time >= snapshotTime) {
        snapshotTime = time;
        result.snapshot = values
          ? { counts: values, total: sum(values), cost: price(a) }
          : undefined;
      }
      continue;
    }
    if (event.name !== "model_usage" || a.usage_source !== reader.source)
      continue;
    if (!a.usage_id) {
      result.conflict = true;
      incomplete.add(a.turn_id || "");
      continue;
    }
    const fingerprint = JSON.stringify([
      values,
      price(a),
      a.turn_id,
      a.session_total_tokens,
    ]);
    const id = a.turn_id || "";
    const previous = seen.get(a.usage_id);
    if (previous) {
      if (previous.fingerprint !== fingerprint) {
        result.conflict = true;
        incomplete.add(previous.turnId);
        incomplete.add(id);
      }
      continue;
    }
    seen.set(a.usage_id, { fingerprint, turnId: id });
    if (!values) {
      result.conflict = true;
      incomplete.add(id);
      continue;
    }
    latestStep = Math.max(latestStep, time);
    const thread = counter(a.session_total_tokens);
    if (a.host === "codex" && thread !== undefined && time >= snapshotTime) {
      result.snapshot = { total: thread };
      snapshotTime = time;
    }
    // Without a prompt ID we can report responses, never infer a turn by proximity.
    const turn: Turn = turns.get(id) ?? {
      key: id,
      start: time,
      end: null,
      calls: 0,
      replies: 0,
      usage: [0, 0, 0, 0],
      prompt: "",
      answer: "",
      kind: id ? undefined : "unlinked",
    };
    turn.start = Math.min(turn.start, time);
    values.forEach((v, i) => {
      turn.usage![i] += v;
    });
    const cost = price(a);
    turn.cost =
      cost !== undefined && (turn.cost !== undefined || turn.replies === 0)
        ? (turn.cost ?? 0) + cost
        : undefined;
    const model = [a.provider, a.model].filter(Boolean).join("/");
    (turn.requests ??= []).push({
      usage: values,
      cost,
      model,
      reasoning: counter(a.reasoning_output_tokens),
      effort: a.reasoning_effort,
    });
    if (model)
      turn.model =
        turn.model && turn.model !== model ? "Multiple models" : model;
    turn.replies++;
    turns.set(id, turn);
  }
  // A bad request can arrive before or after the usable records for a turn.
  for (const id of incomplete) {
    const turn = turns.get(id);
    if (!turn) continue;
    turn.incomplete = true;
    delete turn.cost;
  }
  if (latestStep > snapshotTime) result.snapshot = undefined;
  result.turns = [...turns.values()].sort((a, b) => a.start - b.start);
  return result;
}
export function sessionsFromEvents(events: ObserveEventItem[]) {
  const grouped = new Map<string, ObserveEventItem[]>();
  for (const e of events) {
    const host = e.attrs?.host;
    if (
      !host ||
      !Object.hasOwn(readers, host) ||
      !e.session_id ||
      e.kind !== "session" ||
      !["model_usage", "usage_snapshot"].includes(e.name)
    )
      continue;
    const key = host + "/" + e.session_id;
    const rows = grouped.get(key) ?? [];
    rows.push(e);
    grouped.set(key, rows);
  }
  return [...grouped]
    .map(([key, rows]) => conversation(key, readers[rows[0].attrs!.host], rows))
    .filter((s) => s.turns.length > 0);
}
