/** Inspect launch registrations without importing a plugin or running configured commands. */
import { createHash } from "node:crypto";
import {
  existsSync,
  readFileSync,
  readdirSync,
  realpathSync,
  statSync,
} from "node:fs";
import { homedir } from "node:os";
import { dirname, isAbsolute, join } from "node:path";
import * as TOML from "smol-toml";
import { inspectPi } from "./pi-dev-toggle.js";
import {
  codexEnvOverlay,
  codexOverlayProblem,
  getCodexGlobalConfigDir,
  isAideHookCommand,
} from "../src/lib/codex-home.js";
import {
  configRecord,
  nativeMcpServers,
  openCodeLayers,
} from "../src/lib/opencode-config.js";
import { configuredPluginVersion } from "../src/cli/config.js";
import {
  collectBundleCommands,
  getAntigravityGlobalConfigDir,
  getInstalledAntigravityPluginDir,
  readAntigravityMcpConfig,
} from "../src/cli/antigravity-config.js";

const record = (value: unknown) => configRecord(value) ?? {};
const list = (value: unknown): unknown[] => (Array.isArray(value) ? value : []);
const exact = /^\d+\.\d+\.\d+$/;

// Never print a raw command, parser exception, path supplied by config or
// unvalidated package spec. All of these can contain credentials.
function read(file: string) {
  if (!existsSync(file)) return {};
  const raw = readFileSync(file, "utf8");
  const data = file.endsWith(".toml")
    ? TOML.parse(raw)
    : file.endsWith(".jsonc")
      ? Bun.JSONC.parse(raw)
      : JSON.parse(raw);
  if (!configRecord(data)) throw new Error("Expected config object");
  return record(data);
}

function version(value: unknown) {
  return typeof value === "string" && exact.test(value) ? value : undefined;
}

function classify(command: string) {
  const match = command.match(
    /(?:^|\s)@jmylchreest\/aide-plugin(?:@(\S+))?(?=\s|$)/,
  );
  if (match) return version(match[1]) ?? "floating";
  if (/(?:^|[\\/])aide-plugin(?:\.cmd)?\s/.test(command)) return "floating";
  if (
    /(?:[\\/]src[\\/]cli[\\/]index\.ts|[\\/]bin[\\/]aide(?:\.exe)? mcp)/.test(
      command,
    )
  )
    return "dev";
  return "custom";
}

class Report {
  readonly notes = new Set<string>();
  readonly problems = new Set<string>();
  readonly versions = new Set<string>();
  readonly owners = new Set<string>();
  constructor(readonly repo: string) {}

  add(scope: string, component: string, pin: string, key = component) {
    if (key && this.owners.has(key))
      this.problems.add("duplicate " + component);
    if (key) this.owners.add(key);
    this.notes.add(scope + " " + component + " " + pin);
    if (pin === "floating")
      this.problems.add(component + " has no exact version");
    if (pin === "dev" || exact.test(pin)) this.versions.add(pin);
  }

  // An unqualified bunx launcher can prefer a same-name project workspace.
  // Check metadata and executable bits without invoking the binary.
  workspace(command: string) {
    if (!/^bunx (?:-y )?@jmylchreest\/aide-plugin (?:hook|mcp)\b/.test(command))
      return;
    const path = join(this.repo, "node_modules/@jmylchreest/aide-plugin");
    if (!existsSync(join(path, "package.json"))) return;
    const pkg = read(join(path, "package.json"));
    if (pkg.name !== "@jmylchreest/aide-plugin") return;
    this.problems.add(
      "local workspace may shadow bunx (" +
        (version(pkg.version) ?? "unknown version") +
        ")",
    );
    const cli = join(path, "src/cli/index.ts");
    if (
      !existsSync(cli) ||
      (process.platform !== "win32" && !(statSync(cli).mode & 0o111))
    )
      this.problems.add("workspace entry point missing or non-executable");
  }

