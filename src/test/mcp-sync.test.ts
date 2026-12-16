/**
 * Tests for MCP sync behavior
 *
 * Run with: npx vitest run src/test/mcp-sync.test.ts
 */

import { describe, it, expect, beforeEach, afterEach, vi } from "vitest";
import { isolatedTmpFs } from "./helpers/isolated-tmp-fs.js";
import {
  actualOs,
  resetModules,
} from "./helpers/runner-compat.js";
import {
  mkdtempSync,
  rmSync,
  writeFileSync,
  readFileSync,
  mkdirSync,
  existsSync,
  utimesSync,
  symlinkSync,
  linkSync,
} from "fs";
import { join } from "path";
import { tmpdir } from "os";

vi.mock("fs", () => isolatedTmpFs());

let tempHome = "";

vi.mock("node:os", () => ({
  ...actualOs(),
  homedir: () => tempHome,
}));
vi.mock("os", () => ({
  ...actualOs(),
  homedir: () => tempHome,
}));

function readJson(path: string): any {
  return JSON.parse(readFileSync(path, "utf-8"));
}

describe("syncMcpServers", () => {
  let projectDir: string;

  beforeEach(() => {
    vi.stubEnv("CODEX_HOME", undefined);
    projectDir = mkdtempSync(join(tmpdir(), "aide-mcp-project-"));
    tempHome = mkdtempSync(join(tmpdir(), "aide-mcp-home-"));
    const configHome = join(tempHome, "xdg-config");
    mkdirSync(configHome);
    vi.stubEnv("XDG_CONFIG_HOME", configHome);
    vi.stubEnv("AIDE_PROJECT_ROOT", undefined);
    vi.stubEnv("AIDE_PLUGIN_ROOT", undefined);
    resetModules();
  });

  afterEach(() => {
    vi.unstubAllEnvs();
    rmSync(projectDir, { recursive: true, force: true });
    rmSync(tempHome, { recursive: true, force: true });
  });

  it("distinguishes switching Codex profiles from deleting a synced server", async () => {
    const { syncMcpServers } = await import("../core/mcp-sync.js");
    const first = join(tempHome, ".codex");
    const second = join(tempHome, "second");
    mkdirSync(first);
    mkdirSync(second);
    writeFileSync(join(first, "config.toml"), '[mcp_servers.example]\ncommand = "example"\n');
    const sync = () => syncMcpServers("codex", projectDir).user.serverNames;
    expect(sync()).toEqual(["example"]);
    const profile = join(second, "config.toml");
    const empty = "[features]\nhooks = true\n";
    writeFileSync(profile, empty);
    const newer = new Date(Date.now() + 60_000);
    utimesSync(profile, newer, newer);
    vi.stubEnv("CODEX_HOME", second);
    expect(sync()).toEqual(["example"]);
    expect(readFileSync(profile, "utf8")).toContain("mcp_servers.example");
    // Delete immediately, before another sync can observe the written server.
    writeFileSync(profile, empty);
    utimesSync(profile, newer, newer);
    expect(sync()).toEqual([]);
  });

  it.each(["direct", "alias", "linked file"])("keeps overlapping Codex scopes isolated (%s)", async (mode) => {
    const { syncMcpServers } = await import("../core/mcp-sync.js");
    const dir = join(projectDir, ".codex");
    mkdirSync(dir);
    const alias = join(tempHome, "alias");
    if (mode === "alias") symlinkSync(dir, alias, "junction");
    vi.stubEnv("CODEX_HOME", mode === "direct" ? dir : alias);
    const profile = join(dir, "config.toml");
    const original = '[mcp_servers.projectonly]\ncommand = "project"\n';
    writeFileSync(profile, original);
    if (mode === "linked file") {
      mkdirSync(alias);
      linkSync(profile, join(alias, "config.toml"));
    }
    writeFileSync(join(tempHome, ".claude.json"), JSON.stringify({
      mcpServers: { useronly: { command: "user" } },
    }));
    const result = syncMcpServers("codex", projectDir);
    expect(result.user.serverNames).not.toContain("projectonly");
    expect(result.project.serverNames).not.toContain("useronly");
    expect(readFileSync(profile, "utf8")).toBe(original);
  });

  it("does not propagate deletions or overwrite a broken CODEX_HOME config", async () => {
    const { syncMcpServers } = await import("../core/mcp-sync.js");
    const dir = join(tempHome, "custom");
    mkdirSync(dir);
    vi.stubEnv("CODEX_HOME", dir);
    const path = join(dir, "config.toml");
    writeFileSync(path, '[mcp_servers.example]\ncommand = "example"\n');
    syncMcpServers("codex", projectDir);
    const canonical = join(tempHome, ".aide", "config", "mcp.json");
    const journal = join(tempHome, ".aide", "config", "mcp-sync.journal.json");
    const original = readFileSync(canonical, "utf8");
    expect(JSON.parse(original).mcpServers.example.command).toBe("example");
    const snapshot = readFileSync(journal, "utf8");
    writeFileSync(path, "[broken");
    expect(syncMcpServers("codex", projectDir).user.modified).toBe(false);
    expect(readFileSync(path, "utf8")).toBe("[broken");
    expect(readFileSync(canonical, "utf8")).toBe(original);
    expect(readFileSync(journal, "utf8")).toBe(snapshot);
  });

  it("preserves native and mixed OpenCode MCP entries and settings when importing a server", async () => {
    const { syncMcpServers } = await import("../core/mcp-sync.js");
    const path = join(projectDir, "opencode.json");
    const native = {
      type: "local",
      command: ["aide", "mcp"],
      disabled: true,
      timeout: { execution: 1234 },
    };
    const legacy = { type: "local", command: ["aide-old", "mcp"], enabled: false };
    writeFileSync(path, JSON.stringify({
      plugins: ["example"],
      mcp: {
        timeout: { catalog: 10000 },
        aide: legacy,
        servers: { aide: native, remote: { type: "remote", url: "https://example.invalid", oauth: false } },
      },
    }));
    writeFileSync(join(projectDir, ".mcp.json"), JSON.stringify({
      mcpServers: { imported: { command: "example" } },
    }));

    syncMcpServers("opencode", projectDir);
    const out = readJson(path);
    expect(out).toMatchObject({
      plugins: ["example"],
      mcp: {
        timeout: { catalog: 10000 },
        aide: legacy,
        servers: {
          aide: native,
          remote: { type: "remote", url: "https://example.invalid", oauth: false },
          imported: { type: "local", command: ["example"], disabled: false },
        },
      },
    });
    expect(readJson(join(projectDir, ".aide", "config", "mcp.json")).mcpServers.aide)
      .toMatchObject({ command: "aide", enabled: false });
    expect(syncMcpServers("opencode", projectDir).project.modified).toBe(false);
  });

  it("keeps the last synced snapshot and journal until OpenCode config can be parsed again", async () => {
    const { syncMcpServers } = await import("../core/mcp-sync.js");
    const path = join(projectDir, "opencode.json");
    const claude = join(projectDir, ".mcp.json");
    const canonical = join(projectDir, ".aide", "config", "mcp.json");
    const journal = join(projectDir, ".aide", "config", "mcp-sync.journal.json");
    const config = JSON.stringify({
      mcp: { servers: { example: { type: "local", command: ["example"], environment: { PROBE_REGION: "test-region" } } } },
    });
    writeFileSync(path, config);
    syncMcpServers("claude-code", projectDir);
    expect(readJson(claude).mcpServers.example).toMatchObject({
      command: "example", env: { PROBE_REGION: "test-region" },
    });
    const destinations = [claude, canonical, journal];
    const snapshots = destinations.map((file) => readFileSync(file, "utf-8"));

    const jsonc = config.replace("{", "{ /* user comment */ ");
    writeFileSync(path, jsonc);
    const newer = new Date(Date.now() + 10_000);
    utimesSync(path, newer, newer);
    for (const platform of ["claude-code", "opencode"] as const) {
      expect(syncMcpServers(platform, projectDir).project.modified).toBe(false);
      expect(readFileSync(path, "utf-8")).toBe(jsonc);
      expect(destinations.map((file) => readFileSync(file, "utf-8"))).toEqual(snapshots);
    }

    writeFileSync(path, '{"mcp":{"servers":{}}}');
    utimesSync(path, newer, newer);
    syncMcpServers("claude-code", projectDir);
    expect(readJson(claude).mcpServers).toEqual({});
  });

  it.each(["canonical", "native"] as const)("syncs a %s server update to both OpenCode definitions", async (source) => {
    const { syncMcpServers } = await import("../core/mcp-sync.js");
    const path = join(projectDir, "opencode.json");
    const canonical = join(projectDir, ".aide", "config", "mcp.json");
    writeFileSync(path, JSON.stringify({
      mcp: {
        example: { type: "local", command: ["old"], enabled: true, timeout: 4000 },
        servers: { example: { type: "local", command: ["old"], timeout: { execution: 9000 } } },
      },
    }));
    syncMcpServers("opencode", projectDir);
    if (source === "canonical") {
      writeFileSync(canonical, JSON.stringify({
        mcpServers: { example: { type: "local", command: "new", args: ["mcp"], enabled: false } },
      }));
    } else {
      const config = readJson(path);
      Object.assign(config.mcp.servers.example, { command: ["new", "mcp"], disabled: true });
      writeFileSync(path, JSON.stringify(config));
    }
    const newer = new Date(Date.now() + 10_000);
    utimesSync(source === "canonical" ? canonical : path, newer, newer);

    syncMcpServers("opencode", projectDir);
    expect(readJson(path).mcp).toEqual({
      example: { type: "local", command: ["new", "mcp"], enabled: false, timeout: 4000 },
      servers: { example: { type: "local", command: ["new", "mcp"], disabled: true, timeout: { execution: 9000 } } },
    });
  });

  it("writes empty assistant config when servers removed", async () => {
    const { syncMcpServers } = await import("../core/mcp-sync.js");

    // Existing assistant config with a server
    writeFileSync(
      join(projectDir, ".mcp.json"),
      JSON.stringify(
        {
          mcpServers: {
            test: { type: "stdio", command: "npx", args: ["foo"] },
          },
        },
        null,
        2,
      ) + "\n",
    );

    // v2 journal: "test" was previously present in .mcp.json, now the aide
    // canonical config no longer has it — simulating the user removing it
    // from the canonical config (which has a newer mtime)
    const journalDir = join(projectDir, ".aide", "config");
    mkdirSync(journalDir, { recursive: true });

    const mcpJsonPath = join(projectDir, ".mcp.json");
    const aideMcpPath = join(journalDir, "mcp.json");

    // Canonical config with no servers (written after .mcp.json → newer mtime)
    writeFileSync(
      aideMcpPath,
      JSON.stringify({ mcpServers: {} }, null, 2) + "\n",
    );

    const oldMtime = Date.now() - 60_000;
    const newMtime = Date.now();

    // Set file mtimes so updatePresence uses the expected timestamps.
    // .mcp.json is old (server was present a while ago), aide config is new.
    const oldDate = new Date(oldMtime);
    const newDate = new Date(newMtime);
    utimesSync(mcpJsonPath, oldDate, oldDate);
    utimesSync(aideMcpPath, newDate, newDate);

    writeFileSync(
      join(journalDir, "mcp-sync.journal.json"),
      JSON.stringify(
        {
          version: 2,
          servers: {
            test: {
              [mcpJsonPath]: {
                present: true,
                mtime: oldMtime,
                ts: new Date(oldMtime).toISOString(),
              },
              [aideMcpPath]: {
                present: false,
                mtime: newMtime,
                ts: new Date(newMtime).toISOString(),
              },
            },
          },
        },
        null,
        2,
      ) + "\n",
    );

    syncMcpServers("claude-code", projectDir);

    const updatedClaude = readJson(join(projectDir, ".mcp.json"));
    expect(updatedClaude.mcpServers).toEqual({});
  });

  it("writes user scope to ~/.claude.json only", async () => {
    const { syncMcpServers } = await import("../core/mcp-sync.js");

    writeFileSync(
      join(tempHome, ".claude.json"),
      JSON.stringify(
        {
          mcpServers: {
            remoteSearch: {
              type: "http",
              url: "https://example.com/mcp",
              headers: { "X-API-Key": "test-api-key" },
            },
          },
        },
        null,
        2,
      ) + "\n",
    );

    syncMcpServers("claude-code", projectDir);

    const updatedUser = readJson(join(tempHome, ".claude.json"));
    expect(updatedUser.mcpServers).toEqual({
      remoteSearch: {
        type: "http",
        url: "https://example.com/mcp",
        headers: { "X-API-Key": "test-api-key" },
      },
    });
    expect(existsSync(join(tempHome, ".mcp.json"))).toBe(false);
    expect(existsSync(join(projectDir, ".mcp.json"))).toBe(false);
  });

  it("reads the user OpenCode config from the private XDG directory", async () => {
    const { syncMcpServers } = await import("../core/mcp-sync.js");
    const configDir = join(process.env.XDG_CONFIG_HOME!, "opencode");
    mkdirSync(configDir);
    writeFileSync(join(configDir, "opencode.json"), JSON.stringify({
      mcp: { servers: { synthetic: { type: "local", command: ["example"], environment: { PROBE_REGION: "test-region" } } } },
    }));

    syncMcpServers("claude-code", projectDir);
    expect(readJson(join(tempHome, ".claude.json")).mcpServers).toEqual({
      synthetic: { type: "stdio", command: "example", env: { PROBE_REGION: "test-region" } },
    });
  });

  it("keeps user and project scopes isolated", async () => {
    const { syncMcpServers } = await import("../core/mcp-sync.js");

    writeFileSync(
      join(tempHome, ".claude.json"),
      JSON.stringify(
        {
          mcpServers: {
            remoteSearch: {
              type: "http",
              url: "https://example.com/mcp",
              headers: { "X-API-Key": "test-api-key" },
            },
          },
        },
        null,
        2,
      ) + "\n",
    );

    writeFileSync(
      join(projectDir, ".mcp.json"),
      JSON.stringify(
        {
          mcpServers: {
            projectOnly: { type: "stdio", command: "npx", args: ["proj"] },
          },
        },
        null,
        2,
      ) + "\n",
    );

    syncMcpServers("claude-code", projectDir);

    const updatedUser = readJson(join(tempHome, ".claude.json"));
    const updatedProject = readJson(join(projectDir, ".mcp.json"));

    expect(Object.keys(updatedUser.mcpServers).sort()).toEqual([
      "remoteSearch",
    ]);
    expect(Object.keys(updatedProject.mcpServers).sort()).toEqual([
      "projectOnly",
    ]);
  });

  it("maps OpenCode local/remote to Claude stdio/http", async () => {
    const { syncMcpServers } = await import("../core/mcp-sync.js");

    writeFileSync(
      join(projectDir, "opencode.json"),
      JSON.stringify(
        {
          mcp: {
            localTool: {
              type: "local",
              command: ["bunx", "-y", "local-tool"],
              environment: { LOCAL_ENV: "1" },
              enabled: true,
            },
            remoteSearch: {
              type: "remote",
              url: "https://example.com/mcp",
              headers: { "X-API-Key": "test-api-key" },
              enabled: true,
            },
          },
        },
        null,
        2,
      ) + "\n",
    );

    syncMcpServers("claude-code", projectDir);

    const updatedClaude = readJson(join(projectDir, ".mcp.json"));
    expect(updatedClaude.mcpServers).toEqual({
      localTool: {
        type: "stdio",
        command: "bunx",
        args: ["-y", "local-tool"],
        env: { LOCAL_ENV: "1" },
      },
      remoteSearch: {
        type: "http",
        url: "https://example.com/mcp",
        headers: { "X-API-Key": "test-api-key" },
      },
    });
  });

  it("deletion from one source sticks when other sources have older copies", async () => {
    const { syncMcpServers } = await import("../core/mcp-sync.js");

    const journalDir = join(projectDir, ".aide", "config");
    mkdirSync(journalDir, { recursive: true });

    const aideMcpPath = join(journalDir, "mcp.json");
    const mcpJsonPath = join(projectDir, ".mcp.json");

    // Both project-scope sources initially had cloudflare + keeper
    // aide canonical config (old mtime — written by previous sync)
    writeFileSync(
      aideMcpPath,
      JSON.stringify(
        {
          mcpServers: {
            cloudflare: {
              type: "local",
              command: "npx",
              args: ["cloudflare-mcp"],
            },
            keeper: { type: "local", command: "npx", args: ["keeper"] },
          },
        },
        null,
        2,
      ) + "\n",
    );

    // .mcp.json: user deleted cloudflare, only keeper remains (newer mtime)
    writeFileSync(
      mcpJsonPath,
      JSON.stringify(
        {
          mcpServers: {
            keeper: { type: "stdio", command: "npx", args: ["keeper"] },
          },
        },
        null,
        2,
      ) + "\n",
    );

    // Set explicit file mtimes: aide config is old, .mcp.json is new
    const oldTime = new Date(Date.now() - 60_000);
    const newTime = new Date();
    utimesSync(aideMcpPath, oldTime, oldTime);
    utimesSync(mcpJsonPath, newTime, newTime);

    const oldMtime = oldTime.getTime();

    // Journal: cloudflare was present in both project sources at old mtime
    writeFileSync(
      join(journalDir, "mcp-sync.journal.json"),
      JSON.stringify(
        {
          version: 2,
          servers: {
            cloudflare: {
              [aideMcpPath]: {
                present: true,
                mtime: oldMtime,
                ts: oldTime.toISOString(),
              },
              [mcpJsonPath]: {
                present: true,
                mtime: oldMtime,
                ts: oldTime.toISOString(),
              },
            },
            keeper: {
              [aideMcpPath]: {
                present: true,
                mtime: oldMtime,
                ts: oldTime.toISOString(),
              },
              [mcpJsonPath]: {
                present: true,
                mtime: oldMtime,
                ts: oldTime.toISOString(),
              },
            },
          },
        },
        null,
        2,
      ) + "\n",
    );

    syncMcpServers("claude-code", projectDir);

    // cloudflare should be gone (removal from .mcp.json is newer than
    // presence in aide config), keeper should remain
    const updatedProject = readJson(mcpJsonPath);
    expect(Object.keys(updatedProject.mcpServers)).toEqual(["keeper"]);

    const updatedCanonical = readJson(aideMcpPath);
    expect(Object.keys(updatedCanonical.mcpServers)).toEqual(["keeper"]);
  });

  it("re-adding a server after deletion brings it back", async () => {
    const { syncMcpServers } = await import("../core/mcp-sync.js");

    const journalDir = join(projectDir, ".aide", "config");
    mkdirSync(journalDir, { recursive: true });

    const aideMcpPath = join(journalDir, "mcp.json");
    writeFileSync(
      aideMcpPath,
      JSON.stringify({ mcpServers: {} }, null, 2) + "\n",
    );

    // User re-adds cloudflare to .mcp.json (newest file)
    writeFileSync(
      join(projectDir, ".mcp.json"),
      JSON.stringify(
        {
          mcpServers: {
            cloudflare: {
              type: "stdio",
              command: "npx",
              args: ["cloudflare-mcp"],
            },
          },
        },
        null,
        2,
      ) + "\n",
    );

    // Journal: cloudflare was previously removed from aide config
    const removedMtime = Date.now() - 60_000;
    const mcpJsonPath = join(projectDir, ".mcp.json");

    writeFileSync(
      join(journalDir, "mcp-sync.journal.json"),
      JSON.stringify(
        {
          version: 2,
          servers: {
            cloudflare: {
              [aideMcpPath]: {
                present: false,
                mtime: removedMtime,
                ts: new Date(removedMtime).toISOString(),
              },
            },
          },
        },
        null,
        2,
      ) + "\n",
    );

    syncMcpServers("claude-code", projectDir);

    // cloudflare should be back — .mcp.json has a newer mtime
    const updatedProject = readJson(join(projectDir, ".mcp.json"));
    expect(updatedProject.mcpServers.cloudflare).toBeDefined();
    expect(updatedProject.mcpServers.cloudflare.command).toBe("npx");

    const updatedCanonical = readJson(aideMcpPath);
    expect(updatedCanonical.mcpServers.cloudflare).toBeDefined();
  });

  it("migrates v1 journal removed list to v2 removal entries", async () => {
    const { syncMcpServers, getRemovedServers } = await import(
      "../core/mcp-sync.js"
    );

    const journalDir = join(projectDir, ".aide", "config");
    mkdirSync(journalDir, { recursive: true });

    writeFileSync(
      join(journalDir, "mcp.json"),
      JSON.stringify({ mcpServers: {} }, null, 2) + "\n",
    );

    // v1 journal with "oldserver" in removed list
    writeFileSync(
      join(journalDir, "mcp-sync.journal.json"),
      JSON.stringify(
        {
          entries: [
            { ts: new Date().toISOString(), servers: ["oldserver"] },
          ],
          removed: ["oldserver"],
        },
        null,
        2,
      ) + "\n",
    );

    syncMcpServers("claude-code", projectDir);

    const removed = getRemovedServers(projectDir);
    expect(removed.project).toContain("oldserver");

    // Verify journal was migrated to v2
    const journal = readJson(join(journalDir, "mcp-sync.journal.json"));
    expect(journal.version).toBe(2);
    expect(journal.servers.oldserver).toBeDefined();
  });

  it("creates v2 journal on fresh sync", async () => {
    const { syncMcpServers } = await import("../core/mcp-sync.js");

    writeFileSync(
      join(projectDir, ".mcp.json"),
      JSON.stringify(
        {
          mcpServers: {
            test: { type: "stdio", command: "npx", args: ["test"] },
          },
        },
        null,
        2,
      ) + "\n",
    );

    syncMcpServers("claude-code", projectDir);

    const journalPath = join(
      projectDir,
      ".aide",
      "config",
      "mcp-sync.journal.json",
    );
    expect(existsSync(journalPath)).toBe(true);
    const journal = readJson(journalPath);
    expect(journal.version).toBe(2);
    expect(journal.servers.test).toBeDefined();

    // The test server should be tracked as present in .mcp.json
    const mcpJsonPath = join(projectDir, ".mcp.json");
    const entry = journal.servers.test[mcpJsonPath];
    expect(entry).toBeDefined();
    expect(entry.present).toBe(true);
  });

  it("preserves sse transport in canonical config", async () => {
    const { syncMcpServers } = await import("../core/mcp-sync.js");

    writeFileSync(
      join(projectDir, ".mcp.json"),
      JSON.stringify(
        {
          mcpServers: {
            sseTool: {
              type: "sse",
              url: "https://sse.example.com/mcp",
            },
          },
        },
        null,
        2,
      ) + "\n",
    );

    syncMcpServers("opencode", projectDir);

    const canonical = readJson(join(projectDir, ".aide", "config", "mcp.json"));
    expect(canonical.mcpServers.sseTool.transport).toBe("sse");
  });
});
