import { describe, expect, it } from "vitest";
import { mkdtempSync, writeFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
  claudeUsageEvent,
  codexUsageEvent,
  openCodeUsageEvent,
  collectTranscriptUsage,
  createOpenCodeUsageRecorder,
} from "../core/model-usage.js";

const claude = (usage: unknown) => ({
  type: "assistant",
  sessionId: "s",
  timestamp: "2026-09-08T12:00:00Z",
  message: { id: "msg-1", model: "m", usage },
});
describe("host model usage observations", () => {
  it.each([
    "2026-02-30T12:00:00Z",
    "2026-09-08T12:00:00",
    "2026-09-08T24:00:00Z",
    "2026-09-08T12:00:00+24:00",
  ])("rejects malformed explicit source time %s", (timestamp) => {
    const observed = claudeUsageEvent(
      { ...claude({ input_tokens: 1 }), timestamp },
      "s",
    )!;
    expect(observed.attrs?.usage_invalid).toBe("1");
    expect(observed.attrs?.usage_source_time).toBeUndefined();
    expect(observed.ts).toBeUndefined();
  });
  it("preserves valid offsets and submillisecond source precision", () => {
    const timestamp = "2024-02-29T23:59:59.123456789+05:30";
    const observed = claudeUsageEvent(
      { ...claude({ input_tokens: 1 }), timestamp },
      "s",
    )!;
    expect(observed.ts).toBe(timestamp);
    expect(observed.attrs?.usage_source_time).toBe(timestamp);
    expect(observed.attrs?.usage_invalid).toBeUndefined();
  });
  it("retries failed OpenCode writes and retains conflicting revisions", () => {
    const batches: unknown[] = [];
    const record = createOpenCodeUsageRecorder((_binary, _cwd, events) => {
      batches.push(events);
      return batches.length !== 1;
    });
    const part = {
      id: "p",
      sessionID: "s",
      messageID: "m",
      type: "step-finish",
      tokens: { input: 1 },
    };
    record("bin", "/cwd", part); // failed
    record("bin", "/cwd", part); // retry succeeds
    record("bin", "/cwd", part); // same snapshot skipped
    record("bin", "/cwd", { ...part, tokens: { input: 2 } }); // conflict reaches store
    expect(batches).toHaveLength(3);
  });
  it("uses Codex per-response counters and ignores cumulative records", () => {
    const row = {
      type: "token_usage_record",
      payload: {
        thread_id: "s",
        response_id: "resp",
        usage: {
          input_tokens: 12,
          output_tokens: 8,
          reasoning_output_tokens: 3,
          total_tokens: 20,
          cached_input_tokens: 5,
        },
        thread_token_usage: { input_tokens: 999 },
      },
    };
    expect(codexUsageEvent(row, "s")?.attrs).toMatchObject({
      input_tokens: "12",
      output_tokens: "8",
      reasoning_output_tokens: "3",
      total_tokens: "20",
      cache_read_input_tokens: "5",
    });
    expect(codexUsageEvent(row, "other")).toBeNull();
    expect(codexUsageEvent({ ...row, type: "event_msg" }, "s")).toBeNull();
  });
  it("normalizes Claude disjoint inputs but omits placeholder output", () => {
    const e = claudeUsageEvent(
      claude({
        input_tokens: 10,
        cache_read_input_tokens: 20,
        cache_creation_input_tokens: 0,
        output_tokens: 1,
      }),
      "s",
    )!;
    expect(e.attrs).toMatchObject({
      input_tokens: "30",
      uncached_input_tokens: "10",
      cache_write_input_tokens: "0",
      usage_id: "msg-1",
      usage_time_basis: "source",
    });
    expect(e.attrs).not.toHaveProperty("output_tokens");
    expect(e.ts).toBe("2026-09-08T12:00:00Z");
  });
  it("ignores Claude synthetic transcript placeholders but preserves real zero usage", () => {
    // Claude Code emits this model marker when resuming a compacted session.
    const row = claude({
      input_tokens: 0,
      output_tokens: 0,
      cache_read_input_tokens: 0,
      cache_creation_input_tokens: 0,
    });
    expect(
      claudeUsageEvent(
        { ...row, message: { ...row.message, model: "<synthetic>" } },
        "s",
      ),
    ).toBeNull();
    expect(claudeUsageEvent(row, "s")?.attrs).toMatchObject({
      model: "m",
      input_tokens: "0",
      uncached_input_tokens: "0",
      cache_read_input_tokens: "0",
      cache_write_input_tokens: "0",
    });
  });
  it("does not substitute missing or invalid fields with zero", () => {
    const e = claudeUsageEvent(
      claude({
        input_tokens: 10,
        cache_read_input_tokens: -1,
        output_tokens: 0,
      }),
      "s",
    )!;
    expect(e.attrs).not.toHaveProperty("input_tokens");
    expect(e.attrs).not.toHaveProperty("cache_read_input_tokens");
    expect(e.attrs).not.toHaveProperty("cache_write_input_tokens");
    expect(e.attrs?.usage_invalid).toBe("1");
  });
  it("requires matching explicit session and stable response identity", () => {
    expect(claudeUsageEvent(claude({ input_tokens: 1 }), "other")).toBeNull();
    expect(
      claudeUsageEvent(
        { ...claude({ input_tokens: 1 }), message: { usage: {} } },
        "s",
      ),
    ).toBeNull();
    expect(claudeUsageEvent({ ...claude({}), type: "user" }, "s")).toBeNull();
  });
  it("records OpenCode per step with ambiguous output separate", () => {
    const e = openCodeUsageEvent({
      id: "part",
      sessionID: "session",
      messageID: "message",
      type: "step-finish",
      tokens: {
        input: 3,
        output: 6,
        reasoning: 2,
        cache: { read: 4, write: 0 },
        total: 15,
      },
    })!;
    expect(e.session).toBe("session");
    expect(e.attrs).toMatchObject({
      usage_id: "part",
      input_tokens: "7",
      reported_output_tokens: "6",
      reasoning_output_tokens: "2",
      usage_time_basis: "observed",
    });
    expect(e.attrs).not.toHaveProperty("output_tokens");
    expect(e.attrs).not.toHaveProperty("total_tokens");
    expect(
      openCodeUsageEvent({ type: "text", id: "p", sessionID: "s" }),
    ).toBeNull();
  });
  it("omits unsafe sums and invalid source timestamps", () => {
    const e = claudeUsageEvent(
      {
        ...claude({
          input_tokens: Number.MAX_SAFE_INTEGER,
          cache_read_input_tokens: 1,
          cache_creation_input_tokens: 0,
        }),
        timestamp: "bad",
      },
      "s",
    )!;
    expect(e.attrs).not.toHaveProperty("input_tokens");
    expect(e.ts).toBeUndefined();
    expect(e.attrs?.usage_time_basis).toBe("observed");
    expect(e.attrs?.usage_invalid).toBe("1");
  });
  it("bounds explicit transcript scanning and reports malformed records", () => {
    const dir = mkdtempSync(join(tmpdir(), "aide-usage-"));
    try {
      const path = join(dir, "transcript.jsonl");
      const line = JSON.stringify(claude({ input_tokens: 1 }));
      writeFileSync(path, line + "\nnot-json\n" + line + "\n");
      const all = collectTranscriptUsage(path, "claude-code", "s");
      expect(all.events).toHaveLength(2); // preserve revisions; store deduplicates identities
      expect(all.malformed).toBe(1);
      expect(all.status).toBe("partial");
      const limited = collectTranscriptUsage(path, "claude-code", "s", {
        maxBytes: Buffer.byteLength(line) + 1,
      });
      expect(limited.events).toHaveLength(1);
      expect(limited.limited).toBe(true);
      expect(limited.status).toBe("partial");
      expect(collectTranscriptUsage(dir, "claude-code", "s").status).toBe(
        "unavailable",
      );
    } finally {
      rmSync(dir, { recursive: true, force: true });
    }
  });
});

