import { aideWorkTool } from "./work-receipt.js";

function object(value: unknown): Record<string, unknown> | undefined {
  if (value && typeof value === "object" && !Array.isArray(value))
    return value as Record<string, unknown>;
}

// AIDE emits one text block. Only unwrap that shape and the native wrappers
// around it. A success flag alone cannot distinguish a lookup miss.
function lookupText(value: unknown, depth = 0): string | undefined {
  if (depth > 5) return;
  if (typeof value === "string") return value;
  if (Array.isArray(value))
    return value.length === 1 ? lookupText(value[0], depth + 1) : undefined;
  const record = object(value);
  if (!record) return;
  for (const r of [record, object(record.metadata)]) {
    if (
      r &&
      (r.isError ||
        r.is_error ||
        r.error ||
        r.truncated ||
        r.success === false ||
        r.status === "failed" ||
        r.status === "error")
    )
      return;
  }
  if (record.type !== undefined && record.type !== "text") return;
  return lookupText(
    record.output ?? record.content ?? record.result ?? record.text,
    depth + 1,
  );
}

/** Identify a full record seen at the host boundary, never a list or preview. */
export function disclosedLookup(
  tool: string,
  input: unknown,
  output: unknown,
): { kind: "decision" | "memory"; id: string } | undefined {
  const name =
    aideWorkTool(tool) ??
    /^mcp_aide_(decision_get|memory_get)$/.exec(tool)?.[1];
  if (name !== "decision_get" && name !== "memory_get") return;
  const args = object(input);
  if (!args) return;
  const id = name === "decision_get" ? args.topic : args.id;
  if (typeof id !== "string" || !id.trim() || /[\r\n]/.test(id)) return;
  const text = lookupText(output);
  if (!text) return;

  if (name === "decision_get") {
    if (
      args.effective !== true ||
      (args.local !== undefined && args.local !== false)
    )
      return;
    // The Go effective view contains both an assessment and ranked sources.
    // Do not count a shadowed-only topic or an incomplete ranking as active.
    if (!text.startsWith(`- **${id}**`)) return;
    const ranking = text.split("\n## Ranking\n\n", 2)[1];
    if (
      ranking
        ?.split("\n")
        .some(
          (line) =>
            line.startsWith(`- ${id} (`) &&
            line.includes(") — included, scope tier "),
        )
    )
      return { kind: "decision", id };
    return;
  }

  try {
    const memory = object(JSON.parse(text));
    if (
      memory?.id === id &&
      typeof memory.content === "string" &&
      memory.content.trim()
    )
      return { kind: "memory", id };
  } catch {
    // Truncated payloads and error strings leave the preview eligible.
  }
}
