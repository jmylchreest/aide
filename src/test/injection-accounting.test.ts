import { PrefixMonitor } from "../core/injection.js";
import { describe, expect, it, vi } from "vitest";

vi.mock("child_process", () => ({ execFileSync: vi.fn() }));
vi.mock("../lib/background-observability.js", () => ({ enqueueObservation: vi.fn(() => true) }));
import { enqueueObservation } from "../lib/background-observability.js";
import {
  injectionBatchEvent,
  loomProvenance,
  loomPreviewPrivate,
  emitInjectionEvent,
  recordObserveEventsBatch,
} from "../core/read-tracking.js";

describe("prepared context accounting", () => {
  for (const host of ["claude-code", "codex", "opencode"]) {
    it("records Loom provenance and accounting while omitting personal text", () => {
    const source = {
      id: "decision-topic", kind: "decision" as const, scope: "project" as const,
      name: "decision-topic", content: "Private guidance.",
      loomOrigins: [
        { source_id: "team-guide", scope: "team", weight_modifier: 3, hash: "hash-1" },
        { source_id: "personal-decisions:work", store_id: "work", scope: "personal", project_tags: ["project:aide"], weight_modifier: 0, hash: "hash-2" },
      ],
    };
    const provenance = loomProvenance(source, 2);
    const event = injectionBatchEvent({
      source: "session-start", subtype: source.kind, content: source.content,
      redactPreview: loomPreviewPrivate(source),
      attrs: { content_preview: source.content, loom_provenance: JSON.stringify([provenance]) },
    });
    expect(event.attrs?.content_preview).toBeUndefined();
    expect(event.attrs?.content_preview_redacted).toBe("true");
    expect(event.attrs?.payload_bytes).toBe("17");
    expect(JSON.parse(event.attrs?.loom_provenance ?? "[]")[0]).toMatchObject({
      position: 3, record_id: "decision-topic", origins: source.loomOrigins,
    });
  });

  it(`measures exact UTF-8 source content for ${host}, not its preview`, () => {
      const content = "é🦊".repeat(1000);
      const event = injectionBatchEvent({
        source: "test",
        subtype: "memory",
        content,
        sessionId: "s",
        attrs: { host },
      });
      expect(event.tokens).toBeUndefined();
      expect(event.attrs).toMatchObject({
        accounting_version: "1",
        observation_stage: "aide_context",
        content_boundary: "source_text",
        payload_bytes: String(Buffer.byteLength(content, "utf8")),
        host,
      });
      expect(event.attrs?.content_preview?.length).toBeLessThan(content.length);
      expect(event.session).toBe("s");
    });
  }
  it("preserves measured empty content and protects accounting fields from metadata overrides", () => {
    const event = injectionBatchEvent({
      source: "test",
      subtype: "memory",
      content: "",
      attrs: {
        accounting_version: "legacy",
        observation_stage: "host_result",
        payload_bytes: "99",
        content_boundary: "appended_text",
        source_id: "memory-id",
      },
    });
    expect(event.attrs).toMatchObject({
      accounting_version: "1",
      observation_stage: "aide_context",
      payload_bytes: "0",
      content_boundary: "source_text",
      source_id: "memory-id",
    });
    expect(event.session).toBeUndefined();
  });
  it("uses the same measured fields in individual and batch emitters", () => {
    const opts = {
      source: "test",
      subtype: "skill",
      content: "漢字",
      sessionId: "s",
    };
    emitInjectionEvent("aide", "/project", opts);
    const queued = () => {
      const task = vi.mocked(enqueueObservation).mock.calls.at(-1)![0];
      expect(task).toMatchObject({ kind: "command", binary: "aide", cwd: "/project", args: ["observe", "record", "--stdin"] });
      return JSON.parse((task as { input: string }).input);
    };
    const first = queued();
    expect(first.attrs).toMatchObject({ payload_bytes: "6", observation_stage: "aide_context" });
    expect(Number.isFinite(Date.parse(first.ts))).toBe(true);
    const event = injectionBatchEvent(opts);
    recordObserveEventsBatch("aide", "/project", [event]);
    expect(queued()).toMatchObject(event);
  });
});

it("locates a changed or removed system block without retaining caller mutations", () => {
  const monitor = new PrefixMonitor();
  const blocks = ["welcome", "skill"];
  expect(monitor.observe(blocks).prefix_status).toBe("initial");
  expect(monitor.observe(blocks).prefix_status).toBe("stable");
  blocks.pop();
  expect(monitor.observe(blocks)).toEqual({ prefix_status: "changed", first_changed_block: "1" });
  expect(monitor.observe([]).first_changed_block).toBe("0");
  const event = injectionBatchEvent({
    source: "skill-injector", subtype: "skill", content: "x",
    delivery: { channel: "prompt", reason: "match" },
  });
  expect(event.attrs).toMatchObject({ injection_channel: "prompt", injection_reason: "match" });
});
