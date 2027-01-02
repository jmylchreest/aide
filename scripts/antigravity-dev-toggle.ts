import {
  cpSync,
  existsSync,
  mkdirSync,
  realpathSync,
  writeFileSync,
} from "node:fs";
import { execFileSync } from "node:child_process";
import { homedir } from "node:os";
import { join, resolve } from "node:path";
import { describeDevMode, DevModeConflict } from "../src/cli/dev-settings.js";
import {
  antigravityDevCommands,
  antigravityDevMode,
  switchAntigravityDev,
} from "../src/cli/antigravity-dev.js";

const [action, repoArg, profile] = process.argv.slice(2);
if (!repoArg || !["status", "mode", "dev", "prod", "stage"].includes(action)) {
  console.error(
    "Usage: bun scripts/antigravity-dev-toggle.ts <status|mode|dev|prod|stage> <repo> [new-home]",
  );
  process.exit(1);
}

const repo = resolve(repoArg);
// Stage a local plugin under a fresh home. agy owns the installation and
// remains free to replace it during an upgrade.
if (action === "stage") {
  if (!profile)
    throw new Error(
      "Specify a new home directory for the Antigravity test profile",
    );
  const home = resolve(profile);
  const dev = antigravityDevCommands(repo);
  if (!existsSync(dev.mcp.command))
    throw new Error("Build bin/aide before staging the test plugin");
  mkdirSync(home, { mode: 0o700 });
  const plugin = join(home, "dev-bundle");
  mkdirSync(plugin);
  for (const dir of [".antigravity-plugin", "skills"])
    cpSync(join(repo, dir), join(plugin, dir), { recursive: true });
  writeFileSync(
    join(plugin, "hooks.json"),
    JSON.stringify({ aide: dev.hooks }),
  );
  writeFileSync(
    join(plugin, "mcp_config.json"),
    JSON.stringify({ mcpServers: { aide: dev.mcp } }),
  );
  const env = {
    HOME: home,
    USERPROFILE: home,
    PATH: process.env.PATH,
    AGY_CLI_DISABLE_AUTO_UPDATE: "1",
    XDG_CONFIG_HOME: join(home, ".config"),
    XDG_DATA_HOME: join(home, ".local/share"),
    XDG_CACHE_HOME: join(home, ".cache"),
  };
  for (const args of [
    ["validate", "--strict", plugin],
    ["install", plugin],
    ["list", "--json"],
  ]) {
    execFileSync("agy", ["plugin", ...args], {
      env,
      cwd: home,
      stdio: "inherit",
      timeout: 60000,
    });
  }
  mkdirSync(join(home, "project", ".aide"), { recursive: true });
  console.log(
    "Run agy with HOME and USERPROFILE set to",
    home,
    "in",
    join(home, "project"),
  );
  process.exit(0);
}
const configIdentity = (dir: string) =>
  existsSync(dir) ? realpathSync(dir) : resolve(dir);
const seenConfigs = new Set<string>();
const scope = process.env.AIDE_TOGGLE_SCOPE ?? "both";
const scopes = [
  {
    label: "Global",
    repo,
    configDir:
      process.env.ANTIGRAVITY_CONFIG_DIR?.trim() ||
      join(homedir(), ".gemini", "config"),
    isUserScope: true,
  },
  {
    label: "Project",
    repo,
    configDir: join(repo, ".agents"),
    isUserScope: false,
  },
].filter((paths) => {
  const identity = configIdentity(paths.configDir);
  if (seenConfigs.has(identity)) {
    if (scope === "project") throw new Error("Project Antigravity config aliases the user directory");
    return false;
  }
  seenConfigs.add(identity);
  return scope === "both" || paths.isUserScope === (scope === "user");
});

try {
  if (action === "mode") {
    const modes = scopes
      .map(antigravityDevMode)
      .filter((m) => m !== "not-installed" && m !== "native");
    console.log(
      modes.length === 0
        ? "not-installed"
        : new Set(modes).size === 1
          ? modes[0]
          : "mixed",
    );
  } else {
    const inheritGlobalHooks =
      action !== "status" &&
      !["native", "not-installed"].includes(antigravityDevMode(scopes[0]));
    for (const [index, paths] of scopes.entries()) {
      const status =
        action === "status"
          ? describeDevMode(() => antigravityDevMode(paths))
          : switchAntigravityDev(
              paths,
              action as "dev" | "prod",
              index === 1 && inheritGlobalHooks ? "inherit" : "local",
              process.env.AIDE_RELEASE_VERSION,
            );
      console.log(`    ${paths.label}: ${status} (${paths.configDir})`);
      if (status === "native")
        console.log(
          "    Native plugin unchanged. Use the stage command with an isolated Antigravity profile.",
        );
    }
  }
} catch (error) {
  console.error(
    error instanceof DevModeConflict
      ? error.message
      : `Antigravity: ${error instanceof Error ? error.message : error}`,
  );
  process.exit(1);
}
