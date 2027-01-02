import { expect, it } from "vitest";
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
import { join, resolve } from "node:path";
import { pluginSpec } from "../src/cli/config.js";

it.skipIf(process.platform === "win32")(
  "shows the owner and a reversible switch between checkouts without touching the active setup",
  () => {
    const home = realpathSync(
      mkdtempSync(join(tmpdir(), "aide-toggle-switch-")),
    );
    try {
      const owner = join(home, "owner's checkout");
      const next = join(home, "new checkout");
      const oc = join(home, "opencode", "opencode.json");
      const codex = join(home, ".codex");
      const ag = join(home, "ag");
      const stub = (name: string, body: string) =>
        writeFileSync(name, "#!/bin/sh\n" + body + "\n", { mode: 0o755 });
      const bin = join(home, "bin");
      mkdirSync(bin);
      stub(join(bin, "make"), "exit 0");
      stub(join(bin, "opencode"), "echo 'opencode v2.6.7'");
      for (const root of [owner, next]) {
        const pkg = join(root, "packages/opencode-plugin");
        mkdirSync(join(pkg, "bin"), { recursive: true });
        writeFileSync(
          join(pkg, "package.json"),
          JSON.stringify({ scripts: { "copy-src": "true" } }),
        );
        writeFileSync(join(pkg, "bin/aide"), "previous binary");
        mkdirSync(join(root, "bin"));
        stub(join(root, "bin/aide"), "echo 0.4.3");
        stub(join(root, "bin/aide-web"), "exit 0");
        symlinkSync(resolve("scripts"), join(root, "scripts"));
        symlinkSync(
          resolve("aide-dev-toggle.sh"),
          join(root, "aide-dev-toggle.sh"),
        );
      }
      mkdirSync(join(home, "opencode"));
      const before = { plugin: [pluginSpec("0.2.5")] };
      writeFileSync(oc, JSON.stringify(before));
      mkdirSync(codex);
      writeFileSync(
        join(codex, "config.toml"),
        '[plugins."aide@aide"]\nenabled = true\n',
      );
      mkdirSync(ag);
      writeFileSync(
        join(ag, "hooks.json"),
        '{"aide":{"SessionStart":[{"type":"command","command":"bunx --bun --package @jmylchreest/aide-plugin@0.4.4 aide-plugin hook --platform antigravity session-start"}]}}',
      );
      const run = (cwd: string, ...args: string[]) =>
        spawnSync("bash", ["./aide-dev-toggle.sh", ...args], {
          cwd,
          encoding: "utf8",
          env: {
            ...process.env,
            HOME: home,
            PI_CODING_AGENT_DIR: join(home, ".pi/agent"),
            XDG_CONFIG_HOME: home,
            CODEX_HOME: codex,
            ANTIGRAVITY_CONFIG_DIR: ag,
            PATH: [bin, process.env.PATH].join(":"),
          },
        });
      // A later host rejects a custom command after Codex has switched.
      // Roll back every earlier file and leave Claude's files byte-identical.
      const claude = join(owner, ".mcp.json");
      const custom =
        '{"mcpServers":{"aide":{"command":"personal"}},"retain":true}';
      writeFileSync(claude, custom);
      const agFile = join(ag, "hooks.json");
      const goodHooks = readFileSync(agFile, "utf8");
      const originalToml = readFileSync(join(codex, "config.toml"), "utf8");
      writeFileSync(
        agFile,
        '{"aide":{"SessionStart":[{"command":"custom","type":"command"}]}}',
      );
      const failed = run(owner, "dev");
      expect(failed.status).toBe(1);
      expect(failed.stderr).toContain("custom");
      expect(readFileSync(join(codex, "config.toml"), "utf8")).toBe(
        originalToml,
      );
      expect(existsSync(join(codex, "hooks.json"))).toBe(false);
      expect(existsSync(join(codex, "aide-dev-toggle/state.json"))).toBe(false);
      expect(existsSync(join(home, ".aide/toggle-recovery.json"))).toBe(false);
      expect(
        readFileSync(join(owner, "packages/opencode-plugin/bin/aide"), "utf8"),
      ).toBe("previous binary");
      writeFileSync(agFile, goodHooks);
      const scoped = run(
        owner,
        "dev",
        "--scope",
        "project",
        "--platform",
        "codex",
      );
      expect(scoped.status, scoped.stderr).toBe(0);
      expect(readFileSync(join(codex, "config.toml"), "utf8")).toBe(
        originalToml,
      );
      expect(run(owner, "prod", "--platform", "claude").status).toBe(1);
      const pi = join(home, ".pi/agent/settings.json");
      mkdirSync(join(home, ".pi/agent"), { recursive: true });
      const piProd = { packages: ["npm:@jmylchreest/aide-plugin"] };
      writeFileSync(pi, JSON.stringify(piProd));
      for (const root of [owner, next]) {
        mkdirSync(join(root, "src/pi"), { recursive: true });
        writeFileSync(join(root, "src/pi/index.ts"), "");
      }
      const start = run(owner, "dev");
      expect(start.status, start.stderr).toBe(0);
      const saved = oc + ".aide-dev.json";
      const config = readFileSync(oc, "utf8");
      const snapshot = readFileSync(saved, "utf8");
      expect(JSON.parse(config).plugin).toEqual([
        join(owner, "packages/opencode-plugin"),
      ]);
      const status = run(next, "status");
      expect(status.status, status.stderr).toBe(0);
      expect(status.stdout.split(`owned by ${owner}`)).toHaveLength(5);
      expect(JSON.parse(readFileSync(pi, "utf8")).packages).toEqual([owner]);
      expect(status.stdout).toContain("Dashboard");
      for (const args of [[], ["dev"], ["prod"]]) {
        const blocked = run(next, ...args);
        expect(blocked.status).toBe(1);
        expect(blocked.stderr).toContain("dev mode belongs to " + owner);
        expect(blocked.stderr).toContain("owner'\\''s checkout/");
        expect(blocked.stderr).toContain("aide-dev-toggle.sh' prod &&");
        expect(blocked.stderr).toContain(`'${next}/aide-dev-toggle.sh' dev`);
        expect(blocked.stderr).not.toMatch(/Bun v|at openCodeToggle/);
        expect(readFileSync(oc, "utf8")).toBe(config);
        expect(readFileSync(saved, "utf8")).toBe(snapshot);
      }
      const release = run(owner, "prod");
      expect(release.status, release.stderr).toBe(0);
      expect(JSON.parse(readFileSync(pi, "utf8"))).toEqual(piProd);
      expect(
        readFileSync(join(owner, "packages/opencode-plugin/bin/aide"), "utf8"),
      ).toBe("previous binary");
      const activate = run(next, "dev");
      expect(activate.status, activate.stderr).toBe(0);
      expect(
        realpathSync(join(next, "packages/opencode-plugin/bin/aide")),
      ).toBe(join(next, "bin/aide"));
      expect(JSON.parse(readFileSync(saved, "utf8")).repo).toBe(next);
      expect(run(next, "prod").status).toBe(0);
      expect(JSON.parse(readFileSync(oc, "utf8"))).toEqual(before);
      expect(readFileSync(claude, "utf8")).toBe(custom);
    } finally {
      rmSync(home, { recursive: true, force: true });
    }
  },
  20_000,
);