  snapshot(file: string) {
    if (!existsSync(file)) return;
    const owner = read(file).repo;
    if (typeof owner !== "string" || !isAbsolute(owner))
      throw new Error("Invalid owner");
    if (existsSync(owner) && realpathSync(owner) === this.repo)
      this.notes.add("dev owner is this checkout");
    else this.problems.add("dev owner is another or missing checkout");
  }

  mcp(scope: string, value: unknown, key = "MCP", fallback?: string) {
    const entry = record(value);
    if (
      !Object.keys(entry).length ||
      entry.enabled === false ||
      entry.disabled === true
    )
      return;
    const argv = Array.isArray(entry.command)
      ? entry.command
      : [entry.command, ...list(entry.args)];
    this.workspace(argv.join(" "));
    const pin = classify(argv.join(" "));
    this.add(scope, "MCP", pin === "custom" && fallback ? fallback : pin, key);
  }
}

function codexHooks(out: Report, scope: string, file: string) {
  const limits = new Set<number>();
  for (const [event, groups] of Object.entries(record(read(file).hooks))) {
    for (const group of list(groups)) {
      const matcher = record(group).matcher ?? "*";
      for (const hook of list(record(group).hooks)) {
        const { command, additionalContextLimit: limit } = record(hook);
        if (typeof command !== "string" || !isAideHookCommand(command))
          continue;
        out.workspace(command);
        const name = command.split(" ").at(-1) ?? "";
        out.add(
          scope,
          "hooks",
          classify(command),
          event + "/" + matcher + "/" + name,
        );
        if (
          ![
            "session-start",
            "skill-injector",
            "subagent-tracker",
            "write-guard",
            "pre-tool-enforcer",
            "context-guard",
            "search-enrichment",
            "comment-checker",
          ].includes(name)
        )
          continue;
        if (
          typeof limit !== "number" ||
          !Number.isSafeInteger(limit) ||
          limit <= 0
        )
          out.problems.add("missing or invalid additionalContextLimit");
        else limits.add(limit);
      }
    }
  }
  if (limits.size)
    out.notes.add(scope + " hook limits " + [...limits].join(", "));
}

function codex(out: Report) {
  const home = getCodexGlobalConfigDir();
  let userServer: unknown;
  for (const dir of new Set([home, join(out.repo, ".codex")])) {
    const scope = dir === home ? "user" : "project";
    const cfg = read(join(dir, "config.toml"));
    out.snapshot(join(dir, "aide-dev-toggle/state.json"));
    const aide = record(cfg.mcp_servers).aide;
    if (scope === "user") userServer = aide;
    if (scope === "project" && codexEnvOverlay(aide)) {
      const problem = codexOverlayProblem(aide, userServer);
      if (problem) out.problems.add(problem);
      else out.notes.add("project inherits user MCP with environment overrides");
    } else out.mcp(scope, aide);
    codexHooks(out, scope, join(dir, "hooks.json"));
    if (cfg.hooks) codexHooks(out, scope + " inline", join(dir, "config.toml"));
    for (const [key, entry] of Object.entries(record(cfg.plugins))) {
      if (!/^aide@[\w.-]+$/.test(key) || record(entry).enabled === false)
        continue;
      const market = key.slice(5);
      if (market === "." || market === "..") continue;
      const cache = join(home, "plugins/cache", market, "aide");
      const candidates = existsSync(cache)
        ? readdirSync(cache).filter((item) => exact.test(item))
        : [];
      // Cached releases can outlive upgrades. Never infer an active version
      // from ordering or pick one of several historical directories.
      const pin =
        version(record(entry).version) ??
        (candidates.length === 1 ? candidates[0] : undefined);
      const mcp =
        record(record(record(entry).mcp_servers).aide).enabled !== false;
      if (!pin) {
        out.notes.add("marketplace enabled, active version unknown");
        if (mcp) out.add("marketplace", "MCP", "unknown");
        continue;
      }
      const root = join(cache, pin);
      const manifest = read(join(root, ".codex-plugin/plugin.json"));
      const label = version(manifest.version) ?? "unknown";
      out.notes.add("cached marketplace plugin " + label);
      out.add("marketplace", "plugin", label);
      if (mcp) out.mcp("marketplace", record(manifest.mcpServers).aide);
      codexHooks(out, "marketplace", join(root, "hooks/hooks.json"));
    }
  }
}