it("preserves Codex response and turn identity without adding thread totals", () => {
  const row = {
    type: "token_usage_record",
    payload: {
      thread_id: "s",
      response_id: "r",
      turn_id: "t",
      model: "astra",
      usage: {
        input_tokens: 12,
        cached_input_tokens: 8,
        cache_write_input_tokens: 0,
        output_tokens: 3,
      },
      thread_token_usage: { total_tokens: 55 },
    },
  };
  expect(codexUsageEvent(row, "s")?.attrs).toMatchObject({
    turn_id: "t",
    usage_id: "r",
    model: "astra",
    session_total_tokens: "55",
    input_tokens: "12",
  });
});
it("keeps v2 running totals separate from billable steps", async () => {
  const { OpenCodeMeter } = await import("../opencode/meter.js");
  const m = new OpenCodeMeter();
  const tokens = { input: 80, output: 12, cache: { read: 40, write: 0 } };
  m.prompt("s", "p");
  m.observe("s", {
    type: "session.step.started",
    data: {
      assistantMessageID: "a",
      model: { providerID: "local", id: "probe" },
    },
  });
  m.prompt("s", "next");
  const step = m.observe("s", {
    type: "session.step.ended",
    data: { assistantMessageID: "a", tokens, cost: 0.0003 },
  });
  expect(step?.attrs).toMatchObject({
    usage_id: "a",
    model: "probe",
    provider: "local",
    turn_id: "p",
    cost_usd: "0.0003",
  });
  const snap = m.observe("s", {
    type: "session.usage.updated",
    created: 1700000000000,
    data: { tokens, cost: 0.0003 },
  });
  expect(snap?.name).toBe("usage_snapshot");
  expect(snap?.attrs).toMatchObject({
    uncached_input_tokens: "80",
    cost_usd: "0.0003",
  });
  expect(snap?.attrs?.model_usage_version).toBeUndefined();
});

