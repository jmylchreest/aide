/** Reversible Codex configuration changes used by aide-dev-toggle.sh. */
import {
  cpSync,
  readdirSync,
  rmdirSync,
  existsSync,
  mkdirSync,
  readFileSync,
  rmSync,
} from "fs";
import { join, resolve } from "path";
import { checkDevOwner, sameLocalFile, writeSetting } from "./dev-settings.js";
import { codexEnvOverlay } from "../lib/codex-home.js";
import * as TOML from "smol-toml";
import { packageLauncher, quoteArgument } from "../lib/release-launcher.js";
import {
  bundledCodexHooks,
  generateHooksJson,
  isAideHookCommand,
  managedCodexServer,
  refreshPackageMcp,
} from "./codex-config.js";

type Table = Record<string, any>;
type Hooks = ReturnType<typeof generateHooksJson>;
export interface CodexDevPaths {
  repo: string;
  configDir: string;
  skillsDir: string;
}
interface Snapshot {
  version?: number;
  repo: string;
  mcp?: Table;
  plugins: Record<string, { enabled?: boolean; mcp?: { enabled?: boolean } }>;
  hooksFeature?: boolean;
  hooks: Hooks;
  skills: string[];
  devSkills: string[];
  manifest?: string;
}

const STATE_DIR = "aide-dev-toggle";
const MANIFEST = ".aide-skills.json";
const BINARY = process.platform === "win32" ? "aide.exe" : "aide";

