// Inspect manifest changes before a write, while the old declarations are available.
import { createHash } from "node:crypto";
import { readFileSync, statSync, realpathSync, existsSync } from "node:fs";
import {
  basename,
  dirname,
  relative,
  isAbsolute,
  sep,
  resolve,
} from "node:path";
import { parse as parseToml } from "smol-toml";
import { getAnchoredRoot } from "../lib/anchor.js";
import { findProjectRoot } from "../lib/project-root.js";
import { incrementState } from "./aide-client.js";
import { listMemoriesJson } from "./memory-query.js";
import { getProjectName } from "./session-init.js";

type Args = Record<string, unknown>;
const manifests = new Set(["package.json", "Cargo.toml", "go.mod"]);

function table(value: unknown): Args {
  return value && typeof value === "object" && !Array.isArray(value)
    ? (value as Args)
    : {};
}

function packages(file: string, source: string): Set<string> {
  const names = new Set<string>();
  if (!source.trim()) return names;
  if (file === "go.mod") {
    let requires = false;
    for (const raw of source.split("\n")) {
      const line = raw.split("//")[0].trim();
      if (/^require\s*\($/.test(line)) {
        requires = true;
        continue;
      }
      if (line === ")") {
        requires = false;
        continue;
      }
      const match = (
        requires ? /^(\S+)\s+v\S+/ : /^require\s+(\S+)\s+v\S+/
      ).exec(line);
      if (match) names.add("go:" + match[1]);
    }
  } else if (file === "package.json") {
    const manifest = JSON.parse(source);
    for (const section of [
      "dependencies",
      "devDependencies",
      "peerDependencies",
      "optionalDependencies",
    ]) {
      for (const [name, version] of Object.entries(table(manifest[section]))) {
        if (typeof version !== "string") continue;
        const alias = /^npm:((?:@[^/]+\/)?[^@]+)(?:@|$)/.exec(version);
        names.add("npm:" + (alias?.[1] ?? name));
      }
    }
  } else {
    const manifest = parseToml(source);
    for (const group of [
      manifest,
      table(manifest.workspace),
      ...Object.values(table(manifest.target)).map(table),
    ]) {
      for (const section of [
        "dependencies",
        "build-dependencies",
        "dev-dependencies",
      ]) {
        for (const [key, value] of Object.entries(table(group[section]))) {
          const spec = table(value);
          // An inherited alias can resolve to a differently named workspace package.
          if (spec.workspace === true) continue;
          names.add(
            "cargo:" + (typeof spec.package === "string" ? spec.package : key),
          );
        }
      }
    }
  }
  return names;
}

function beforeFile(path: string): string {
  try {
    const st = statSync(path);
    if (!st.isFile() || st.size > 1024 * 1024)
      throw new Error("unsupported manifest");
    return readFileSync(path, "utf8").replace(/\r\n/g, "\n");
  } catch (err) {
    if ((err as NodeJS.ErrnoException).code === "ENOENT") return "";
    throw err;
  }
}

function replaceOnce(source: string, old: string, next: string): string {
  const at = source.indexOf(old);
  if (!old || at < 0 || source.indexOf(old, at + 1) >= 0)
    throw new Error("ambiguous edit");
  return source.slice(0, at) + next + source.slice(at + old.length);
}

function patched(before: string, body: string[], adding: boolean): string {
  if (adding)
    return body
      .filter((l) => l.startsWith("+"))
      .map((l) => l.slice(1))
      .join("\n");
  let result = "\n" + before + "\n";
  for (const hunk of body.join("\n").split(/^@@[^\n]*$/m)) {
    const lines = hunk.split("\n").filter((l) => /^[ +-]/.test(l));
    if (!lines.length) continue;
    const old = lines.filter((l) => !l.startsWith("+")).map((l) => l.slice(1));
    const next = lines.filter((l) => !l.startsWith("-")).map((l) => l.slice(1));
    if (!old.length) throw new Error("missing hunk context");
    result = replaceOnce(
      result,
      "\n" + old.join("\n") + "\n",
      next.length ? "\n" + next.join("\n") + "\n" : "\n",
    );
  }
  return result.slice(1, -1);
}

export function addedDependencies(
  tool: string,
  input: unknown,
  cwd: string,
): Set<string> {
  const added = new Set<string>();
  const args = table(input);
  function inspect(path: unknown, change: (before: string) => string) {
    if (typeof path !== "string" || !manifests.has(basename(path))) return;
    try {
      const target = resolve(cwd, path);
      // Resolve existing parents too: a new manifest can be inside a symlinked directory.
      let ancestor = target;
      while (!existsSync(ancestor) && dirname(ancestor) !== ancestor)
        ancestor = dirname(ancestor);
      const physicalTarget = resolve(
        realpathSync(ancestor),
        relative(ancestor, target),
      );
      const sourceRoot = findProjectRoot(cwd);
      const targetRoot = findProjectRoot(dirname(physicalTarget));
      if (targetRoot.hasMarker && targetRoot.realRoot !== sourceRoot.realRoot)
        return;
      // A configured store override can apply outside the checkout too.
      // Restrict the proposal itself to the active working tree or its project root.
      if (
        ![realpathSync(cwd), sourceRoot.realRoot].some((root) => {
          const subpath = relative(root, physicalTarget);
          return (
            subpath !== ".." &&
            !subpath.startsWith(".." + sep) &&
            !isAbsolute(subpath)
          );
        })
      )
        return;
      const before = beforeFile(target);
      const prior = packages(basename(path), before);
      for (const name of packages(basename(path), change(before)))
        if (!prior.has(name)) added.add(name);
    } catch {
      /* Partial or ambiguous manifests cannot establish an addition. */
    }
  }
  switch (tool.toLowerCase()) {
    case "functions.apply_patch":
    case "apply_patch":
    case "patch": {
      const patch =
        typeof input === "string"
          ? input
          : (args.patchText ?? args.patch ?? args.command ?? args.input);
      if (typeof patch !== "string" || patch.length > 1024 * 1024) break;
      const parts = patch
        .replace(/\r\n/g, "\n")
        .split(/^\*\*\* (Add|Update|Delete) File: ([^\n]+)\n/gm);
      for (let i = 1; i + 2 < parts.length; i += 3) {
        if (parts[i] !== "Delete")
          inspect(parts[i + 1], (before) =>
            patched(before, parts[i + 2].split("\n"), parts[i] === "Add"),
          );
      }
      break;
    }
    case "write":
      if (typeof args.content === "string")
        inspect(args.file_path ?? args.filePath, () => args.content as string);
      break;
    case "edit":
    case "multiedit":
      inspect(args.file_path ?? args.filePath, (before) => {
        for (const edit of (Array.isArray(args.edits)
          ? args.edits
          : [args]
        ).map(table)) {
          const old = edit.old_string ?? edit.oldString,
            next = edit.new_string ?? edit.newString;
          if (typeof old !== "string" || typeof next !== "string")
            throw new Error("incomplete edit");
          before =
            (edit.replace_all === true || edit.replaceAll === true) && old
              ? before.split(old).join(next)
              : replaceOnce(before, old, next);
        }
        return before;
      });
  }
  return added;
}

/** Inspect before a write, but claim each package only when a delivery channel is available. */
export function prepareDependencyAdvisory(
  tool: string,
  input: unknown,
  cwd: string,
  session: string,
  binary: string | null,
): (() => string | undefined) | undefined {
  if (!binary || !session) return;
  const added = addedDependencies(tool, input, cwd);
  if (!added.size) return;
  const { anchor } = getAnchoredRoot({ cwd, sessionId: session });
  const project = anchor?.identity.projectName || getProjectName(cwd);
  const records = listMemoriesJson(binary, cwd, {
    category: "abandoned",
    tags: "project:" + project,
    limit: -1,
  });
  const candidates: { key: string; text: string }[] = [];
  // Memory IDs sort chronologically. Prefer the most recent matching record.
  for (const record of records.reverse()) {
    const tags = record.tags ?? [];
    if (
      record.category !== "abandoned" ||
      !tags.includes("project:" + project) ||
      ["forget", "partial", "superseded"].some((tag) => tags.includes(tag))
    )
      continue;
    for (const name of added) {
      if (!tags.includes("package:" + name)) continue;
      added.delete(name);
      const key = createHash("sha256")
        .update(JSON.stringify([project, name]))
        .digest("hex");
      candidates.push({
        key: "dependency-advisory-" + key,
        text: "Previously abandoned dependency (" + name + "). Project memory: " + record.content,
      });
    }
  }
  if (!candidates.length) return;
  return () => candidates
    .filter(({ key }) => incrementState(binary, cwd, key, session) === 1)
    .map(({ text }) => text)
    .join("\n") || undefined;
}

// Command hooks already have an immediate PreToolUse delivery channel.
export function dependencyAdvisory(...args: Parameters<typeof prepareDependencyAdvisory>) {
  return prepareDependencyAdvisory(...args)?.();
}
