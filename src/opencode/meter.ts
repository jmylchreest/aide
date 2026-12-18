import { openCodeUsageEvent } from "../core/model-usage.js";
import type { ObserveBatchEvent } from "../core/read-tracking.js";
import type { V2Event } from "./v2-types.js";

function key(value: unknown) {
  if (typeof value !== "string" || value.length > 512 || value.trim() !== value) {
    return "";
  }
  for (const char of value) {
    if (char.charCodeAt(0) < 32) return "";
  }
  return value;
}

/** Scoped to one plugin location. Pin the prompt at step start so a queued
 * follow-up cannot relabel an already running response. */
export class OpenCodeMeter {
  private calls = new Map<string, Map<string, string>>();

  current(session: string) {
    return this.prompts.get(session) || undefined;
  }

  beginCall(session: string, id: string) {
    const turn = this.current(session);
    if (!turn || !key(id)) return;
    const calls = this.calls.get(session) ?? new Map<string, string>();
    calls.set(id, turn);
    this.calls.set(session, calls);
  }

  endCall(session: string, id: string) {
    const calls = this.calls.get(session);
    const turn = calls?.get(id);
    calls?.delete(id);
    return turn;
  }

  private prompts = new Map<string, string>();
  private steps = new Map<string, Map<string, Record<string, string>>>();

  prompt(session: string, message: string) {
    this.prompts.set(session, key(message));
  }

  clear(session: string) {
    this.calls.delete(session);
    this.prompts.delete(session);
    this.steps.delete(session);
  }

  observe(session: string, event: V2Event): ObserveBatchEvent | undefined {
    const data = event.data ?? {};
    const id = key(data.assistantMessageID);
    if (event.type === "session.step.started" && id) {
      const model = data.model as Record<string, unknown> | undefined;
      const attrs: Record<string, string> = {};
      const turn = this.prompts.get(session);
      if (turn) attrs.turn_id = turn;
      if (key(model?.id)) attrs.model = key(model?.id);
      if (key(model?.providerID)) attrs.provider = key(model?.providerID);
      const pending = this.steps.get(session) ?? new Map();
      pending.set(id, attrs);
      this.steps.set(session, pending);
      return;
    }
    const snapshot = event.type === "session.usage.updated";
    if (!snapshot && (event.type !== "session.step.ended" || !id)) return;
    const attrs = this.steps.get(session)?.get(id);
    if (!snapshot) this.steps.get(session)?.delete(id);
    // Reuse the step counter validation, but never publish a cumulative
    // observation under model_usage, which is additive across response IDs.
    const identity = snapshot ? "snapshot" : id;
    const usage = openCodeUsageEvent({
      type: "step-finish",
      sessionID: session,
      id: identity,
      messageID: identity,
      tokens: data.tokens,
    });
    if (!usage?.attrs) return;
    const fields = usage.attrs;
    if (snapshot) {
      usage.name = "usage_snapshot";
      delete fields.model_usage_version;
      delete fields.usage_id;
      fields.usage_source = "opencode.session.v2";
    } else if (attrs) Object.assign(fields, attrs);
    if (
      typeof event.created === "number" &&
      Number.isSafeInteger(event.created) &&
      event.created > 0 &&
      event.created < 8640000000000000
    ) {
      usage.ts = new Date(event.created).toISOString();
      fields.usage_time_basis = "source";
      fields.usage_source_time = usage.ts;
    }
    if (
      typeof data.cost === "number" &&
      Number.isFinite(data.cost) &&
      data.cost >= 0
    )
      fields.cost_usd = String(data.cost);
    return usage;
  }
}
