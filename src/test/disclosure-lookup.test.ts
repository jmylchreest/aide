import { describe, expect, it } from "vitest";
import { disclosedLookup } from "../core/disclosure-lookup.js";

const effective = { topic: "paths", effective: true };
const rule =
  "- **paths** (local project rule) — Use portable paths.\n\n## Ranking\n\n- paths (project, local) — included, scope tier 4, precedence 0, source modifier +0. active project decision.\n";
const memory = JSON.stringify({
  id: "m1",
  category: "decision",
  content: "Previous findings",
});
const block = (text: string) => ({ type: "text", text });

describe("confirmed AIDE lookups", () => {
  it.each([
    ["mcp__plugin_aide_aide__", [block(rule)]],
    ["mcp__aide__", { content: [block(rule)], isError: false }],
    ["aide_", { title: "", output: rule, metadata: {} }],
    ["mcp_aide_", rule],
  ] as const)(
    "credits a full effective decision from %s",
    (prefix, response) => {
      expect(
        disclosedLookup(prefix + "decision_get", effective, response),
      ).toEqual({
        kind: "decision",
        id: "paths",
      });
    },
  );

  it("recognises a personal-only assessment", () => {
    const personal = rule
      .replace(
        " (local project rule)",
        "\n  - Personal default (personal sources test)",
      )
      .replace("project, local", "personal, test");
    expect(disclosedLookup("aide_decision_get", effective, personal)).toEqual({
      kind: "decision",
      id: "paths",
    });
  });

  it("uses the requested memory ID even for memories categorised as decision", () => {
    expect(
      disclosedLookup(
        "mcp__aide__memory_get",
        { id: "m1" },
        {
          result: { content: [block(memory)] },
        },
      ),
    ).toEqual({ kind: "memory", id: "m1" });
  });

  it("ignores other servers, local-only requests, previews and mismatched topics", () => {
    for (const name of [
      "decision_get",
      "mcp__other__decision_get",
      "my_aide_decision_get",
      "mcp_aide_other_decision_get",
      "aide_decision_search",
    ]) {
      expect(disclosedLookup(name, effective, rule)).toBeUndefined();
    }
    for (const input of [
      undefined,
      {},
      { topic: "paths" },
      { ...effective, local: true },
      { ...effective, effective: "true" },
      { ...effective, topic: "path" },
    ]) {
      expect(disclosedLookup("aide_decision_get", input, rule)).toBeUndefined();
    }
    for (const result of [
      "No decision found for topic: paths\n",
      "- **paths** (local project rule) — Use portable paths.",
      rule.replace("- paths (", "- path ("),
      rule.replace("included,", "shadowed,"),
      rule.slice(0, rule.indexOf("scope tier")),
      { success: true },
    ]) {
      expect(
        disclosedLookup("aide_decision_get", effective, result),
      ).toBeUndefined();
    }
  });

  it("leaves failed, truncated and ambiguous lookups eligible for future delivery", () => {
    for (const result of [
      null,
      undefined,
      "not found",
      memory.slice(0, -1),
      JSON.stringify({ id: "m1", preview: "partial" }),
      JSON.stringify({ id: "m2", content: "different" }),
      { isError: true, content: [block(memory)] },
      { result: { is_error: true, content: [block(memory)] } },
      { status: "failed", output: memory },
      { output: memory, metadata: { truncated: true } },
      { error: "failed", content: [block(memory)] },
      { success: false, output: memory },
      { content: [block(memory), block("other")] },
      { content: [{ type: "image", text: memory }] },
    ]) {
      expect(
        disclosedLookup("aide_memory_get", { id: "m1" }, result),
      ).toBeUndefined();
    }
  });
});
