import { deliveryAttributes, type InjectionChannel } from "./injection.js";
import { recordObserveEvent, type ObserveBatchEvent } from "./read-tracking.js";
import type { ContextFetchFailure } from "./types.js";

// A failed read has no source text or delivery receipt. Keep it out of source
// accounting while making it visible alongside the session's injections.
export function contextFetchFailureEvent(
  failure: ContextFetchFailure,
  session: string | undefined,
  channel: InjectionChannel,
): ObserveBatchEvent {
  return {
    kind: "injection",
    category: "inject",
    name: "context-fetch",
    subtype: "failure",
    session,
    tokens: 0,
    attrs: {
      ...deliveryAttributes({ channel, reason: "context-fetch", outcome: "failed" }),
      fetch_command: failure.command,
      fetch_reason: failure.reason,
      fetch_elapsed_ms: String(failure.elapsedMs),
      fetch_timeout_ms: String(failure.timeoutMs),
    },
  };
}

export function reportContextFailure(
  binary: string,
  root: string,
  session: string | undefined,
  channel: InjectionChannel,
) {
  return (failure: ContextFetchFailure) => {
    try {
      recordObserveEvent(binary, root, contextFetchFailureEvent(failure, session, channel));
    } catch {
      // A failed observation must not interfere with reuse of cached guidance.
    }
  };
}
