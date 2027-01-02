import { afterEach, beforeEach, expect, it } from "vitest";
import { spawnSync } from "node:child_process";
import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  realpathSync,
  rmSync,
  symlinkSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";

const runner = resolve("scripts/dev-toggle.ts");
const npm = "npm:@jmylchreest/aide-plugin@0.4.6";
let home: string, repo: string, user: string, project: string;
const put = (file: string, data: unknown) => {
  mkdirSync(dirname(file), { recursive: true });
  writeFileSync(file, JSON.stringify(data));
};
const read = (file: string) => JSON.parse(readFileSync(file, "utf8"));
function run(action: string, ...args: string[]) {
  const result = spawnSync(
    "bun",
    [
      runner,
      action,
      "--repo",
      repo,
      "--platform",
      "pi",
      "--skip-build",
      ...args,
    ],
    {
      encoding: "utf8",
      env: {
        PATH: process.env.PATH,
        HOME: home,
        USERPROFILE: home,
        PI_CODING_AGENT_DIR: dirname(user),
      },
    },
  );
  const output = result.stdout + result.stderr;
  expect(output).not.toContain("SECRET");
  return { status: result.status, output };
}
beforeEach(() => {
  home = realpathSync(mkdtempSync(join(tmpdir(), "aide-pi-toggle-")));
  repo = join(home, "my checkout");
  user = join(home, "custom agent/settings.json");
  project = join(repo, ".pi/settings.json");
  put(join(repo, "src/pi/index.ts"), {});
  mkdirSync(join(repo, "bin"));
  writeFileSync(join(repo, "bin/aide"), "#!/bin/sh\necho aide-dev\n", {
    mode: 0o755,
  });
  symlinkSync(resolve("scripts"), join(repo, "scripts"), "junction");
});
afterEach(() => rmSync(home, { recursive: true, force: true }));

it.skipIf(process.platform === "win32")(
  "bootstraps only one scope and removes just its own entry",
  () => {
    expect(run("status").output).toContain("user: not-installed");
    expect(run("dev").status).toBe(0);
    expect(read(user)).toEqual({ packages: [repo] });
    expect(existsSync(project)).toBe(false);
    expect(run("dev").status).toBe(0);
    expect(run("prod").status).toBe(0);
    expect(existsSync(user)).toBe(false);
    expect(run("dev", "--scope", "project").status).toBe(0);
    expect(read(project)).toEqual({ packages: [repo] });
    expect(run("dev", "--scope", "user").status).toBe(1);
    expect(existsSync(user)).toBe(false);
    put(project, { theme: "new", packages: [repo, "npm:other"] });
    expect(run("prod").status).toBe(0);
    expect(read(project)).toEqual({ theme: "new", packages: ["npm:other"] });
  },
);

it.skipIf(process.platform === "win32")(
  "does not install a duplicate or defeat Pi resource exclusions",
  () => {
    for (const before of [
      { extensions: [join(repo, "src/pi/index.ts")] },
      { packages: [{ source: npm, extensions: ["-src/pi/index.ts"] }] },
      { packages: [{ source: npm, extensions: [] }] },
    ]) {
      put(user, before);
      expect(run("dev").status).toBe(1);
      expect(read(user)).toEqual(before);
    }
  },
);

it.skipIf(process.platform === "win32")(
  "restores Git pins and filters, preserving edits and a manual MCP server",
  () => {
    const source = "git:github.com/jmylchreest/aide@feature/branch";
    const pkg = { source, skills: [] };
    const before = { theme: "light", packages: ["npm:another", pkg] };
    const mcp = join(dirname(project), "mcp.json");
    put(mcp, { mcpServers: { aide: { command: "SECRET" } } });
    put(project, before);
    expect(run("dev").status).toBe(0);
    expect(read(project).packages[1]).toEqual({ ...pkg, source: repo });
    expect(run("doctor").output).toContain("mcp.json overrides");
    expect(run("status").output).toContain("project: dev");
    put(project, { ...read(project), theme: "dark" });
    expect(run("prod").status).toBe(0);
    expect(read(project)).toEqual({ ...before, theme: "dark" });
    expect(read(mcp).mcpServers.aide.command).toBe("SECRET");
  },
);

it.skipIf(process.platform === "win32")(
  "refuses conflicting, stale or foreign registrations without overwriting settings",
  () => {
    put(user, { packages: [npm, npm] });
    expect(run("dev").status).toBe(1);
    put(user, { packages: [npm] });
    expect(run("dev").status).toBe(0);
    const owner = repo;
    repo = join(home, "other");
    mkdirSync(repo);
    expect(run("status").output).toContain("owned by " + owner);
    expect(run("prod").output).toContain("dev mode belongs to");
    repo = owner;
    put(user, { packages: ["npm:SECRET"] });
    expect(run("prod").status).toBe(1);
    expect(read(user).packages).toEqual(["npm:SECRET"]);
    put(user, { packages: [repo] });
    expect(run("prod").status).toBe(0);
    expect(read(user).packages).toEqual([npm]);
  },
);
