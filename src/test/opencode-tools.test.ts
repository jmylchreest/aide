vi.mock("../lib/background-observability.js", () => ({ enqueueObservation: vi.fn(() => true) }));
import { enqueueObservation } from "../lib/background-observability.js";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { tmpdir } from "node:os";
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "fs";
import { join } from "path";

vi.mock("child_process", () => ({ execFileSync: vi.fn(() => "") }));
vi.mock("../core/mcp-sync.js", () => ({ syncMcpServers: vi.fn() }));
vi.mock("../core/session-init.js", async (original) => ({
  ...(await original<object>()),
  ensureDirectories: vi.fn(),
  loadConfig: () => ({}),
  cleanupStaleStateFiles: vi.fn(),
  resetHudState: vi.fn(),
  runSessionInit: () => null,
  getProjectName: () => "test",
}));
vi.mock("../core/aide-client.js", async (original) => ({
  ...(await original<object>()),
  findAideBinary: () => "aide",
  getState: () => null,
  setState: vi.fn(),
}));
import { createHooks } from "../opencode/hooks.js";
import { normaliseTool } from "../opencode/core/tools.js";
import type { OpenCodeClient, OpenCodeToolResult } from "../opencode/types.js";

const FIXTURES = join(__dirname, "fixtures", "opencode");
const fixture = <T>(host: "v1" | "v2", name: string): T =>
  JSON.parse(readFileSync(join(FIXTURES, host, name), "utf8")) as T;

type V1Before = {
  input: { tool: string; sessionID: string; callID: string };
  output: { args: Record<string, unknown> };
};
type V2Call = { tool: string; id: string; input: Record<string, unknown> };

const v1Before = fixture<V1Before[]>("v1", "hook_tool.execute.before.json");
const v2Before = fixture<V2Call[]>("v2", "hook_tool.execute.before.json");
const byTool = <T>(xs: T[], pick: (x: T) => string, name: string): T =>
  xs.find((x) => pick(x) === name)!;

describe("normaliseTool", () => {
  it("V1 bash → Bash with command", () => {
    const c = byTool(v1Before, (x) => x.input.tool, "bash");
    const t = normaliseTool(c.input.tool, c.output.args);
    expect(t).toMatchObject({ raw: "bash", name: "Bash", command: "echo PROBE_ENV=$PROBE_ENV" });
  });

  it("V1 read {filePath} → Read with file_path", () => {
    const c = byTool(v1Before, (x) => x.input.tool, "read");
    const t = normaliseTool(c.input.tool, c.output.args);
    expect(t.name).toBe("Read");
    expect(t.filePath).toBe("/nonexistent/probe-missing.txt");
    expect(t.args.file_path).toBe("/nonexistent/probe-missing.txt");
  });

  // V1 edit/write schemas (not exercised by the probe's fake model).
  it.each([
    ["edit", "Edit", { filePath: "/w/a.ts", oldString: "a", newString: "b" }],
    ["write", "Write", { filePath: "/w/b.ts", content: "x" }],
    ["multiedit", "MultiEdit", { filePath: "/w/c.ts", edits: [] }],
  ])("V1 %s → %s with file_path", (raw, name, args) => {
    const t = normaliseTool(raw, args);
    expect(t.name).toBe(name);
    expect(t.filePath).toBe(args.filePath);
    expect(t.args.file_path).toBe(args.filePath);
  });

  it("V2 shell → Bash with command", () => {
    const c = byTool(v2Before, (x) => x.tool, "shell");
    const t = normaliseTool(c.tool, c.input);
    expect(t).toMatchObject({ raw: "shell", name: "Bash", command: "echo PROBE_ENV=$PROBE_ENV" });
  });

  it("V2 read {path} → Read with file_path", () => {
    const c = byTool(v2Before, (x) => x.tool, "read");
    const t = normaliseTool(c.tool, c.input);
    expect(t.name).toBe("Read");
    expect(t.filePath).toBe("/nonexistent/probe-missing.txt");
  });

  it("does not treat grep/glob `path` (a directory) as a file", () => {
    const t = normaliseTool("grep", { pattern: "x", path: "/w/src" });
    expect(t.name).toBe("Grep");
    expect(t.filePath).toBeUndefined();
    expect(t.args.file_path).toBeUndefined();
  });

  it("never mutates the host's args", () => {
    const args = { filePath: "/w/a.ts" };
    normaliseTool("read", args);
    expect(args).toEqual({ filePath: "/w/a.ts" });
  });

  it("passes unknown tools through unchanged", () => {
    expect(normaliseTool("aide_memory_search", {}).name).toBe("aide_memory_search");
    expect(normaliseTool("constructor", {}).name).toBe("constructor");
    expect(normaliseTool("__proto__", {}).name).toBe("__proto__");
  });
});

