import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";
import { contextWindow } from "../core/context-window.js";
import { hookSkillClaims } from "../core/hook-skill-claims.js";
import { inMemoryClaims, planSkillInjection } from "../core/skill-injection.js";

vi.mock("../core/context-window.js", () => ({ contextWindow: vi.fn() }));

const skill = { name: "deploy", path: "deploy.md", triggers: ["deploy"], content: "Deploy carefully.".repeat(100) };
const window = { version: 1, id: "one", status: "active", continuity: "new", reason: "startup" } as const;
it("does not claim a skill when only its lookup hint fits beside a decision", () => {
  const claims = inMemoryClaims();
  const plan = (room: number) =>
    planSkillInjection("deploy", [skill], "codex", () => claims, () => room);
  expect(plan(100).text).toContain(skill.path);
  expect(plan(10).text).toBe("");
  expect(plan(4000).text).toContain(skill.content);
  expect(plan(4000).reused).toEqual([skill]);
});
let home: string;
afterEach(() => {
  vi.unstubAllEnvs();
  if (home) rmSync(home, { recursive: true, force: true });
});

describe.each(["claude-code", "codex"])("%s hook continuity", host => {
  it("persists fingerprints across hook instances and scopes them by actor, session and window", () => {
    home = mkdtempSync(join(tmpdir(), "aide-claim-"));
    vi.stubEnv("HOME", home);
    vi.stubEnv("USERPROFILE", home);
    const submit = (session = "one", actor = "parent") =>
      planSkillInjection("deploy", [skill], host, () => hookSkillClaims("aide", home, host, session, actor));
    vi.mocked(contextWindow).mockReturnValue(window);
    expect(submit().text).toContain(skill.content);
    expect(submit().text).not.toContain(skill.content);
    expect(submit("other").text).toContain(skill.content);
    expect(submit("one", "child").text).toContain(skill.content);
    vi.mocked(contextWindow).mockReturnValue({ ...window, status: "pending" });
    expect(submit().text).toContain(skill.content);
    vi.mocked(contextWindow).mockReturnValue({ ...window, id: "two" });
    expect(submit().text).toContain(skill.content);
    vi.mocked(contextWindow).mockReturnValue(null);
    expect(submit().text).toContain(skill.content);
  });
});

it("sends only changed bodies alongside reminders and keeps explicit requests intact", () => {
  const claims = inMemoryClaims();
  const changed = { ...skill, name: "release", path: "release.md", content: "new instructions" };
  const submit = (prompt: string) => planSkillInjection(prompt, [skill, changed], "opencode", () => claims);
  expect(submit("deploy").fresh).toHaveLength(2);
  changed.content = "updated instructions";
  const mixed = submit("deploy");
  expect(mixed.reused).toEqual([skill]);
  expect(mixed.text).toContain("updated instructions");
  expect(mixed.text).not.toContain(skill.content);
  expect(submit("/deploy").fresh).toHaveLength(2);
  const lookup = vi.fn();
  planSkillInjection("hello", [skill], "codex", lookup);
  expect(lookup).not.toHaveBeenCalled();
});
