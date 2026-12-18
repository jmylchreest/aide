import { mergeObserveEvents } from "./observe-groups";
import type { ObserveEventItem } from "./types";

// The store's until bound is inclusive. Preserve its nanosecond timestamp
// verbatim and deduplicate the shared boundary by event ID.
export function historyPage(
  current: ObserveEventItem[],
  page: ObserveEventItem[],
  limit: number,
) {
  const rows = mergeObserveEvents(current, page, current.length + page.length);
  const status =
    page.length < limit
      ? "end"
      : rows.length === current.length
        ? "stalled"
        : "more";
  return { rows, status } as const;
}