describe("V1 tool hooks record normalised tool info", () => {
  beforeEach(() => vi.mocked(enqueueObservation).mockClear());

  const calls = (kind: string) =>
    vi
      .mocked(enqueueObservation)
      .mock.calls.map(([job]) => job as unknown as Record<string, unknown>)
      .filter((job) => job.kind === kind);

  it("tool.execute.before captures command (bash) and file path (read)", async () => {
    const hooks = await createHooks("/tmp", "/tmp", {} as OpenCodeClient);
    for (const c of v1Before) {
      await hooks["tool.execute.before"]!(c.input, { args: { ...c.output.args } });
    }
    const infos = calls("tool-start").map((j) => j.info as Record<string, unknown>);
    expect(infos).toEqual([
      expect.objectContaining({
        toolName: "Bash",
        toolInput: expect.objectContaining({ command: "echo PROBE_ENV=$PROBE_ENV" }),
      }),
      expect.objectContaining({
        toolName: "Read",
        toolInput: expect.objectContaining({ file_path: "/nonexistent/probe-missing.txt" }),
      }),
    ]);
  });

  it("tool.execute.before leaves the host's args untouched", async () => {
    const hooks = await createHooks("/tmp", "/tmp", {} as OpenCodeClient);
    const c = byTool(v1Before, (x) => x.input.tool, "read");
    const output = { args: { ...c.output.args } };
    await hooks["tool.execute.before"]!(c.input, output);
    expect(output.args).toEqual(c.output.args);
  });

  it.each(["bash", "shell"])("records %s with its host spelling and Bash classification", async (tool) => {
    const hooks = await createHooks("/tmp", "/tmp", {} as OpenCodeClient);
    await hooks["tool.execute.after"]!(
      { tool, sessionID: "ses_1", callID: "call_1", args: { command: "pwd" } },
      { title: "", output: "/tmp", metadata: { exit: 0 } },
    );
    expect(calls("command")).toContainEqual(expect.objectContaining({
      args: expect.arrayContaining(["--name=Bash", `--attr=raw_tool=${tool}`]),
    }));
  });

  it("attributes shell reads to the execution directory when identical files exist", async () => {
    const root = mkdtempSync(join(tmpdir(), "aide-shell-"));
    const location = join(root, "sub");
    const nested = join(location, "nested");
    try {
      mkdirSync(nested, { recursive: true });
      const output = "same contents\n";
      for (const directory of [root, location, nested]) {
        writeFileSync(join(directory, "notes.txt"), output);
      }
      const hooks = await createHooks(root, root, {} as OpenCodeClient, undefined, { toolCwd: location });
      for (const [workdir, expected] of [
        [undefined, join("sub", "notes.txt")],
        ["nested", join("sub", "nested", "notes.txt")],
        [root, "notes.txt"],
      ] as const) {
        const args = Object.freeze({ command: "cat notes.txt", ...(workdir && { workdir }) });
        vi.mocked(enqueueObservation).mockClear();
        await hooks["tool.execute.after"]!(
          { tool: "shell", sessionID: "ses_1", callID: expected, args },
          { title: "", output, metadata: { exit: 0 } },
        );
        expect(calls("command")).toContainEqual(expect.objectContaining({
          args: expect.arrayContaining([
            "--attr=retrieval_status=full_file",
            `--attr=retrieval_target=${expected}`,
          ]),
        }));
      }
    } finally {
      rmSync(root, { recursive: true, force: true });
    }
  });

  it("tool.execute.after feeds partial memory for edit with the file path", async () => {
    const hooks = await createHooks("/tmp", "/tmp", {} as OpenCodeClient);
    const args = { filePath: "/tmp/x.ts", oldString: "a", newString: "café" };
    await hooks["tool.execute.after"]!(
      { tool: "edit", sessionID: "ses_1", callID: "call_1", args },
      { title: "", output: "ok", metadata: {} } as OpenCodeToolResult,
    );
    expect(calls("command")).toContainEqual(expect.objectContaining({
      args: expect.arrayContaining(["--name=Edit", "--attr=argument_bytes=5"]),
    }));
    expect(calls("partial-memory").map((j) => j.info)).toEqual([
      expect.objectContaining({ toolName: "Edit", filePath: "/tmp/x.ts" }),
    ]);
    expect(calls("tool-stats")).toEqual([expect.objectContaining({ tool: "Edit" })]);
  });
});
