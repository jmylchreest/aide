import { afterEach, expect, it, vi } from "vitest";
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
  addedDependencies,
  dependencyAdvisory,
} from "../core/dependency-advisory.js";
import { listMemoriesJson } from "../core/memory-query.js";
import { incrementState } from "../core/aide-client.js";

vi.mock("../core/memory-query.js", () => ({ listMemoriesJson: vi.fn() }));
vi.mock("../core/aide-client.js", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../core/aide-client.js")>()),
  incrementState: vi.fn(),
}));
vi.mock("../lib/anchor.js", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../lib/anchor.js")>()),
  getAnchoredRoot: () => ({ anchor: { identity: { projectName: "sample" } } }),
}));
const dirs: string[] = [];
function fixture() {
  const dir = mkdtempSync(join(tmpdir(), "aide-manifest-"));
  // A shared temporary directory may itself be an AIDE project.
  mkdirSync(join(dir, ".aide"));
  dirs.push(dir);
  return dir;
}
afterEach(() => {
  for (const dir of dirs.splice(0))
    rmSync(dir, { recursive: true, force: true });
  vi.clearAllMocks();
});

it("distinguishes adding and removing a Cargo dependency from updating its version", () => {
  const cwd = fixture();
  const path = join(cwd, "Cargo.toml");
  const patch = (old: string, next: string) =>
    "*** Begin Patch\n*** Update File: Cargo.toml\n@@\n [dependencies]\n-" +
    old +
    "\n+" +
    next +
    "\n*** End Patch";
  const old = 'tower = "0.5"',
    next = 'kestrel-rs = "1"';
  writeFileSync(path, "[dependencies]\n" + old + "\n");
  expect([
    ...addedDependencies("apply_patch", { command: patch(old, next) }, cwd),
  ]).toEqual(["cargo:kestrel-rs"]);
  writeFileSync(path, "[dependencies]\n" + next + "\n");
  expect(
    addedDependencies("apply_patch", { command: patch(next, old) }, cwd).has(
      "cargo:kestrel-rs",
    ),
  ).toBe(false);
  expect(
    addedDependencies(
      "edit",
      { filePath: path, oldString: next, newString: 'kestrel-rs = "2"' },
      cwd,
    ).size,
  ).toBe(0);
});
it("matches resolved package identities only in dependency declarations", () => {
  const cwd = fixture();
  expect([
    ...addedDependencies(
      "write",
      {
        filePath: "package.json",
        content: JSON.stringify({
          scripts: { old: "npm install old" },
          devDependencies: { alias: "npm:@team/old@1", older: "^1" },
        }),
      },
      cwd,
    ),
  ]).toEqual(["npm:@team/old", "npm:older"]);
  expect([
    ...addedDependencies(
      "functions.apply_patch",
      "*** Begin Patch\n*** Add File: go.mod\n+module sample\n+require (\n+  example.org/old v1.2.0\n+)\n*** End Patch",
      cwd,
    ),
  ]).toEqual(["go:example.org/old"]);
  expect(
    addedDependencies(
      "Write",
      { file_path: "README.md", content: "npm install old" },
      cwd,
    ).size,
  ).toBe(0);
  expect(
    addedDependencies("Read", { file_path: "package.json" }, cwd).size,
  ).toBe(0);
});
it("returns the current project record once per session and ignores inactive or near matches", () => {
  const cwd = fixture();
  const args = {
    file_path: "package.json",
    content: '{"dependencies":{"old":"^1"}}',
  };
  const record = {
    category: "abandoned",
    content: "REASON: incompatible runtime. ALTERNATIVE: native API.",
    tags: ["project:sample", "package:npm:old"],
  };
  vi.mocked(listMemoriesJson).mockImplementation(() =>
    [
      { ...record, id: "1" },
      { ...record, id: "2", tags: ["project:elsewhere", "package:npm:old"] },
      { ...record, id: "3", tags: [...record.tags, "forget"] },
      { ...record, id: "4", tags: ["project:sample", "package:npm:older"] },
      { ...record, id: "5", tags: [...record.tags, "superseded"] },
    ].map((r) => ({
      ...r,
      content: r.id === "1" ? r.content : "incorrect match",
    })),
  );
  const seen = new Set<string>();
  vi.mocked(incrementState).mockImplementation((_b, _c, key, session) => {
    const id = session + key;
    if (seen.has(id)) return 2;
    seen.add(id);
    return 1;
  });
  const check = (session: string) =>
    dependencyAdvisory("Write", args, cwd, session, "aide");
  expect(check("a")).toContain(record.content);
  expect(check("a")).toBeUndefined();
  expect(check("b")).toContain(record.content);
  expect(listMemoriesJson).toHaveBeenCalledWith("aide", cwd, {
    category: "abandoned",
    tags: "project:sample",
    limit: -1,
  });
  vi.clearAllMocks();
  writeFileSync(join(cwd, "package.json"), args.content);
  expect(check("c")).toBeUndefined();
  expect(listMemoriesJson).not.toHaveBeenCalled();
});

it("ignores an absolute manifest path in another project", () => {
  const cwd = fixture();
  const other = fixture();
  expect(
    addedDependencies(
      "Write",
      {
        file_path: join(other, "package.json"),
        content: '{"dependencies":{"old":"1"}}',
      },
      cwd,
    ).size,
  ).toBe(0);
});