function isLocalHook(command: string, paths: CodexDevPaths): boolean {
  const cli = join(paths.repo, "src", "cli", "index.ts");
  if (
    [cli, quoteArgument(cli)].some((path) =>
      command.startsWith("bun " + path + " hook "),
    )
  )
    return true;
  // Recognize the explicit script argument in aide's generated runner command.
  // Decode only our quoting form, without shell execution or interpolation.
  const argument = command.match(/^\S+\s+(.+?)\s+hook(?:\s|$)/)?.[1];
  if (!argument) return false;
  let candidate = argument;
  if (argument.startsWith("'") && argument.endsWith("'")) {
    candidate = argument.slice(1, -1).replace(/'\\''/g, "'");
    if (quoteArgument(candidate) !== argument) return false;
  } else if (argument.startsWith('"') && argument.endsWith('"')) {
    candidate = argument.slice(1, -1).replace(/\\"/g, '"');
    if (quoteArgument(candidate) !== argument) return false;
  }
  return sameLocalFile(candidate, cli);
}

function isLocalMcp(mcp: Table, paths: CodexDevPaths): boolean {
  return (
    sameLocalFile(mcp.command, join(paths.repo, "bin", BINARY)) ||
    (mcp.args ?? []).some((arg: string) =>
      [
        join(paths.repo, "bin", "aide-wrapper.ts"),
        join(paths.repo, "src", "cli", "index.ts"),
      ].some((expected) => sameLocalFile(arg, expected)),
    )
  );
}

function readJson<T>(path: string, fallback: T): T {
  return existsSync(path)
    ? (JSON.parse(readFileSync(path, "utf8")) as T)
    : fallback;
}

function readConfig(paths: CodexDevPaths): Table {
  const path = join(paths.configDir, "config.toml");
  return existsSync(path) ? TOML.parse(readFileSync(path, "utf8")) : {};
}

function selectHooks(hooks: Hooks, aide: boolean): Hooks {
  return {
    ...hooks,
    hooks: Object.fromEntries(
      Object.entries(hooks.hooks).flatMap(([event, matchers]) => {
        const selected = matchers
          .map((matcher) => ({
            ...matcher,
            hooks: matcher.hooks.filter(
              (hook) => isAideHookCommand(hook.command) === aide,
            ),
          }))
          .filter((matcher) => matcher.hooks.length > 0);
        return selected.length ? [[event, selected]] : [];
      }),
    ),
  };
}

function mergeHooks(current: Hooks, aide: Hooks): Hooks {
  const result = selectHooks(current, false);
  for (const [event, matchers] of Object.entries(aide.hooks)) {
    result.hooks[event] = [...(result.hooks[event] ?? []), ...matchers];
  }
  return result;
}

function publishedHooks(
  current: Hooks,
  saved: Hooks,
  paths: CodexDevPaths,
): Hooks {
  const published = selectHooks(current, true);
  for (const [event, matchers] of Object.entries(published.hooks)) {
    published.hooks[event] = matchers
      .map((matcher) => ({
        ...matcher,
        hooks: matcher.hooks.filter(
          (hook) => !isLocalHook(hook.command, paths),
        ),
      }))
      .filter((matcher) => matcher.hooks.length > 0);
    if (!published.hooks[event].length) delete published.hooks[event];
  }
  return { hooks: { ...saved.hooks, ...published.hooks } };
}

function pluginEntries(config: Table): [string, Table][] {
  return Object.entries(config.plugins ?? {}).filter(([key]) =>
    key.startsWith("aide@"),
  ) as [string, Table][];
}

function snapshotPath(paths: CodexDevPaths): string {
  return join(paths.configDir, STATE_DIR, "state.json");
}

function readSnapshot(paths: CodexDevPaths): Snapshot | null {
  const state = readJson<Snapshot | null>(snapshotPath(paths), null);
  if (!state) return null;
  checkDevOwner("Codex", state.repo, paths.repo);
  return state;
}

/** Exact event/matcher/hook identities; different regexes may still overlap. */
export function codexAideHookRegistrations(paths: CodexDevPaths): string[] {
  const hooks = readJson<Hooks>(join(paths.configDir, "hooks.json"), {
    hooks: {},
  });
  return Object.entries(selectHooks(hooks, true).hooks).flatMap(
    ([event, groups]) =>
      groups.flatMap((group) =>
        group.hooks.flatMap((hook) => {
          const name = hook.command.match(/\bhook\s+([\w-]+)(?:\s|$)/)?.[1];
          return name
            ? [JSON.stringify([event, group.matcher ?? null, name])]
            : [];
        }),
      ),
  );
}

export function codexDevMode(
  paths: CodexDevPaths,
): "dev" | "prod" | "mixed" | "not-installed" {
  const state = readSnapshot(paths);
  if (state && !existsSync(state.repo)) return "mixed";
  const config = readConfig(paths);
  const hooks = readJson<Hooks>(join(paths.configDir, "hooks.json"), {
    hooks: {},
  });
  const commands = Object.values(selectHooks(hooks, true).hooks).flatMap(
    (matchers) =>
      matchers.flatMap((matcher) => matcher.hooks.map((hook) => hook.command)),
  );
  const states: boolean[] = [];
  const pins = new Set<string>();
  for (const cmd of [...commands, ...(config.mcp_servers?.aide?.args ?? [])]) {
    if (typeof cmd !== "string") continue;
    const match = cmd.match(
      /(?:^| )@jmylchreest\/aide-plugin(?:@(\S+))?(?: |$)/,
    );
    if (match) pins.add(match[1] ?? "floating");
  }
  if (pins.size > 1 || [...pins].some((v) => !/^\d+\.\d+\.\d+$/.test(v)))
    return "mixed";
  const overlay =
    resolve(paths.configDir) === resolve(paths.repo, ".codex") &&
    codexEnvOverlay(config.mcp_servers?.aide);
  if (config.mcp_servers?.aide && !overlay) {
    const mcp = config.mcp_servers.aide;
    states.push(isLocalMcp(mcp, paths));
  }
  for (const [, plugin] of pluginEntries(config)) {
    if (plugin.enabled !== false && plugin.mcp_servers?.aide?.enabled !== false)
      states.push(false);
  }
  states.push(...commands.map((command) => isLocalHook(command, paths)));
  if (states.length === 0) {
    if (existsSync(snapshotPath(paths))) return "mixed";
    return pluginEntries(config).some(([, plugin]) => plugin.enabled !== false)
      ? "prod"
      : "not-installed";
  }
  return states.every(Boolean)
    ? "dev"
    : states.some(Boolean)
      ? "mixed"
      : "prod";
}

function validateSkillNames(names: string[]): void {
  if (!Array.isArray(names) || names.some((name) => !/^[\w-]+$/.test(name))) {
    throw new Error(
      "Invalid aide skills manifest; refusing to change skill directories",
    );
  }
}

// Migrate snapshots from the old toggle, which replaced installed skills with
// loose development copies. New toggles leave skill installation to the installer.
function restoreLegacySkills(paths: CodexDevPaths, state: Snapshot): void {
  validateSkillNames(state.skills);
  validateSkillNames(state.devSkills);
  if (state.skills.length === 0 && state.devSkills.length === 0) return;
  for (const name of new Set([...state.devSkills, ...state.skills])) {
    rmSync(join(paths.skillsDir, name), { recursive: true, force: true });
    const backup = join(paths.configDir, STATE_DIR, "skills", name);
    if (existsSync(backup))
      cpSync(backup, join(paths.skillsDir, name), { recursive: true });
  }
  const manifestPath = join(paths.skillsDir, MANIFEST);
  if (state.manifest === undefined) rmSync(manifestPath, { force: true });
  else writeSetting(manifestPath, state.manifest);
  state.skills = [];
  state.devSkills = [];
  delete state.manifest;
}

export function switchCodexDev(
  paths: CodexDevPaths,
  mode: "dev" | "prod",
  hookPolicy: "local" | "inherit" = "local",
): string {
  const config = readConfig(paths);
  const hooksPath = join(paths.configDir, "hooks.json");
  const hooks = readJson<Hooks>(hooksPath, { hooks: {} });
  const backupDir = join(paths.configDir, STATE_DIR);
  let state = readSnapshot(paths);
  const hasSnapshot = Boolean(state);
  if (!state && codexDevMode(paths) === "not-installed")
    return "not installed - skipping";
  const release = process.env.AIDE_RELEASE_VERSION;
  if (mode === "prod" && !state && !release && codexDevMode(paths) === "prod")
    return "already in prod mode";
  if (pluginEntries(config).some(([, plugin]) => plugin.enabled !== false)) {
    if (mode === "dev" && bundledCodexHooks(paths.configDir))
      throw new Error(
        "Use an isolated CODEX_HOME for development with bundled hooks. The installed plugin remains unchanged.",
      );
    if (release && mode === "prod")
      throw new Error(
        "Codex marketplace owns this release. Upgrade through the marketplace.",
      );
  }

  const manifestPath = join(paths.skillsDir, MANIFEST);
  const owned = readJson<{ skills: string[] }>(manifestPath, {
    skills: [],
  }).skills;
  validateSkillNames(owned);

  const ownerPaths = { ...paths, repo: resolve(state?.repo ?? paths.repo) };
  const server = config.mcp_servers?.aide;
  if (
    server &&
    mode === "dev" &&
    !isLocalMcp(server, ownerPaths) &&
    !managedCodexServer(server)
  ) {
    const direct =
      server.command === "bunx" &&
      Array.isArray(server.args) &&
      /^(?:-y )?@jmylchreest\/aide-plugin@\d+\.\d+\.\d+ mcp$/.test(
        server.args.join(" "),
      );
    if (!direct)
      throw new Error(
        "Custom Codex MCP entry. Use an isolated --profile for development.",
      );
  }
  for (const group of Object.values(hooks.hooks).flat()) {
    for (const hook of group.hooks) {
      if (
        hook.command?.startsWith("bun ") &&
        isAideHookCommand(hook.command) &&
        !isLocalHook(hook.command, ownerPaths)
      )
        throw new Error(
          "Unrecognized local Codex command. Use an isolated --profile.",
        );
    }
  }
  if (mode === "dev" && !existsSync(join(paths.repo, "bin", BINARY))) {
    throw new Error(`Build bin/${BINARY} before enabling Codex dev mode`);
  }
  if (!state) {
    const prodHooks = selectHooks(hooks, true);
    const prodMcp = config.mcp_servers?.aide;
    state = {
      version: 2,
      repo: resolve(paths.repo),
      mcp: prodMcp,
      plugins: Object.fromEntries(
        pluginEntries(config).map(([key, value]) => [
          key,
          {
            enabled: value.enabled,
            mcp: { enabled: value.mcp_servers?.aide?.enabled },
          },
        ]),
      ),
      hooksFeature: config.features?.hooks,
      hooks: prodHooks,
      skills: [],
      devSkills: [],
    };
  }
  if (mode === "dev" && state.repo !== paths.repo && !existsSync(state.repo)) {
    state.repo = resolve(paths.repo);
  }
  if (mode === "prod") {
    // A missing snapshot is not permission to infer a release from this checkout.
    const mcp = state.mcp;
    const commands = Object.values(state.hooks.hooks)
      .flat()
      .flatMap((group) => group.hooks.map((h) => h.command));
    const pins = new Set<string>();
    for (const cmd of [...(mcp?.args ?? []), ...commands]) {
      const pin =
        typeof cmd === "string" &&
        cmd.match(
          /(?:^| )@jmylchreest\/aide-plugin@(\d+\.\d+\.\d+)(?: |$)/,
        )?.[1];
      if (pin) pins.add(pin);
    }
    if (pins.size > 1 && !release)
      throw new Error(
        "Conflicting saved Codex releases. Select prod --version explicitly.",
      );
    const [savedPin] = pins;
    const choose = () => {
      if (!(release || savedPin))
        throw new Error(
          "No saved Codex release. Select prod --version latest or an exact version.",
        );
      return packageLauncher((release || savedPin)!);
    };
    if (
      mcp?.command === "bunx" &&
      !managedCodexServer(mcp) &&
      (release || mcp.args?.includes("@jmylchreest/aide-plugin@latest"))
    ) {
      throw new Error(
        "Codex has a direct user pin or custom launcher. Review it before changing releases.",
      );
    }
    if (
      release &&
      commands.some((cmd) =>
        /^bunx (?:-y )?@jmylchreest\/aide-plugin@/.test(cmd),
      )
    )
      throw new Error(
        "Codex has directly pinned hooks. Review them before changing releases.",
      );
    if (mcp && isLocalMcp(mcp, ownerPaths)) {
      const launcher = choose();
      const env = { ...mcp.env };
      for (const key of ["AIDE_PLUGIN_ROOT", "CLAUDE_PLUGIN_ROOT"])
        if (sameLocalFile(env[key], ownerPaths.repo)) delete env[key];
      state.mcp = {
        ...mcp,
        command: launcher.mcpCommand,
        args: launcher.mcpArgs,
        env,
      };
    } else if (
      mcp?.command === "bunx" &&
      (release || mcp.args?.includes("@jmylchreest/aide-plugin"))
    ) {
      refreshPackageMcp(mcp, choose().mcpArgs);
    }
    for (const groups of Object.values(state.hooks.hooks)) {
      for (const hook of groups.flatMap((group) => group.hooks)) {
        if (
          !isLocalHook(hook.command, ownerPaths) &&
          !/^bunx (?:-y )?@jmylchreest\/aide-plugin hook /.test(hook.command) &&
          !(
            release &&
            /^bunx --bun --package @jmylchreest\/aide-plugin@\d+\.\d+\.\d+ aide-plugin hook /.test(
              hook.command,
            )
          )
        )
          continue;
        const name = hook.command.split(" ").at(-1);
        const prefix = choose().hookPrefix;
        hook.command = prefix + " " + name;
        const spec = Object.values(generateHooksJson(prefix, paths.repo).hooks)
          .flat()
          .flatMap((group) => group.hooks)
          .find((h) => h.command === hook.command);
        if (spec?.additionalContextLimit !== undefined)
          hook.additionalContextLimit = spec.additionalContextLimit;
      }
    }
  }
  const legacyPluginOverride =
    !state.version || state.skills.length > 0 || state.devSkills.length > 0;
  restoreLegacySkills(paths, state);
  state.version = 2;
  if (mode === "dev") {
    const currentMcp = config.mcp_servers?.aide;
    if (currentMcp && !isLocalMcp(currentMcp, ownerPaths))
      state.mcp = currentMcp;
    state.hooks = publishedHooks(hooks, state.hooks, ownerPaths);
    for (const [key, plugin] of pluginEntries(config)) {
      if (!(key in state.plugins))
        state.plugins[key] = {
          enabled: plugin.enabled,
          mcp: { enabled: plugin.mcp_servers?.aide?.enabled },
        };
      const saved = state.plugins[key];
      saved.mcp ??= { enabled: plugin.mcp_servers?.aide?.enabled };
      // Legacy state may have been saved before its whole-plugin override was migrated.
      if (legacyPluginOverride && plugin.enabled === false) {
        if (saved.enabled === undefined) delete plugin.enabled;
        else plugin.enabled = saved.enabled;
      }
      plugin.mcp_servers ??= {};
      plugin.mcp_servers.aide ??= {};
      plugin.mcp_servers.aide.enabled = false;
    }
    // Call the build directly: the published wrapper prefers npm's bundled binary.
    config.mcp_servers ??= {};
    config.mcp_servers.aide = {
      ...config.mcp_servers.aide,
      command: join(paths.repo, "bin", BINARY),
      args: ["mcp"],
      enabled: true,
      env: { ...config.mcp_servers.aide?.env, AIDE_PLUGIN_ROOT: paths.repo },
    };
    delete config.mcp_servers.aide.url;
    config.features ??= {};
    config.features.hooks = true;
    mkdirSync(backupDir, { recursive: true, mode: 0o700 });
    writeSetting(snapshotPath(paths), JSON.stringify(state, null, 2) + "\n");
    writeSetting(
      join(paths.configDir, "config.toml"),
      TOML.stringify(config) + "\n",
    );
    const prefix = `bun ${quoteArgument(join(paths.repo, "src", "cli", "index.ts"))} hook`;
    writeSetting(
      hooksPath,
      JSON.stringify(
        mergeHooks(
          hooks,
          hookPolicy === "inherit"
            ? { hooks: {} }
            : generateHooksJson(prefix, paths.repo),
        ),
        null,
        2,
      ) + "\n",
    );
    return hookPolicy === "inherit"
      ? "dev mode (local binary; hooks inherited from Global; installed skills unchanged)"
      : "dev mode (local binary and hooks; installed skills unchanged)";
  }

  if (!state) throw new Error("Missing Codex dev snapshot");
  validateSkillNames(state.skills);
  validateSkillNames(state.devSkills);
  config.mcp_servers ??= {};
  const currentMcp = config.mcp_servers.aide;
  if (
    currentMcp &&
    (isLocalMcp(currentMcp, ownerPaths) ||
      (release && currentMcp === state.mcp))
  ) {
    // Only restore fields the toggle replaced. Merging the whole snapshot
    // would bring back settings and environment variables the user removed.
    const restored = { ...currentMcp };
    const saved = state.mcp ?? {};
    for (const key of ["command", "args", "url", "enabled"]) {
      if (key === "enabled" && currentMcp.enabled !== true) continue;
      if (saved[key] === undefined) delete restored[key];
      else restored[key] = saved[key];
    }
    const env = { ...currentMcp.env };
    if (sameLocalFile(env.AIDE_PLUGIN_ROOT, ownerPaths.repo)) {
      if (saved.env?.AIDE_PLUGIN_ROOT === undefined)
        delete env.AIDE_PLUGIN_ROOT;
      else env.AIDE_PLUGIN_ROOT = saved.env.AIDE_PLUGIN_ROOT;
    }
    // Pre-toggle installs could also point Claude's root at the checkout.
    if (
      saved.env?.CLAUDE_PLUGIN_ROOT === undefined &&
      sameLocalFile(env.CLAUDE_PLUGIN_ROOT, ownerPaths.repo)
    )
      delete env.CLAUDE_PLUGIN_ROOT;
    if (Object.keys(env).length) restored.env = env;
    else delete restored.env;
    if (state.mcp) config.mcp_servers.aide = restored;
    else delete config.mcp_servers.aide;
  }
  if (Object.keys(config.mcp_servers).length === 0) delete config.mcp_servers;
  for (const [key, saved] of Object.entries(state.plugins)) {
    const plugin = config.plugins?.[key];
    if (!plugin) continue;
    if (legacyPluginOverride && plugin.enabled === false) {
      if (saved.enabled === undefined) delete plugin.enabled;
      else plugin.enabled = saved.enabled;
    }
    if (saved.mcp && plugin.mcp_servers?.aide) {
      if (plugin.mcp_servers.aide.enabled !== false) continue;
      if (saved.mcp.enabled === undefined)
        delete plugin.mcp_servers.aide.enabled;
      else plugin.mcp_servers.aide.enabled = saved.mcp.enabled;
      if (Object.keys(plugin.mcp_servers.aide).length === 0)
        delete plugin.mcp_servers.aide;
      if (Object.keys(plugin.mcp_servers).length === 0)
        delete plugin.mcp_servers;
    }
  }
  config.features ??= {};
  if (config.features.hooks === true) {
    if (state.hooksFeature === undefined) delete config.features.hooks;
    else config.features.hooks = state.hooksFeature;
  }
  if (Object.keys(config.features).length === 0) delete config.features;
  writeSetting(
    join(paths.configDir, "config.toml"),
    TOML.stringify(config) + "\n",
  );
  writeSetting(
    hooksPath,
    JSON.stringify(
      mergeHooks(
        hooks,
        hasSnapshot
          ? publishedHooks(hooks, state.hooks, ownerPaths)
          : state.hooks,
      ),
      null,
      2,
    ) + "\n",
  );
  rmSync(snapshotPath(paths), { force: true });
  if (existsSync(backupDir) && !readdirSync(backupDir).length)
    rmdirSync(backupDir);
  return "prod mode (saved setup restored)";
}
