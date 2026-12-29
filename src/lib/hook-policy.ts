/** These handlers report observations and never decide host behavior. */
export const BACKGROUND_HOOKS = new Set([
  "tool-tracker",
  "tool-observe",
  "post-tool-tracker",
  "usage-catchup",
  "session-summary",
  "reflect",
]);

export const BACKGROUND_HOOK_TIMEOUT_SECONDS = 15;

// Codex consumes a regex string without JS flags. Keep the dispatcher's
// case-insensitive checks identical for older wildcard registrations.
function toolNames(...names: string[]): RegExp {
  const alternatives = names
    .join("|")
    .replace(/[a-z]/g, (c) => `[${c}${c.toUpperCase()}]`);
  return new RegExp(`^(${alternatives})$`);
}

// Codex also matches Write/Edit aliases, but reports apply_patch on stdin.
export const PREVIOUS_PATCH_MATCHERS = new Map([
  ["write-guard", toolNames("write")],
  ["comment-checker", toolNames("write", "edit", "multiedit", "notebookedit")],
]);

export const CODEX_TOOL_MATCHERS = new Map([
  ["write-guard", toolNames("write", "apply_patch")],
  ["context-guard", toolNames("read")],
  ["search-enrichment", toolNames("grep")],
  [
    "comment-checker",
    toolNames("write", "edit", "multiedit", "notebookedit", "apply_patch"),
  ],
]);
