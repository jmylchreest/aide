import { mkdtempSync, mkdirSync, realpathSync, rmSync, symlinkSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { HarnessInstructions } from "../core/harness-instructions.js";

describe("harness instruction evidence", () => {
  let root: string;
  let file: string;
  let state: HarnessInstructions;
  beforeEach(() => {
    root = mkdtempSync(join(tmpdir(), "aide-instructions-"));
    file = join(root, "CLAUDE.md");
    writeFileSync(file, "original");
    state = new HarnessInstructions({ harness: "claude-code", sessionId: "one", cwd: root }, join(root, "evidence"));
  });
  afterEach(() => rmSync(root, { recursive: true, force: true }));

  it("resolves aliases and drops edits, retargeted links and deletions", () => {
    const alias = join(root, "alias.md");
    symlinkSync(file, alias, "file");
    state.record(alias);
    expect(state.loadedPaths()).toEqual([realpathSync(file)]);
    const replacement = join(root, "other.md");
    writeFileSync(replacement, "other");
    rmSync(alias);
    symlinkSync(replacement, alias, "file");
    expect(state.loadedPaths()).toEqual([]);
    state.record(file);
    writeFileSync(file, "edited contents");
    expect(state.loadedPaths()).toEqual([]);
    state.record(file);
    rmSync(file);
    expect(state.loadedPaths()).toEqual([]);
  });

  it("keeps evidence scoped by harness, session, checkout and actor", () => {
    state.record(file);
    state.record("relative.md");
    const otherCwd = join(root, "other");
    mkdirSync(otherCwd);
    const scope = { harness: "claude-code", sessionId: "one", cwd: root };
    for (const other of [
      { ...scope, harness: "codex" },
      { ...scope, sessionId: "two" },
      { ...scope, actorId: "child" },
      { ...scope, cwd: otherCwd },
    ]) {
      expect(new HarnessInstructions(other, join(root, "evidence")).loadedPaths()).toEqual([]);
    }
    expect(state.loadedPaths()).toEqual([realpathSync(file)]);
  });

  it("emits each guidance revision once per context and resets session evidence", () => {
    expect(state.claim("source", "rule.md", "v1")).toBe(true);
    expect(state.claim("source", "rule.md", "v1")).toBe(false);
    expect(state.claim("source", "rule.md", "v2")).toBe(true);
    expect(state.claim("source", "rule.md", "v1")).toBe(true);
    state.record(file);
    const hash = "sha256:" + "a".repeat(64);
    state.saveContextHash(hash);
    expect(state.contextHash()).toBe(hash);
    state.reset();
    expect(state.contextHash()).toBeUndefined();
    expect(state.loadedPaths()).toEqual([]);
    expect(state.claim("source", "rule.md", "v1")).toBe(true);
  });
});
