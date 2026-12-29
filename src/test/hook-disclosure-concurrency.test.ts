import { spawnSync } from "node:child_process";
import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  readdirSync,
  rmSync,
  utimesSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { afterEach, beforeEach, expect, it } from "vitest";
import { HookDisclosure } from "../core/hook-disclosure.js";
import type { DeliveryState } from "../core/context-delivery.js";
import type { MemoryInjection } from "../core/types.js";

let root: string;
const hook = () => new HookDisclosure(root, "codex", "session");

function snapshot(revision = "old"): MemoryInjection {
  return {
    brief: true,
    static: {
      global: [],
      project: ["preview"],
      decisions: [`**runtime**: Use ${revision}.`],
    },
    dynamic: { sessions: [] },
    sources: [
      {
        kind: "decision",
        scope: "project",
        id: "runtime",
        name: "runtime",
        content: `Use ${revision}.`,
        revision,
      },
      {
        kind: "memory",
        scope: "project",
        id: "m1",
        name: "history",
        content: "preview",
      },
    ],
  };
}

function statePath() {
  const dir = join(root, ".aide", "state");
  const file = readdirSync(dir).find((f) => f.endsWith("-state.json"))!;
  return join(dir, file);
}

function state(): DeliveryState {
  return JSON.parse(readFileSync(statePath(), "utf8")).delivery;
}

function memory(observer: HookDisclosure) {
  observer.lookup(
    "mcp__aide__memory_get",
    { id: "m1" },
    JSON.stringify({ id: "m1", content: "full record" }),
  );
}

function decision(observer: HookDisclosure) {
  observer.lookup(
    "mcp__aide__decision_get",
    { topic: "runtime", effective: true },
    "- **runtime** (local project rule) — Use old.\n\n## Ranking\n\n- runtime (project, local) — included, scope tier 4",
  );
}

beforeEach(() => {
  root = mkdtempSync(join(tmpdir(), "aide-disclosure-"));
  mkdirSync(join(root, ".aide", "state"), { recursive: true });
  hook().start(snapshot(), "window").acknowledge();
});
afterEach(() => rmSync(root, { recursive: true, force: true }));

it.each(["lookup", "prompt"])(
  "preserves both updates when %s finishes first",
  (first) => {
    const observer = hook();
    const prompt = hook().prepare(snapshot("new"), "")!;
    expect(prompt.text).toContain("Use new.");
    if (first === "lookup") memory(observer);
    prompt.acknowledge();
    if (first === "prompt") memory(observer);
    expect(hook().prepare(snapshot("new"), "")?.text).toBe("");
    expect(state().turn).toBe(2);
    expect(
      Object.values(state().records).find((r) => r.kind === "preview")?.depth,
    ).toBe("full");
  },
);

it("retains distinct and repeated lookups from the same starting window", () => {
  const observers = [hook(), hook(), hook()];
  memory(observers[0]);
  decision(observers[1]);
  memory(observers[2]);
  const records = Object.values(state().records);
  expect(records.find((r) => r.kind === "decision")).toMatchObject({
    depth: "full",
    count: 2,
  });
  expect(records.find((r) => r.kind === "preview")).toMatchObject({
    depth: "full",
    count: 3,
  });
});

it("rejects a lookup for a superseded revision or a previous window", () => {
  const observer = hook();
  hook().prepare(snapshot("new"), "")!.acknowledge();
  decision(observer);
  expect(
    Object.values(state().records).find((r) => r.kind === "decision")?.depth,
  ).toBe("rule");
  const late = hook();
  hook().start(snapshot("new"), "replacement").acknowledge();
  memory(late);
  expect(
    Object.values(state().records).find((r) => r.kind === "preview")?.depth,
  ).toBe("preview");
});

it("does not let a late prompt recreate state after returning to complete mode", () => {
  const late = hook().prepare(snapshot("new"), "")!;
  const path = statePath();
  hook()
    .start({ ...snapshot(), brief: false })
    .acknowledge();
  late.acknowledge();
  expect(existsSync(path)).toBe(false);
});

it.each(["empty", "staged"])("recovers an abandoned %s lock", (stage) => {
  const lock = statePath() + ".lock";
  mkdirSync(lock);
  if (stage === "staged") {
    const dead = spawnSync(process.execPath, ["-e", ""]);
    expect(dead.status).toBe(0);
    writeFileSync(join(lock, dead.pid + "-abcd"), "partial");
  }
  utimesSync(lock, 1, 1);
  memory(hook());
  expect(existsSync(lock)).toBe(false);
  expect(
    Object.values(state().records).find((r) => r.kind === "preview")?.depth,
  ).toBe("full");
});
