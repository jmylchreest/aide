import { existsSync, readFileSync, unlinkSync } from "node:fs";
import { isAbsolute, join, resolve } from "node:path";
import { pluginSpec, readConfig } from "../src/cli/config.js";
import {
  checkDevOwner,
  describeDevMode,
  sameLocalFile,
  writeSetting,
} from "../src/cli/dev-settings.js";
import { nativeMcpServers } from "../src/lib/opencode-config.js";

type Pins = Partial<Record<"plugin" | "plugins" | "legacy" | "native", string>>;
interface Snapshot {
  repo: string;
  pins: Pins;
}

function published(spec: unknown): spec is string {
  return (
    typeof spec === "string" &&
    (spec === pluginSpec() || spec.startsWith(pluginSpec() + "@"))
  );
}

// Save only AIDE's package pins. Other plugin options and host settings
// continue to belong to the live config, including edits made in dev mode.
export function openCodeToggle(
  path: string,
  repo: string,
  mode: "dev" | "prod" | "status" | "validate",
  v2 = false,
) {
  if (!existsSync(path)) return "unknown";
  const file = path + ".aide-dev.json";
  const saved: Snapshot = existsSync(file)
    ? JSON.parse(readFileSync(file, "utf8"))
    : { repo, pins: {} };
  if (
    !isAbsolute(saved.repo) ||
    !saved.pins ||
    !Object.values(saved.pins).every(published)
  )
    throw new Error("Invalid AIDE development snapshot: " + file);
  const owner = saved.repo;
  checkDevOwner("OpenCode", owner, repo);
  const config = readConfig(path);
  const source = (root: string) => join(root, "src", "opencode", "index.ts");
  const pkg = (root: string) => join(root, "packages", "opencode-plugin");
  let local = false,
    release = false;
  function select(key: keyof Pins, spec: string, owned: boolean, dev: string) {
    if (published(spec)) {
      saved.pins[key] = spec;
      release = true;
    } else if (owned) local = true;
    else return spec;
    if (mode === "dev") return dev;
    if (mode === "prod" && owned) return saved.pins[key] ?? pluginSpec();
    return spec;
  }
  function plugin(key: "plugin" | "plugins", spec: string) {
    return select(
      key,
      spec,
      sameLocalFile(spec, source(owner)) || sameLocalFile(spec, pkg(owner)),
      v2 || key === "plugins" ? pkg(repo) : source(repo),
    );
  }
  if (config.plugin)
    config.plugin = config.plugin.map((entry) =>
      Array.isArray(entry)
        ? [plugin("plugin", entry[0]), entry[1]]
        : plugin("plugin", entry),
    );
  if (config.plugins)
    config.plugins = config.plugins.map((entry) =>
      typeof entry === "string"
        ? plugin("plugins", entry)
        : { ...entry, package: plugin("plugins", entry.package) },
    );
  const servers = {
    legacy: config.mcp?.aide,
    native: nativeMcpServers(config.mcp?.servers)?.aide,
  };
  for (const key of ["legacy", "native"] as const) {
    const server = servers[key];
    const cmd = server?.command;
    if (!server || !Array.isArray(cmd)) continue;
    const owned =
      cmd.length === 3 &&
      cmd[0] === "bun" &&
      sameLocalFile(cmd[1], join(owner, "bin", "aide-wrapper.ts")) &&
      cmd[2] === "mcp";
    const standard =
      cmd.length === 4 &&
      cmd[0] === "bunx" &&
      cmd[1] === "-y" &&
      published(cmd[2]) &&
      cmd[3] === "mcp";
    if (!owned && !standard) continue;
    const spec = select(key, standard ? cmd[2] : "", owned, "");
    if (mode === "dev")
      server.command = ["bun", join(repo, "bin", "aide-wrapper.ts"), "mcp"];
    if (mode === "prod" && owned) server.command = ["bunx", "-y", spec, "mcp"];
  }
  const status = local ? "dev" : release ? "prod" : "unknown";
  if (mode === "status" || mode === "validate") return status;
  if (mode === "dev" && status !== "unknown") {
    writeSetting(
      file,
      JSON.stringify({ repo, pins: saved.pins }, null, 2) + "\n",
    );
  }
  if ((mode === "dev" && status !== "unknown") || (mode === "prod" && local))
    writeSetting(path, JSON.stringify(config, null, 2) + "\n");
  if (mode === "prod" && existsSync(file)) unlinkSync(file);
  return status;
}

function main() {
  const [action, root, ...paths] = process.argv.slice(2);
  const mode = action === "mode" ? "status" : action;
  if (
    !root ||
    !(
      mode === "dev" ||
      mode === "prod" ||
      mode === "status" ||
      mode === "validate"
    )
  )
    throw new Error("Invalid OpenCode toggle arguments");
  for (const path of paths) {
    const run = () =>
      openCodeToggle(
        path,
        resolve(root),
        mode,
        process.env.AIDE_TOGGLE_V2 === "1",
      );
    const result = action === "status" ? describeDevMode(run) : run();
    if (mode === "status") console.log(result);
  }
}

if (import.meta.main) {
  try {
    main();
  } catch (error) {
    console.error(error instanceof Error ? error.message : String(error));
    process.exitCode = 1;
  }
}