function opencode(out: Report) {
  const seen = new Set<string>();
  for (const file of openCodeLayers(out.repo)) {
    if (!existsSync(file) || seen.has(realpathSync(file))) continue;
    seen.add(realpathSync(file));
    out.snapshot(file + ".aide-dev.json");
    const cfg = read(file);
    for (const key of ["plugin", "plugins"] as const) {
      const scope = key === "plugin" ? "v1" : "v2";
      for (const item of list(cfg[key])) {
        const pin = configuredPluginVersion({ [key]: [item] }, dirname(file));
        if (pin === null) continue;
        out.add(
          scope,
          "plugin",
          pin.startsWith("local:") ? "dev" : (version(pin) ?? "floating"),
          key,
        );
      }
      const mcp = record(cfg.mcp);
      out.mcp(
        scope,
        key === "plugin" ? mcp.aide : nativeMcpServers(mcp.servers)?.aide,
        scope + " MCP",
      );
    }
  }
}

function antigravity(out: Report) {
  for (const scope of ["user", "project"] as const) {
    const dir =
      scope === "user"
        ? getAntigravityGlobalConfigDir()
        : join(out.repo, ".agents");
    const root = getInstalledAntigravityPluginDir(scope, out.repo);
    out.snapshot(join(dir, "aide-dev-toggle/antigravity-prod.json"));
    if (root) {
      const manifest = [
        "plugin.json",
        ".antigravity-plugin/plugin.json",
        ".gemini-plugin/plugin.json",
      ].find((f) => existsSync(join(root, f)));
      const pin =
        (manifest && version(read(join(root, manifest)).version)) || "unknown";
      out.add("native", "plugin", pin);
      out.mcp(
        "native",
        record(read(join(root, "mcp_config.json")).mcpServers).aide,
        "MCP",
        pin,
      );
      if (read(join(root, "hooks.json")).aide) out.add("native", "hooks", pin);
    }
    out.mcp(scope, readAntigravityMcpConfig(join(dir, "mcp_config.json")).mcpServers?.aide);
    const hooks = record(read(join(dir, "hooks.json")).aide);
    if (hooks.enabled === false) continue;
    const commands = collectBundleCommands(hooks);
    for (const command of commands) out.workspace(command);
    for (const pin of new Set(commands.map(classify)))
      out.add(scope, "hooks", pin);
    if (commands.length > new Set(commands).size)
      out.problems.add("duplicate hooks");
  }
}

function claude(out: Report) {
  const home = process.env.CLAUDE_CONFIG_DIR || join(homedir(), ".claude");
  const plugins = record(
    read(join(home, "plugins/installed_plugins.json")).plugins,
  );
  const enabled = {};
  for (const path of [
    join(home, "settings.json"),
    join(out.repo, ".claude/settings.json"),
    join(out.repo, ".claude/settings.local.json"),
  ]) {
    Object.assign(enabled, record(read(path).enabledPlugins));
  }
  for (const [key, entries] of Object.entries(plugins)) {
    if (!key.startsWith("aide@") || record(enabled)[key] === false) continue;
    for (const item of list(entries)) {
      const { projectPath, installPath, version: registered } = record(item);
      if (projectPath && projectPath !== out.repo) continue;
      const pin = version(registered);
      if (pin) out.notes.add("registered plugin " + pin);
      if (
        typeof installPath !== "string" ||
        !isAbsolute(installPath) ||
        !existsSync(join(installPath, ".claude-plugin/plugin.json"))
      ) {
        out.problems.add("installed plugin manifest missing");
        continue;
      }
      const manifest = read(join(installPath, ".claude-plugin/plugin.json"));
      const active =
        realpathSync(installPath) === out.repo
          ? "dev"
          : (version(manifest.version) ?? "unknown");
      out.add("marketplace", "plugin", active);
      if (pin && active !== pin && active !== "dev")
        out.problems.add("registered version differs from manifest");
      out.mcp("marketplace", record(manifest.mcpServers).aide, "MCP", active);
      if (manifest.hooks) out.add("marketplace", "hooks", active);
    }
  }
  out.mcp("project", record(read(join(out.repo, ".mcp.json")).mcpServers).aide);
}

