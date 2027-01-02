/** Pi loads local package directories directly. Only change the package source;
 * keep filters, unrelated settings and the separately managed mcp.json intact. */
import { existsSync, mkdirSync, readFileSync, rmSync } from "node:fs";
import { homedir } from "node:os";
import { dirname, isAbsolute, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import {
  checkDevOwner,
  sameLocalFile,
  writeSetting,
} from "../src/cli/dev-settings.js";

type Settings = Record<string, unknown>;
const object = (v: unknown): v is Settings =>
  !!v && typeof v === "object" && !Array.isArray(v);
const source = (v: unknown) => (object(v) ? v.source : v);
const npm = /^npm:@jmylchreest\/aide-plugin(?:@[^\s/]+)?$/;
const git =
  /^(?:git:)?(?:https:\/\/|ssh:\/\/git@|git@)?github\.com[/:]jmylchreest\/aide(?:\.git)?(?:@[^\s]+)?$/;
const release = (v: unknown): v is string =>
  typeof v === "string" && (npm.test(v) || git.test(v));
function absolute(path: string, dir: string) {
  if (path.startsWith("file://")) return fileURLToPath(path);
  if (path === "~") return homedir();
  return path.startsWith("~/")
    ? join(homedir(), path.slice(2))
    : resolve(dir, path);
}
export function piLocations(repo: string) {
  const user = process.env.PI_CODING_AGENT_DIR;
  return [
    user ? absolute(user, process.cwd()) : join(homedir(), ".pi/agent"),
    join(repo, ".pi"),
  ].map((dir, i) => ({
    scope: i ? "project" : "user",
    dir,
    file: join(dir, "settings.json"),
    state: join(dir, "aide-dev-toggle/pi.json"),
  }));
}
function read(file: string): Settings {
  if (!existsSync(file)) return {};
  try {
    const data = JSON.parse(readFileSync(file, "utf8"));
    if (object(data)) return data;
  } catch {
    /* Never include settings contents in diagnostics. */
  }
  throw new Error(`Invalid Pi settings: ${file}`);
}
export function inspectPi(repo: string) {
  return piLocations(repo).map((location) => {
    const { dir, file, state } = location;
    const settings = read(file);
    const packages = settings.packages === undefined ? [] : settings.packages;
    if (!Array.isArray(packages))
      throw new Error(`Invalid packages in ${file}`);
    const saved = existsSync(state) ? read(state) : undefined;
    if (
      saved &&
      (typeof saved.repo !== "string" ||
        !isAbsolute(saved.repo) ||
        typeof saved.hadPackages !== "boolean" ||
        typeof saved.hadFile !== "boolean" ||
        !(saved.source === null || release(saved.source)))
    )
      throw new Error(`Invalid Pi snapshot: ${state}`);
    const owner = saved?.repo as string | undefined;
    const local = (v: unknown) => {
      if (typeof v !== "string" || /^(npm:|git:|https?:|ssh:)/.test(v))
        return false;
      const root = absolute(v, dir);
      return (
        sameLocalFile(root, repo) ||
        (owner !== undefined && sameLocalFile(root, owner)) ||
        sameLocalFile(root, join(repo, "src/pi/index.ts")) ||
        (existsSync(join(root, "src/pi/index.ts")) &&
          existsSync(join(root, "skills/memorise/SKILL.md")))
      );
    };
    const matches = packages.filter(
      (v) => release(source(v)) || local(source(v)),
    );
    const item = matches[0];
    const src = source(item);
    const dev = local(src);
    const mode =
      matches.length > 1
        ? "mixed"
        : dev
          ? "dev"
          : item
            ? "prod"
            : "not-installed";
    const extensions = settings.extensions;
    const direct =
      Array.isArray(extensions) &&
      extensions.some(
        (v) =>
          typeof v === "string" &&
          !v.startsWith("-") &&
          local(v.replace(/^\+/, "")),
      );
    const disabled =
      object(item) &&
      (item.autoload === false ||
        (Array.isArray(item.extensions) &&
          (!item.extensions.length ||
            item.extensions.some(
              (v) =>
                typeof v === "string" &&
                /^[-!](?:\.\/)?src\/pi\/index\.ts$/.test(v),
            ))));
    return {
      ...location,
      settings,
      packages,
      saved,
      owner,
      item,
      src,
      mode,
      direct,
      disabled,
    };
  });
}

export function piToggle(
  repo: string,
  scope: string,
  explicit: boolean,
  action: string,
) {
  const all = inspectPi(repo);
  const selected = all.filter((p) => scope === "both" || scope === p.scope);
  if (action === "mode") return selected.map((p) => p.mode).join("\n");
  if (action === "status") {
    return [
      Bun.which("pi") ? "CLI detected" : "CLI not found",
      ...selected.map(
        (p) =>
          `${p.scope}: ${p.mode}${p.owner && p.owner !== repo ? ` (owned by ${p.owner})` : ""}${p.direct ? " (direct extension)" : ""}${p.disabled ? " (filtered)" : ""}`,
      ),
    ].join("; ");
  }
  const active = all.filter(
    (p) => p.mode !== "not-installed" || p.saved || p.direct,
  );
  // An all-host switch must not install new global extensions. Explicit dev
  // may bootstrap one scope, never both (Pi deduplicates by source identity).
  const target =
    selected.find((p) => active.includes(p)) ??
    (explicit && action === "dev" ? selected[0] : undefined);
  if (!target) return "no managed package in scope";
  const { file, state, settings, packages, saved, owner, src, item, mode } =
    target;
  if (active.some((p) => p !== target) || mode === "mixed" || target.direct)
    throw new Error(
      "Conflicting Pi registrations. Keep one AIDE package across user and project settings.",
    );
  if (owner) checkDevOwner("Pi", owner, repo);
  if (
    saved &&
    (typeof src !== "string" ||
      !sameLocalFile(absolute(src, target.dir), owner!))
  )
    throw new Error("Pi package changed since dev; inspect " + state);
  if (!saved && mode === "dev")
    throw new Error("Unmanaged local Pi package; review " + file);
  if (action === "prod" && !saved) return "already prod";
  if (action === "dev" && target.disabled)
    throw new Error("Pi extension disabled by package filters; review " + file);
  if (action === "dev" && !existsSync(join(repo, "src/pi/index.ts")))
    throw new Error("Missing Pi extension in checkout");
  if (action === "dev" && owner === repo) return "already dev";
  const index = packages.indexOf(item);
  const next = action === "dev" ? repo : saved!.source;
  if (next === null) {
    if (object(item))
      throw new Error("Pi package options changed; review " + file);
    packages.splice(index, 1);
  } else if (index < 0) packages.push(next);
  else packages[index] = object(item) ? { ...item, source: next } : next;
  if (action === "dev") {
    mkdirSync(dirname(state), { recursive: true, mode: 0o700 });
    writeSetting(
      state,
      JSON.stringify({
        repo,
        source: saved ? saved.source : (src ?? null),
        hadPackages: saved ? saved.hadPackages : "packages" in settings,
        hadFile: saved ? saved.hadFile : existsSync(file),
      }),
    );
  }
  if (!packages.length && !saved?.hadPackages) delete settings.packages;
  else settings.packages = packages;
  if (!Object.keys(settings).length && !saved?.hadFile) rmSync(file);
  else writeSetting(file, JSON.stringify(settings, null, 2) + "\n");
  if (action === "prod") rmSync(state);
  return action === "dev"
    ? `${target.scope}: dev (MCP via extension)`
    : `${target.scope}: ${next === null ? "temporary package removed" : "prod restored"}`;
}
