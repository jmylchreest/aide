/**
 * Shared CLI helpers for config validation, command runnability, and
 * manifest-tracked bundled skills synchronization across harnesses.
 */

import {
  cpSync,
  existsSync,
  mkdirSync,
  readdirSync,
  readFileSync,
  rmSync,
  statSync,
  writeFileSync,
} from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import whichSync from "which";

export const SKILLS_MANIFEST = ".aide-skills.json";

export interface SkillsSyncResult {
  installed: string[];
  updated: string[];
  removed: string[];
  skipped: string[];
}

export function isTable(value: unknown): value is Record<string, unknown> {
  return Boolean(value) && typeof value === "object" && !Array.isArray(value);
}

/** Package runners add node_modules/.bin to PATH only for their child process. */
export function isPackageRunnerShim(path: string): boolean {
  return /[\\/]node_modules[\\/]\.bin[\\/]/i.test(path);
}

/**
 * Check that a configured command can actually run: the binary resolves on
 * PATH, and if it is a script runner pointed at an absolute path, that path
 * still exists.
 */
export function commandIsRunnable(command: string, args: string[] = []): boolean {
  if (!command) return false;
  if (!whichSync.sync(command, { nothrow: true })) return false;
  if (["bun", "bunx", "node"].includes(command)) {
    const script = args.find((a) => !a.startsWith("-"));
    if (script && (script.startsWith("/") || /^[A-Za-z]:[\\/]/.test(script))) {
      return existsSync(script);
    }
  }
  return true;
}

export function getBundledSkillsDir(): string | null {
  const thisDir = dirname(fileURLToPath(import.meta.url));
  const dir = join(resolve(thisDir, "..", ".."), "skills");
  return existsSync(dir) ? dir : null;
}

export function readSkillsManifest(skillsDir: string): string[] {
  try {
    const parsed = JSON.parse(
      readFileSync(join(skillsDir, SKILLS_MANIFEST), "utf-8"),
    ) as { skills?: string[] };
    return parsed.skills ?? [];
  } catch {
    return [];
  }
}

/** Deep-compare two directories by structure and file content. */
export function dirsEqual(src: string, dest: string): boolean {
  const srcEntries = readdirSync(src, { withFileTypes: true });
  const destEntries = readdirSync(dest, { withFileTypes: true });
  if (srcEntries.length !== destEntries.length) return false;
  const destNames = new Set(destEntries.map((e) => e.name));
  for (const entry of srcEntries) {
    if (!destNames.has(entry.name)) return false;
    const s = join(src, entry.name);
    const d = join(dest, entry.name);
    if (entry.isDirectory()) {
      if (!statSync(d).isDirectory() || !dirsEqual(s, d)) return false;
    } else {
      if (!statSync(d).isFile()) return false;
      if (readFileSync(s, "utf-8") !== readFileSync(d, "utf-8")) return false;
    }
  }
  return true;
}

/**
 * Sync bundled skills into `dest`, tracking ownership in `.aide-skills.json`.
 * Directories we previously copied are updated or removed to match `src`;
 * user-owned directories are skipped, never overwritten.
 */
export function syncSkillsDir(
  dest: string,
  src: string | null = getBundledSkillsDir(),
): SkillsSyncResult {
  const result: SkillsSyncResult = {
    installed: [],
    updated: [],
    removed: [],
    skipped: [],
  };
  if (!src) return result;

  mkdirSync(dest, { recursive: true });
  const owned = new Set(readSkillsManifest(dest));
  const synced: string[] = [];

  for (const entry of readdirSync(src, { withFileTypes: true })) {
    if (!entry.isDirectory()) continue;
    const from = join(src, entry.name);
    if (!existsSync(join(from, "SKILL.md"))) continue;
    const to = join(dest, entry.name);

    const exists = existsSync(to);
    if (exists && !owned.has(entry.name)) {
      result.skipped.push(entry.name);
      continue;
    }
    if (exists && dirsEqual(from, to)) {
      synced.push(entry.name);
      continue;
    }
    rmSync(to, { recursive: true, force: true });
    cpSync(from, to, { recursive: true });
    (exists ? result.updated : result.installed).push(entry.name);
    synced.push(entry.name);
  }

  for (const name of owned) {
    if (!synced.includes(name)) {
      const p = join(dest, name);
      if (existsSync(p)) {
        rmSync(p, { recursive: true, force: true });
        result.removed.push(name);
      }
    }
  }

  writeFileSync(
    join(dest, SKILLS_MANIFEST),
    JSON.stringify({ skills: synced }, null, 2) + "\n",
  );
  return result;
}

/** Remove every skill listed in the manifest, plus the manifest itself. */
export function removeSyncedSkills(dest: string): string[] {
  if (!existsSync(dest)) return [];
  const removed: string[] = [];
  for (const name of readSkillsManifest(dest)) {
    const p = join(dest, name);
    if (existsSync(p)) {
      rmSync(p, { recursive: true, force: true });
      removed.push(name);
    }
  }
  rmSync(join(dest, SKILLS_MANIFEST), { force: true });
  return removed;
}