// Registry entries are observations, not a health check. Do not open sockets
// named by configuration or launch any registered binary to probe it.
function daemon(repo: string) {
  const id = createHash("sha256").update(repo).digest("hex");
  const entry = read(join(homedir(), ".aide", "instances", id + ".json"));
  if (entry.project_root !== repo || typeof entry.version !== "string") return;
  return entry.version.match(/^v?(\d+\.\d+\.\d+)(?:\+[-\w.]+)?$/)?.[1];
}

function pi(out: Report) {
  let mcpDisabled = false;
  for (const p of inspectPi(out.repo)) {
    if (p.saved) out.snapshot(p.state);
    if (p.mode === "mixed") out.problems.add("duplicate Pi packages");
    if (p.direct) out.add(p.scope, "extension", "dev");
    if (p.mode !== "not-installed") out.add(p.scope, "extension", p.mode);
    if (p.disabled) out.problems.add("Pi extension filtered out");
    if (p.saved && p.src !== p.owner) out.problems.add("Pi package differs from snapshot");
    if (record(read(join(p.dir, "mcp.json")).mcpServers).aide !== undefined)
      out.notes.add(p.scope + " mcp.json overrides extension MCP");
    for (const filter of list(p.settings.extensions)) {
      if (filter === "-builtin:mcp") mcpDisabled = true;
      if (filter === "+builtin:mcp") mcpDisabled = false;
    }
  }
  if (out.owners.has("extension")) {
    if (mcpDisabled) out.problems.add("built-in MCP disabled");
    out.notes.add("session MCP: verify with /mcp inside Pi");
  }
}

const hosts = { codex, opencode, antigravity, claude, pi };
function doctor(repo: string, filter: string) {
  if (!Object.hasOwn(hosts, filter) && filter !== "all")
    throw new Error("Invalid platform");
  let issues = 0;
  const root = realpathSync(repo);
  let registered;
  try {
    registered = daemon(root);
  } catch {
    console.log("AIDE daemon registration unreadable");
  }
  console.log(
    "AIDE daemon registration",
    registered ?? "unknown",
    "(liveness unverified)",
  );
  for (const [name, inspect] of Object.entries(hosts)) {
    if (name !== filter && filter !== "all") continue;
    const out = new Report(root);
    try {
      inspect(out);
    } catch {
      out.problems.add("unreadable or malformed settings");
    }
    if (out.versions.size > 1) out.problems.add("version mismatch");
    if (
      registered &&
      [...out.versions].some((pin) => pin !== "dev" && pin !== registered)
    )
      out.notes.add("daemon registration differs, check instance_info");
    console.log(name, [...out.notes].join(", ") || "no detected registrations");
    for (const message of out.problems) console.log("  !", message);
    issues += out.problems.size;
  }
  return issues ? 1 : 0;
}

if (import.meta.main) {
  try {
    process.exitCode = doctor(process.argv[2], process.argv[3] ?? "all");
  } catch {
    console.error(
      "Could not inspect checkout. Usage: bun scripts/harness-doctor.ts <repo> [codex|opencode|antigravity|claude|pi|all]",
    );
    process.exitCode = 2;
  }
}
