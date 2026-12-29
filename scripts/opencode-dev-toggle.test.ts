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
    expect(openCodeToggle(file, repo, "status")).toBe("mixed");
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
      join(repo, "bin", process.platform === "win32" ? "aide.exe" : "aide"),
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

it.each(["1", "2"])("switches V%s installer paths and recovers lost pins explicitly", (host) => {
  const dir = join(repo, "packages", "opencode-plugin");
  const plugin = host === "1" ? join(dir, "src/opencode/index.ts") : dir;
  const original = {
    plugin: [plugin],
    mcp: { aide: { command: ["bun", join(dir, "src/cli/index.ts"), "mcp"] } },
  };
  write(original);
  expect(openCodeToggle(file, repo, "status")).toBe("dev");
  expect(() => openCodeToggle(file, repo, "prod")).toThrow("--version");
  expect(read()).toEqual(original);
  openCodeToggle(file, repo, "prod", false, "0.4.4");
  expect(read()).toEqual({
    plugin: ["@jmylchreest/aide-plugin@0.4.4"],
    mcp: { aide: { command: ["bunx", "-y", "@jmylchreest/aide-plugin@0.4.4", "mcp"] } },
  });
});

it("keeps the backup until bare package references can be repaired", () => {
  write({ plugins: [pluginSpec()], mcp: { servers: { aide: { command: mcpCommand() } } } });
  openCodeToggle(file, repo, "dev", true);
  const previous = read();
  expect(() => openCodeToggle(file, repo, "prod")).toThrow("--version");
  expect(() => openCodeToggle(file, repo, "prod", true, "latest")).toThrow("resolved");
  expect(read()).toEqual(previous);
  expect(existsSync(file + ".aide-dev.json")).toBe(true);
  openCodeToggle(file, repo, "prod", true, "0.4.4");
  expect(openCodeToggle(file, repo, "status")).toBe("prod");
  expect(read().plugins).toEqual([pluginSpec("0.4.4")]);
  expect(read().mcp.servers.aide.command).toEqual(mcpCommand("0.4.4"));
});

it("repins mixed entries together on explicit prod override and preserves live options", () => {
  write({ plugin: [pluginSpec("0.4.2")], mcp: { aide: { command: mcpCommand("0.4.2") } } });
  openCodeToggle(file, repo, "dev");
  const edited = read();
  edited.mcp.aide.command = mcpCommand("0.4.3");
  edited.mcp.aide.enabled = false;
  write(edited);
  expect(openCodeToggle(file, repo, "status")).toBe("mixed");
  openCodeToggle(file, repo, "prod", false, "0.4.4");
  expect(read()).toEqual({
    plugin: [pluginSpec("0.4.4")],
    mcp: { aide: { command: mcpCommand("0.4.4"), enabled: false } },
  });
});

it("rejects duplicate entries before creating a partial snapshot", () => {
  const config = { plugin: [pluginSpec("0.4.1"), pluginSpec("0.4.2")] };
  write(config);
  expect(() => openCodeToggle(file, repo, "dev")).toThrow("Duplicate");
  expect(existsSync(file + ".aide-dev.json")).toBe(false);
  expect(read()).toEqual(config);
});
