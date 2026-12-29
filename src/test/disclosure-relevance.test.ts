import { describe, expect, it } from "vitest";
import type { DecisionApplicability } from "../core/decision-context.js";
import { decisionRelevance } from "../core/disclosure-relevance.js";

describe("decision reminder evidence", () => {
  const topic = "cross-platform-compatibility";
  const scope: DecisionApplicability = {
    kind: "context",
    any_of: [
      { paths: ["scripts/*", "src/hooks/**/*.ts"] },
      { paths: ["Makefile", "package.json", "apps/admin panel/**"] },
    ],
  };

  const match = (prompt: string) => decisionRelevance(prompt, topic, scope);

  it("prefers a named decision, then its phrase, then a matching repository path", () => {
    const identifier = match("Check cross_platform_compatibility.");
    const phrase = match("Check cross-platform compatibility.");
    const file = match("Edit `src/hooks/start.ts`");
    expect(identifier).toBeGreaterThan(phrase);
    expect(phrase).toBeGreaterThan(file);
    expect(file).toBeGreaterThan(0);
  });

  it("ignores loose words, neighbouring identifiers and ambiguous single terms", () => {
    expect(match("Platform compatibility")).toBe(0);
    expect(match("cross-platform-compatibility-test")).toBe(0);
    expect(match("cross the platform to improve compatibility")).toBe(0);
    expect(decisionRelevance("Please run a test", "test")).toBe(0);
    expect(
      decisionRelevance("Look up the 'test' decision", "test"),
    ).toBeGreaterThan(0);
  });

  it.each([
    "./src/hooks/a/nested.ts:52",
    "src\\hooks\\start.ts",
    "scripts/build",
    "package.json",
    "`Makefile`",
    "`apps/admin panel/page.ts`",
  ])("recognises a repo-relative path in %s", (path) =>
    expect(match("Update (" + path + ").")).toBeGreaterThan(0),
  );

  it.each([
    "/src/hooks/a.ts",
    "../src/hooks/a.ts",
    "C:\\src\\hooks\\a.ts",
    "https://example.org/src/hooks/a.ts",
    "scripts/sub/build",
    "src/hooks-old/a.ts",
    "src/hooks/a.go",
  ])("avoids treating %s as a matching repo-relative path", (path) =>
    expect(match("See " + path)).toBe(0),
  );

  it("never parses a freeform applicability label as a path pattern", () => {
    expect(
      decisionRelevance("Edit src/hooks/a.ts", topic, "src/hooks/**"),
    ).toBe(0);
  });

  it("bounds prompt scanning and ignores patterns without specific evidence", () => {
    expect(match("x".repeat(8192) + " cross-platform-compatibility")).toBe(0);
    expect(
      decisionRelevance("Fix and/or simplify", topic, {
        kind: "context",
        any_of: [{ paths: ["**/*"] }],
      }),
    ).toBe(0);
  });
});
