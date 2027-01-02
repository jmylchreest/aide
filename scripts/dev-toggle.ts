/** Cross-platform development entry point. Only selected installations are touched. */
import { createHash } from "node:crypto";
import { execFileSync, spawnSync } from "node:child_process";
import {
  copyFileSync,
  cpSync,
  existsSync,
  lstatSync,
  mkdirSync,
  readFileSync,
  readlinkSync,
  realpathSync,
  renameSync,
  rmSync,
  symlinkSync,
  writeFileSync,
} from "node:fs";
import { homedir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { parseArgs } from "node:util";
import * as TOML from "smol-toml";
import { resolveRelease, quoteArgument } from "../src/lib/release-launcher.js";
import { generateHooksJson } from "../src/cli/codex-config.js";
import {
  checkDevOwner,
  sameLocalFile,
  writeSetting,
} from "../src/cli/dev-settings.js";
import { getCodexGlobalConfigDir } from "../src/lib/codex-home.js";
import { getGlobalConfigPath } from "../src/lib/opencode-config.js";
import { stageMarketplace } from "./stage-marketplace.js";
import { piLocations, piToggle } from "./pi-dev-toggle.js";

const { values, positionals } = parseArgs({
  allowPositionals: true,
  options: {
    repo: { type: "string" },
    platform: { type: "string" },
    version: { type: "string" },
    profile: { type: "string" },
    "skip-build": { type: "boolean" },
    scope: { type: "string" },
  },
});
const repo = realpathSync(values.repo ?? resolve(import.meta.dirname, ".."));
const platform = values.platform ?? "all";
const scope = values.scope ?? "both";
const selected = (name: string) => platform === "all" || name === platform;
const home = homedir();
const ext = process.platform === "win32" ? ".exe" : "";
const binary = join(repo, "bin", "aide" + ext);
const dashboard = join(home, ".aide", "dashboard-dev.path");
const web = join(repo, "bin", "aide-web" + ext);
const packageBinary = join(
  repo,
  "packages",
  "opencode-plugin",
  "bin",
  "aide" + ext,
);
const oc = [getGlobalConfigPath(), join(repo, "opencode.json")].filter(
  (_, i) => scope === "both" || (scope === "user" ? i === 0 : i === 1),
);
const cx = [getCodexGlobalConfigDir(), join(repo, ".codex")];
const ag = [
  process.env.ANTIGRAVITY_CONFIG_DIR?.trim() || join(home, ".gemini", "config"),
  join(repo, ".agents"),
];

function invoke(script: string, args: string[]) {
  try {
    return execFileSync(
      process.execPath,
      [join(repo, "scripts", script + ".ts"), ...args],
      {
        encoding: "utf8",
        stdio: ["ignore", "pipe", "pipe"],
        env: process.env,
      },
    ).trim();
  } catch (e) {
    const err = e as { stderr?: string; stdout?: string };
    throw new Error(err.stderr?.trim() || err.stdout?.trim() || String(e), {
      cause: e,
    });
  }
}
function host(name: string, action: string) {
  if (name === "pi") return piToggle(repo, scope, platform === "pi", action);
  return invoke(name + "-dev-toggle", [
    action,
    repo,
    ...(name === "opencode" ? oc : []),
  ]);
}
const hosts = ["codex", "antigravity", "opencode", "pi"].filter(selected);
function ocMajor() {
  try {
    return execFileSync("opencode", ["--version"], {
      encoding: "utf8",
      timeout: 5000,
    }).match(/(?:^|\s)v?([12])\./)?.[1];
  } catch {
    return undefined;
  }
}
function build() {
  if (!values["skip-build"]) {
    execFileSync(
      "make",
      [
        "build",
        ...(platform === "all" && !values.profile && scope !== "project"
          ? ["build-web"]
          : []),
      ],
      { cwd: repo, stdio: "inherit" },
    );
  }
  console.log(execFileSync(binary, ["version"], { encoding: "utf8" }).trim());
}
// A disposable profile must run away from this checkout. Copy the installed
// runtime closure and leave the workspace's optional binary packages behind.
function copyDeps(source: string, to: string, pkg = to) {
  const metadata = JSON.parse(
    readFileSync(join(source, "package.json"), "utf8"),
  );
  for (const name of Object.keys(metadata.dependencies ?? {})) {
    const nested = join(source, "node_modules", name);
    const hoisted = !existsSync(nested);
    const from = hoisted ? join(repo, "node_modules", name) : nested;
    const target = join(hoisted ? pkg : to, "node_modules", name);
    if (existsSync(target)) continue;
    if (!existsSync(from))
      throw new Error(
        "Run bun install before staging a profile. Missing " + name,
      );
    cpSync(realpathSync(from), target, {
      recursive: true,
      filter: (path) =>
        !path.endsWith("/node_modules") && !path.endsWith("\\node_modules"),
    });
    copyDeps(realpathSync(from), target, pkg);
  }
}

function profileLauncher(
  profile: string,
  root: string,
  args: string[] = [],
  standalone = false,
) {
  const file = join(profile, platform + ".mjs");
  const settings = {
    HOME: profile,
    USERPROFILE: profile,
    XDG_CONFIG_HOME: join(profile, ".config"),
    XDG_CACHE_HOME: join(profile, ".cache"),
    XDG_DATA_HOME: join(profile, ".local", "share"),
    XDG_STATE_HOME: join(profile, ".local", "state"),
    CODEX_HOME: join(profile, ".codex"),
    PI_CODING_AGENT_DIR: join(profile, ".pi", "agent"),
    CLAUDE_CONFIG_DIR: join(profile, ".claude"),
    ANTIGRAVITY_CONFIG_DIR: join(profile, ".gemini", "config"),
    AIDE_PROJECT_ROOT: join(profile, "project"),
    AIDE_DEV_ROOT: root,
    AIDE_PLUGIN_ROOT: root,
    AIDE_MCP_SYNC: "0",
  };
  const name = platform === "antigravity" ? "agy" : platform;
  writeSetting(
    file,
    `
import { spawnSync } from "node:child_process";
const env = { ...process.env, ...${JSON.stringify(settings)} };
for (const key of ["OPENCODE_CONFIG","OPENCODE_CONFIG_DIR","OPENCODE_CONFIG_CONTENT",
                   "OPENCODE_SESSION_ID","AIDE_SESSION_ID","CLAUDE_PLUGIN_ROOT","CLAUDE_PLUGIN_DATA",
                   "PLUGIN_ROOT","PLUGIN_DATA","AIDE_BINARY_PATH","AIDE_DATA_DIR"])
  delete env[key];
const args = [...${JSON.stringify(args)}, ...process.argv.slice(2)];
if (${standalone} && !args.length) args.push("--standalone");
const result = spawnSync(${JSON.stringify(name)}, args, { cwd: env.AIDE_PROJECT_ROOT, env, stdio: "inherit" });
if (result.error) throw result.error;
process.exitCode = result.status ?? 1;
`,
  );
  return file;
}
function buildInfo(profile: string) {
  const git = (...args: string[]) =>
    spawnSync("git", args, { cwd: repo, encoding: "utf8" }).stdout?.trim();
  const commit = git("rev-parse", "HEAD") || "unknown";
  const sha256 = createHash("sha256")
    .update(readFileSync(binary))
    .digest("hex");
  const version = execFileSync(binary, ["version"], {
    encoding: "utf8",
  }).trim();
  const dirty = Boolean(git("status", "--porcelain"));
  writeSetting(
    join(profile, "build.json"),
    JSON.stringify(
      {
        repo,
        commit,
        dirty,
        version,
        sha256,
        target: process.platform + "-" + process.arch,
      },
      null,
      2,
    ),
  );
  console.log("Use bun " + quoteArgument(join(profile, platform + ".mjs")));
  console.log(
    "Isolated HOME:",
    profile,
    "  Test project:",
    join(profile, "project"),
  );
}
function stage(profile: string) {
  if (platform === "all" || existsSync(profile))
    throw new Error("Select one --platform and a new --profile directory");
  build();
  if (platform === "antigravity") {
    console.log(invoke("antigravity-dev-toggle", ["stage", repo, profile]));
    profileLauncher(profile, repo);
    return buildInfo(profile);
  }
  mkdirSync(profile, { mode: 0o700 });
  const marker = join(profile, "project", ".aide");
  mkdirSync(marker, { recursive: true });
  if (platform === "claude") {
    stageMarketplace(join(profile, "market"));
    const root = join(profile, "market", "claude");
    copyFileSync(binary, join(root, "bin", "aide" + ext));
    copyDeps(repo, root);
    profileLauncher(profile, root, ["--plugin-dir", root]);
  } else if (platform === "codex" || platform === "pi") {
    const pkg = join(profile, "package");
    for (const source of [
      platform === "pi" ? "src/pi" : "src/opencode",
      "src/core",
      "src/hooks",
      "src/cli",
      "src/lib",
      "skills",
      "package.json",
    ])
      cpSync(join(repo, source), join(pkg, source), { recursive: true });
    copyDeps(repo, pkg);
    mkdirSync(join(pkg, "bin"));
    const local = join(pkg, "bin", "aide" + ext);
    copyFileSync(binary, local);
    if (platform === "pi") {
      profileLauncher(profile, pkg, ["-e", pkg]);
      return buildInfo(profile);
    }
    const dir = join(profile, ".codex");
    mkdirSync(dir);
    writeSetting(
      join(dir, "config.toml"),
      TOML.stringify({
        features: { hooks: true },
        mcp_servers: { aide: { command: local, args: ["mcp"] } },
      }),
    );
    writeSetting(
      join(dir, "hooks.json"),
      JSON.stringify(
        generateHooksJson(
          "bun " + quoteArgument(join(pkg, "src", "cli", "index.ts")) + " hook",
          repo,
        ),
        null,
        2,
      ),
    );
    cpSync(join(repo, "skills"), join(profile, ".agents", "skills"), {
      recursive: true,
    });
    profileLauncher(profile, pkg);
    console.log("Review /hooks before enabling the development commands.");
  } else {
    // A private launcher keeps host caches, config discovery and the working
    // directory consistent between the version probe and the interactive run.
    const dir = join(profile, ".config", "opencode");
    const pkg = join(profile, "package");
    const launcher = profileLauncher(profile, pkg);
    const hostVersion = execFileSync(
      process.execPath,
      [launcher, "--version"],
      { encoding: "utf8", timeout: 10000 },
    );
    const major = hostVersion.match(/(?:^|\s)v?([12])\./)?.[1];
    if (!major) throw new Error("Cannot detect OpenCode major version");
    profileLauncher(profile, pkg, [], major === "2");
    mkdirSync(dir, { recursive: true });
    mkdirSync(join(pkg, "bin"), { recursive: true });
    for (const source of [
      "src/opencode",
      "src/hooks",
      "src/core",
      "src/lib",
      "src/cli",
      "skills",
      "bin/aide-wrapper.ts",
    ]) {
      cpSync(join(repo, source), join(pkg, source), { recursive: true });
    }
    const manifest = join(repo, "packages", "opencode-plugin", "package.json");
    copyFileSync(manifest, join(pkg, "package.json"));
    copyDeps(dirname(manifest), pkg);
    copyFileSync(binary, join(pkg, "bin", "aide" + ext));
    const entry =
      major === "2" ? pkg : join(pkg, "src", "opencode", "index.ts");
    const server = {
      type: "local",
      command: [join(pkg, "bin", "aide" + ext), "mcp"],
    };
    writeSetting(
      join(dir, "opencode.json"),
      JSON.stringify(
        major === "2"
          ? { plugins: [entry], mcp: { servers: { aide: server } } }
          : { plugin: [entry], mcp: { aide: server } },
        null,
        2,
      ),
    );
  }
  buildInfo(profile);
}

function files() {
  const paths: string[] = [];
  if (selected("opencode"))
    for (const file of oc) paths.push(file, file + ".aide-dev.json");
  for (const [name, dirs] of [
    ["codex", cx],
    ["antigravity", ag],
  ] as const) {
    if (!selected(name)) continue;
    for (const [index, dir] of dirs.entries()) {
      if (
        (index === 0 && scope === "project") ||
        (index === 1 && scope === "user")
      )
        continue;
      paths.push(
        join(dir, "hooks.json"),
        join(dir, name === "codex" ? "config.toml" : "mcp_config.json"),
        join(
          dir,
          "aide-dev-toggle",
          name === "codex" ? "state.json" : "antigravity-prod.json",
        ),
      );
    }
  }
  if (selected("pi"))
    for (const p of piLocations(repo))
      if (scope === "both" || scope === p.scope) paths.push(p.file, p.state);
  if (platform === "all" && scope !== "project") paths.push(dashboard);
  return [...new Set(paths.map((file) => resolve(file)))];
}
const content = (file: string) =>
  existsSync(file) ? readFileSync(file, "utf8") : null;
function write(file: string, data: string | null) {
  if (data === null) rmSync(file, { force: true });
  else {
    mkdirSync(dirname(file), { recursive: true, mode: 0o700 });
    writeSetting(file, data);
  }
}

// Store preimages in a private user directory. A receipt from the checkout
// must never be allowed to select an arbitrary file for recovery.
function transaction(action: string, change: () => void) {
  const base = join(home, ".aide");
  mkdirSync(base, { recursive: true, mode: 0o700 });
  const lock = join(base, "toggle.lock");
  const journal = join(base, "toggle-recovery.json");
  const paths = files();
  let before: (string | null)[];
  const save = () =>
    writeSetting(journal, JSON.stringify({ repo, paths, before }));
  function restore(saved: (string | null)[]) {
    for (const [i, file] of paths.entries())
      if (content(file) !== saved[i]) write(file, saved[i]);
    rmSync(journal, { force: true });
  }
  if (action === "recover") {
    const saved = JSON.parse(readFileSync(journal, "utf8"));
    if (
      saved.repo !== repo ||
      JSON.stringify(paths) !== JSON.stringify(saved.paths) ||
      saved.before.length !== paths.length
    )
      throw new Error(
        "Use the original checkout, platform and scope for recovery",
      );
    if (existsSync(lock)) {
      const pid = Number(content(lock));
      try {
        process.kill(pid, 0);
        throw new Error("An AIDE toggle is still running");
      } catch (error) {
        if ((error as NodeJS.ErrnoException).code !== "ESRCH") throw error;
      }
    }
    restore(saved.before);
    rmSync(lock, { force: true });
    return;
  }
  writeFileSync(lock, String(process.pid), { flag: "wx", mode: 0o600 });
  try {
    if (existsSync(journal))
      throw new Error(
        "Interrupted toggle. Review " +
          journal +
          " and run recover with the original options.",
      );
    before = paths.map(content);
    save();
    try {
      change();
    } catch (error) {
      restore(before);
      throw error;
    }
    rmSync(journal);
  } finally {
    rmSync(lock, { force: true });
  }
}
function linkPackage() {
  const backup = packageBinary + ".prod-bak";
  mkdirSync(dirname(packageBinary), { recursive: true });
  const current = lstatSync(packageBinary, { throwIfNoEntry: false });
  if (current?.isSymbolicLink() && readlinkSync(packageBinary) === binary)
    return false;
  if (current) {
    if (lstatSync(backup, { throwIfNoEntry: false }))
      throw new Error("Existing backup at " + backup);
    renameSync(packageBinary, backup);
  }
  try {
    symlinkSync(binary, packageBinary, "file");
  } catch (error) {
    if (current) renameSync(backup, packageBinary);
    throw error;
  }
  return true;
}
function releasePackage() {
  const backup = packageBinary + ".prod-bak";
  const current = lstatSync(packageBinary, { throwIfNoEntry: false });
  if (current?.isSymbolicLink() && readlinkSync(packageBinary) === binary) {
    rmSync(packageBinary);
    if (lstatSync(backup, { throwIfNoEntry: false }))
      renameSync(backup, packageBinary);
  }
}

function main() {
  if (
    !["user", "project", "both"].includes(scope) ||
    !["all", "codex", "claude", "opencode", "antigravity", "pi"].includes(platform) ||
    positionals.length > 1
  )
    throw new Error("Expected one platform and --scope user, project or both");
  process.env.AIDE_TOGGLE_SCOPE = scope;
  delete process.env.AIDE_RELEASE_VERSION;
  let action = positionals[0];
  if (action === "info") action = "status";
  if (action === "package" || action === "npm") action = "prod";
  if (values.version && action !== "prod")
    throw new Error("--version requires prod");
  if (platform === "pi" && values.version)
    throw new Error("Pi prod restores the saved package; use pi install to change versions.");
  if (values.profile && action !== "dev")
    throw new Error("--profile requires dev");
  if (values.profile) return stage(resolve(values.profile));
  if (action === "doctor") {
    process.exitCode =
      spawnSync(
        process.execPath,
        [join(repo, "scripts/harness-doctor.ts"), repo, platform],
        { stdio: "inherit" },
      ).status ?? 2;
    return;
  }
  if (action === "status") {
    for (const name of hosts) console.log(name, host(name, "status"));
    if (selected("claude"))
      console.log(
        "Claude Code: use dev --platform claude --profile <new-directory>",
      );
    if (platform === "all" && scope !== "project")
      console.log("Dashboard:", content(dashboard)?.trim() || "prod");
    return;
  }
  // A dotfiles link is valid, but the same backing file cannot serve as
  // both sides of a scoped transaction.
  const pairs = [
    ...(selected("pi") ? [piLocations(repo).map(p => p.file), piLocations(repo).map(p => p.state)] : []),
    ...(selected("opencode")
      ? [[getGlobalConfigPath(), join(repo, "opencode.json")]]
      : []),
    ...(selected("codex")
      ? ["config.toml", "hooks.json"].map((name) =>
          cx.map((dir) => join(dir, name)),
        )
      : []),
    ...(selected("antigravity")
      ? ["mcp_config.json", "hooks.json"].map((name) =>
          ag.map((dir) => join(dir, name)),
        )
      : []),
  ];
  for (const [a, b] of pairs)
    if (sameLocalFile(resolve(a), resolve(b)))
      throw new Error(
        "User and project settings share the same file. Use an isolated --profile.",
      );
  if (action === "recover") return transaction(action, () => {});
  if (platform === "claude")
    throw new Error(
      "Use dev --platform claude --profile <new-directory>. Exit the staged session to return to production.",
    );
  if (action && !["prod", "dev"].includes(action))
    throw new Error("Use dev, prod, status, doctor or recover");
  const registrations = new Map(
    hosts.map((name) => [name, host(name, "mode").split("\n")]),
  );
  const useOpenCode = registrations
    .get("opencode")
    ?.some((mode) => mode && mode !== "unknown");
  const modes = [...registrations.values()]
    .flat()
    .filter((m) => m && !["not-installed", "unknown"].includes(m));
  if (!action) {
    if (modes.includes("mixed") || new Set(modes).size > 1)
      throw new Error("Mixed installation. Select dev or prod explicitly.");
    action = modes.includes("dev") ? "prod" : "dev";
  }
  if (platform === "all" && scope !== "project") {
    const active = content(dashboard)?.trim();
    if (active && active !== web) {
      if (!active.endsWith(join("bin", "aide-web" + ext)))
        throw new Error("Unrecognized dashboard selection");
      checkDevOwner("Dashboard", dirname(dirname(active)), repo);
    }
  }
  if (values.version)
    process.env.AIDE_RELEASE_VERSION = resolveRelease(values.version);
  process.env.AIDE_TOGGLE_TARGET = action;
  if (selected("opencode")) {
    const major = action === "dev" ? ocMajor() : undefined;
    process.env.AIDE_TOGGLE_V2 = major === "2" ? "1" : major === "1" ? "0" : "";
    host("opencode", "validate");
  }
  if (action === "dev") {
    build();
    if (useOpenCode)
      execFileSync(process.execPath, ["run", "copy-src"], {
        cwd: join(repo, "packages/opencode-plugin"),
        stdio: "inherit",
      });
  }
  transaction(action, () => {
    let linked = false;
    try {
      if (action === "dev" && useOpenCode) linked = linkPackage();
      for (const name of hosts) console.log(name, host(name, action));
      if (platform === "all" && scope !== "project")
        write(dashboard, action === "dev" ? web + "\n" : null);
      if (action === "prod" && useOpenCode) releasePackage();
    } catch (error) {
      if (linked) releasePackage();
      throw error;
    }
  });
  console.log(
    "Restart affected hosts, including any sessions sharing the project's AIDE daemon.",
  );
  if (platform === "all")
    console.log(
      "Claude Code and native Antigravity use separate --profile sessions.",
    );
}
try {
  main();
} catch (error) {
  console.error(error instanceof Error ? error.message : String(error));
  process.exitCode = 1;
}
