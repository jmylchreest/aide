import { existsSync, realpathSync } from "node:fs";
import { homedir } from "node:os";
import { join, resolve } from "node:path";
import { describeDevMode, DevModeConflict } from "../src/cli/dev-settings.js";
import {
  antigravityDevMode,
  switchAntigravityDev,
} from "../src/cli/antigravity-dev.js";

const [action, repoArg] = process.argv.slice(2);
if (!repoArg || !["status", "mode", "dev", "prod"].includes(action)) {
  console.error(
    "Usage: bun scripts/antigravity-dev-toggle.ts <status|mode|dev|prod> <repo>",
  );
  process.exit(1);
}

const repo = resolve(repoArg);
const configIdentity = (dir: string) =>
  existsSync(dir) ? realpathSync(dir) : resolve(dir);
const seenConfigs = new Set<string>();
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
  if (seenConfigs.has(identity)) return false;
  seenConfigs.add(identity);
  return true;
});

try {
  if (action === "mode") {
    const modes = scopes
      .map(antigravityDevMode)
      .filter((m) => m !== "not-installed");
    console.log(
      modes.length === 0
        ? "not-installed"
        : new Set(modes).size === 1
          ? modes[0]
          : "mixed",
    );
  } else {
    const inheritGlobalHooks =
      action !== "status" && antigravityDevMode(scopes[0]) !== "not-installed";
    for (const [index, paths] of scopes.entries()) {
      const status =
        action === "status"
          ? describeDevMode(() => antigravityDevMode(paths))
          : switchAntigravityDev(
              paths,
              action as "dev" | "prod",
              index === 1 && inheritGlobalHooks ? "inherit" : "local",
            );
      console.log(`    ${paths.label}: ${status} (${paths.configDir})`);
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
