/** Delivery position belongs to the adapter. Reasons describe what triggered it. */
export type InjectionChannel =
  "startup" | "system" | "prompt" | "tool" | "compaction" | "subagent";

export interface Delivery {
  channel: InjectionChannel;
  reason: string;
  /** Adapter evidence only. A harness can still alter the emitted message. */
  outcome?: "emitted" | "appended" | "failed";
  recordIds?: string[];
  deferredCount?: number;
  budgetBytes?: number;
}

export function deliveryAttributes(delivery: Delivery) {
  return {
    injection_channel: delivery.channel,
    injection_reason: delivery.reason,
    ...(delivery.outcome && { delivery_outcome: delivery.outcome }),
    ...(delivery.recordIds && {
      record_count: String(delivery.recordIds.length),
      record_ids: delivery.recordIds.join(","),
    }),
    ...(delivery.deferredCount !== undefined && {
      deferred_count: String(delivery.deferredCount),
    }),
    ...(delivery.budgetBytes !== undefined &&
      Number.isFinite(delivery.budgetBytes) && {
        budget_bytes: String(delivery.budgetBytes),
      }),
  };
}

/** Compare AIDE's own ordered blocks, without logging text or claiming a provider miss. */
export class PrefixMonitor {
  private previous?: string[];

  observe(blocks: string[]): Record<string, string> {
    const before = this.previous;
    this.previous = blocks.slice();
    if (!before) return { prefix_status: "initial" };
    const first = blocks.findIndex((block, i) => block !== before[i]);
    if (first < 0 && blocks.length === before.length)
      return { prefix_status: "stable" };
    return {
      prefix_status: "changed",
      first_changed_block: String(first < 0 ? blocks.length : first),
    };
  }
}
