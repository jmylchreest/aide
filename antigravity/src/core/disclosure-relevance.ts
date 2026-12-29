import type { DecisionApplicability } from "./decision-context.js";

// Use the same bounded wildcard matching on every host. A double star consumes
// whole path segments. A single star and question mark stay within one segment.
function matches(
  pattern: string[],
  value: string[],
  star: "*" | "**",
): boolean {
  const row = Array<boolean>(value.length + 1).fill(false);
  row[0] = true;
  for (const token of pattern) {
    if (token === star) {
      for (let i = 1; i < row.length; i++) row[i] ||= row[i - 1];
      continue;
    }
    for (let i = value.length; i > 0; i--) {
      const part = value[i - 1];
      row[i] =
        row[i - 1] &&
        (star === "**"
          ? matches([...token], [...part], "*")
          : token === "?" || part === token);
    }
    row[0] = false;
  }
  return row[value.length];
}

function mentionedPaths(prompt: string): string[][] {
  const paths: string[][] = [];
  for (const [token, code] of prompt.matchAll(
    /`([^`\n]+)`|[^\s`"'(){}[\],;<>]+/g,
  )) {
    if (token.length > 256 || (!code && !/[./]/.test(token))) continue;
    const path = (code ?? token)
      .replace(/\\/g, "/")
      .replace(/^\.\//, "")
      .replace(/(:\d+){0,2}[.!?]?$/, "");
    if (/[:*?]/.test(path)) continue;
    const parts = path.replace(/\/$/, "").split("/");
    if (parts.some((part) => !part || part === "." || part === "..")) continue;
    paths.push(parts);
    if (paths.length === 8) break;
  }
  return paths;
}

/** Rank evidence for a reminder only. Scope and precedence stay with the decision. */
export function decisionRelevance(
  prompt: string,
  topic: string,
  applicability?: DecisionApplicability,
): number {
  const sample = prompt.slice(0, 8192);
  const name = topic.trim().toLowerCase();
  if (!name || name.length > 160) return 0;
  const text = sample.toLowerCase();
  if (
    text.trim() === name ||
    ["`", "'", '"'].some((q) => text.includes(q + name + q))
  )
    return 3;
  const words = name.match(/[\p{L}\p{N}]+/gu) ?? [];
  if (words.length > 1) {
    const normalized =
      " " + text.replace(/[^\p{L}\p{N}_-]+/gu, " ").replaceAll("_", "-") + " ";
    if (normalized.includes(" " + words.join("-") + " ")) return 3;
    const phrase = words.join("[-_\\s]+");
    if (
      new RegExp(
        `(?<![\\p{L}\\p{N}_-])${phrase}(?![\\p{L}\\p{N}_-])`,
        "u",
      ).test(text)
    )
      return 2;
  }
  if (
    !applicability ||
    typeof applicability === "string" ||
    applicability.kind !== "context"
  )
    return 0;
  const paths = mentionedPaths(sample);
  if (!paths.length) return 0;
  let remaining = 24;
  for (const selector of applicability.any_of?.slice(0, 24) ?? []) {
    for (const pattern of selector.paths ?? []) {
      if (--remaining < 0) return 0;
      if (pattern.length > 256 || !/[\p{L}\p{N}]/u.test(pattern)) continue;
      const segments = pattern.replace(/^\.\//, "").split("/");
      if (paths.some((path) => matches(segments, path, "**"))) return 1;
    }
  }
  return 0;
}
