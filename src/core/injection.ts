/** Delivery position belongs to the adapter. Reasons describe what triggered it. */
export type InjectionChannel = "startup" | "system" | "prompt" | "tool" | "compaction" | "subagent";

export interface Delivery {
  channel: InjectionChannel;
  reason: string;
}

export function deliveryAttributes(delivery: Delivery) {
  return { injection_channel: delivery.channel, injection_reason: delivery.reason };
}

/** Compare AIDE's own ordered blocks, without logging text or claiming a provider miss. */
export class PrefixMonitor {
  private previous?: string[];

  observe(blocks: string[]): Record<string, string> {
    const before = this.previous;
    this.previous = blocks.slice();
    if (!before) return { prefix_status: "initial" };
    const first = blocks.findIndex((block, i) => block !== before[i]);
    if (first < 0 && blocks.length === before.length) return { prefix_status: "stable" };
    return {
      prefix_status: "changed",
      first_changed_block: String(first < 0 ? blocks.length : first),
    };
  }
}