it("pins v2 tool ownership across a queued prompt and drops it after consumption", async () => {
  const { OpenCodeMeter } = await import("../opencode/meter.js");
  const meter = new OpenCodeMeter();
  meter.prompt("session", "first");
  meter.beginCall("session", "call");
  meter.prompt("session", "second");
  expect(meter.endCall("session", "call")).toBe("first");
  expect(meter.endCall("session", "call")).toBeUndefined();
  meter.clear("session");
  expect(meter.current("session")).toBeUndefined();
});

it("rejects control characters in OpenCode keys and keeps printable IDs", async () => {
  const { OpenCodeMeter } = await import("../opencode/meter.js");
  const meter = new OpenCodeMeter();
  for (const id of ["a\0b", "a\nb", "a\x1fb", " a", "a".repeat(513)]) {
    meter.prompt("session", id);
    expect(meter.current("session")).toBeUndefined();
  }
  for (const id of ["a b", "café", "a".repeat(512)]) {
    meter.prompt("session", id);
    expect(meter.current("session")).toBe(id);
  }
});

it("associates explicit Codex effort with its turn only", () => {
  const dir = mkdtempSync(join(tmpdir(), "aide-effort-"));
  try {
    const file = join(dir, "transcript.jsonl");
    const usage = (turn_id: string) => ({
      type: "token_usage_record",
      payload: { thread_id: "s", turn_id, response_id: turn_id, usage: { reasoning_output_tokens: 3 } },
    });
    const rows = [
      { type: "turn_context", payload: { turn_id: "one", effort: "high" } },
      usage("one"),
      { type: "event_msg", payload: { type: "task_started", turn_id: "two" } },
      { type: "response_item", payload: { type: "configuration_update", reasoning: { effort: "medium" } } },
      usage("two"), usage("three"),
    ];
    writeFileSync(file, rows.map(r => JSON.stringify(r)).join("\n")+"\n");
    const result = collectTranscriptUsage(file, "codex", "s");
    expect(result.events.map(e=>e.attrs?.reasoning_effort)).toEqual(["high","medium",undefined]);
  } finally {
    rmSync(dir, {recursive:true,force:true});
  }
});
