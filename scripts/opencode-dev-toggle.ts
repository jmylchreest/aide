import { existsSync, readFileSync, unlinkSync } from "node:fs";
import { isAbsolute, join, resolve } from "node:path";
import {
  checkOpenCodeLayers,
  exactOpenCodeVersion,
  pluginSpec,
  publishedOpenCodeMcp,
  readConfig,
} from "../src/cli/config.js";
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

function exactSpec(spec: string | undefined): spec is string {
  return (
    published(spec) && exactOpenCodeVersion(spec.slice(pluginSpec().length + 1))
  );
}

function localBinary(repo: string) {
  return join(repo, "bin", process.platform === "win32" ? "aide.exe" : "aide");
}

// Save only AIDE's package pins. Other plugin options and host settings
// continue to belong to the live config, including edits made in dev mode.
export function openCodeToggle(
  path: string,
  repo: string,
  mode: "dev" | "prod" | "status" | "validate",
  v2 = false,
  version = process.env.AIDE_RELEASE_VERSION,
) {
  if (!existsSync(path)) return "unknown";
  const target = mode === "validate" ? process.env.AIDE_TOGGLE_TARGET : mode;
  if (target === "prod" && version && !exactOpenCodeVersion(version))
    throw new Error("Expected a resolved OpenCode release version.");
  const file = path + ".aide-dev.json";
  const saved: Snapshot = existsSync(file)
    ? JSON.parse(readFileSync(file, "utf8"))
    : { repo, pins: {} };
  if (
    !isAbsolute(saved.repo) ||
    !saved.pins ||
    typeof saved.pins !== "object" ||
    Array.isArray(saved.pins) ||
    !Object.values(saved.pins).every(published)
  )
    throw new Error("Invalid AIDE development snapshot: " + file);
  const owner = saved.repo;
  checkDevOwner("OpenCode", owner, repo);
  const config = readConfig(path);
  const before = JSON.stringify(config);
  const source = (root: string) => join(root, "src", "opencode", "index.ts");
  const pkg = (root: string) => join(root, "packages", "opencode-plugin");
  let local = false,
    release = false;
  const seen = new Set<keyof Pins>();
  function select(key: keyof Pins, spec: string, owned: boolean, dev: string) {
    if (published(spec)) {
      saved.pins[key] = spec;
      release = true;
    } else if (owned) local = true;
    else return spec;
    if (seen.has(key) && (target === "dev" || target === "prod"))
      throw new Error(
        `Duplicate AIDE entries in ${path} (${key}). Consolidate them before switching.`,
      );
    seen.add(key);
    if (target === "dev") return dev;
    if (target === "prod") {
      const pin = version ? pluginSpec(version) : saved.pins[key];
      if (!exactSpec(pin)) {
        throw new Error(
          `Missing exact production pin for ${key} in ${path}. Use prod --version latest or an exact release.`,
        );
      }
      return pin;
    }
    return spec;
  }
  function plugin(key: "plugin" | "plugins", spec: string) {
    return select(
      key,
      spec,
      sameLocalFile(spec, source(owner)) ||
        sameLocalFile(spec, pkg(owner)) ||
        sameLocalFile(spec, source(pkg(owner))),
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
    if (!server || server.type === "remote" || !Array.isArray(cmd)) continue;
    const owned =
      (cmd.length === 2 &&
        cmd[1] === "mcp" &&
        (sameLocalFile(cmd[0], localBinary(owner)) ||
          sameLocalFile(cmd[0], localBinary(pkg(owner))))) ||
      (cmd.length === 3 &&
        cmd[0] === "bun" &&
        cmd[2] === "mcp" &&
        (sameLocalFile(cmd[1], join(owner, "bin", "aide-wrapper.ts")) ||
          sameLocalFile(cmd[1], join(pkg(owner), "src", "cli", "index.ts"))));
    const standard = publishedOpenCodeMcp(cmd);
    if (!owned && !standard) continue;
    const spec = select(key, standard ?? "", owned, "");
    if (mode === "dev") server.command = [localBinary(repo), "mcp"];
    if (mode === "prod" && (owned || version))
      server.command = ["bunx", "-y", spec, "mcp"];
  }
  // A mixed setup can arise when an upgrade changes just one component.
  // Report it separately but allow explicit repair and pin-preserving restore.
  const pins = [...seen].map((key) => saved.pins[key]);
  let status = "unknown";
  if (local) status = release ? "mixed" : "dev";
  else if (release)
    status =
      pins.every(exactSpec) && new Set(pins).size === 1 ? "prod" : "mixed";
  if (
    target === "dev" &&
    mode === "validate" &&
    seen.has("plugin") &&
    !["0", "1"].includes(process.env.AIDE_TOGGLE_V2 ?? "")
  ) {
    throw new Error(
      "Cannot detect the OpenCode host. Check opencode --version before switching.",
    );
  }
  if (mode === "status" || mode === "validate") return status;
  if (mode === "dev" && status !== "unknown") {
    writeSetting(
      file,
      JSON.stringify({ repo, pins: saved.pins }, null, 2) + "\n",
    );
  }
  if (before !== JSON.stringify(config))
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
  if (mode !== "status") {
    checkOpenCodeLayers(paths, root);
  }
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
