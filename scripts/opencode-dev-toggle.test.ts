import { afterEach, beforeEach, expect, it } from "vitest";
import {
  mkdtempSync,
  mkdirSync,
  readFileSync,
  rmSync,
  writeFileSync,
  existsSync,
  symlinkSync,
} from "node:fs";
import { join } from "node:path";
import { tmpdir } from "node:os";
import { openCodeToggle } from "./opencode-dev-toggle.js";
import { mcpCommand, pluginSpec } from "../src/cli/config.js";

let root: string, repo: string, file: string;
const write = (data: unknown) => writeFileSync(file, JSON.stringify(data));
const read = () => JSON.parse(readFileSync(file, "utf8"));
beforeEach(() => {
  root = mkdtempSync(join(tmpdir(), "aide-toggle-"));
  repo = join(root, "dev checkout");
  mkdirSync(repo);
  file = join(root, "opencode.json");
});
afterEach(() => rmSync(root, { recursive: true, force: true }));

it.each([true, false])(
  "round trips mixed pins and options after checkout removal (v2=%s)",
  (v2) => {
    const before = {
      plugin: [
        ["other-aide-plugin", { other: true }],
        [pluginSpec("0.2.4"), { x: 1 }],
        "/other/src/opencode/index.ts",
      ],
      plugins: [{ package: pluginSpec("0.2.5"), options: { y: true } }],
      mcp: {
        aide: { command: mcpCommand("0.2.3"), enabled: false },
        servers: { aide: { command: mcpCommand("0.2.5"), disabled: true } },
      },
    };
    write(before);
    expect(openCodeToggle(file, repo, "status")).toBe("prod");
    openCodeToggle(file, repo, "dev", v2);
    openCodeToggle(file, repo, "dev", v2);
    const changed = read();
    expect(changed.plugin[1][0]).toBe(
      join(repo, v2 ? "packages/opencode-plugin" : "src/opencode/index.ts"),
    );
    expect(changed.plugins[0].package).toBe(
      join(repo, "packages/opencode-plugin"),
    );
    expect(changed.mcp.servers.aide.command).toEqual([
      "bun",
      join(repo, "bin/aide-wrapper.ts"),
      "mcp",
    ]);
    expect(() => openCodeToggle(file, root, "dev")).toThrow("belongs to");
    rmSync(repo, { recursive: true });
    openCodeToggle(file, root, "prod");
    expect(read()).toEqual(before);
    expect(existsSync(file + ".aide-dev.json")).toBe(false);
  },
);

it("preserves custom commands and upgrades made during development", () => {
  const custom = ["my-runner", "mcp"];
  write({
    plugins: [pluginSpec("0.2.3")],
    mcp: { servers: { aide: { command: custom } } },
  });
  openCodeToggle(file, repo, "dev");
  const updated = read();
  expect(updated.mcp.servers.aide.command).toEqual(custom);
  updated.plugins = [pluginSpec("0.2.5")];
  write(updated);
  openCodeToggle(file, repo, "prod");
  expect(read()).toEqual(updated);
});

it("leaves unrelated OpenCode installations byte-identical", () => {
  write({ plugin: ["some-aide-plugin", "/unrelated/src/opencode/index.ts"] });
  const initial = readFileSync(file, "utf8");
  openCodeToggle(file, repo, "dev");
  expect(readFileSync(file, "utf8")).toBe(initial);
  expect(existsSync(file + ".aide-dev.json")).toBe(false);
});

it("accepts the same checkout through a symlink", () => {
  const alias = join(root, "alias");
  symlinkSync(repo, alias, "dir");
  const before = { plugin: [pluginSpec("0.2.5")] };
  write(before);
  openCodeToggle(file, alias, "dev");
  openCodeToggle(file, repo, "prod");
  expect(read()).toEqual(before);
});
