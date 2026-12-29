/**
 * OpenCode tool-call normalisation.
 *
 * aide core speaks Claude Code's tool vocabulary (PascalCase names, snake_case
 * args: `Bash {command}`, `Read {file_path}`). OpenCode does not:
 *
 *   logical | V1 (1.18.x)             | V2 (2.4.x)
 *   shell   | bash  {command}         | shell {command}
 *   read    | read  {filePath}        | read  {path}
 *   edit    | edit  {filePath, ...}   | edit  {path?, ...}
 *   write   | write {filePath, ...}   | write {path?, ...}
 *
 * normaliseTool maps a host call onto the core vocabulary so every read site
 * in the adapter sees one shape. The returned `args` is a copy: hosts pass
 * their live args object, and mutating it would change the actual tool call.
 */

import { isAbsolute, resolve } from "path";
import { canonicalToolName } from "../../core/tool-observe.js";

export interface NormalisedTool {
  /** Name as the host sent it (for raw_tool attribution). */
  raw: string;
  /** Canonical aide/Claude Code name ("Bash", "Read", ...) or `raw` if unknown. */
  name: string;
  /** Copy of the host args with canonical keys (`file_path`) added. */
  args: Record<string, unknown>;
  filePath?: string;
  command?: string;
  description?: string;
}

/** OpenCode-specific names that the shared alias table doesn't cover. */
const OPENCODE_ALIASES: Record<string, string> = {
  shell: "Bash",
  multiedit: "MultiEdit",
  patch: "Edit",
  apply_patch: "Edit",
};

/** Tools whose `path` argument is a file (for grep/glob/list it is a directory). */
const FILE_PATH_TOOLS = new Set(["Read", "Edit", "MultiEdit", "Write"]);

export function canonicalOpenCodeToolName(raw: string): string {
  const key = raw.toLowerCase();
  if (Object.hasOwn(OPENCODE_ALIASES, key)) return OPENCODE_ALIASES[key];
  return canonicalToolName(raw) ?? raw;
}

function str(v: unknown): string | undefined {
  return typeof v === "string" && v.length > 0 ? v : undefined;
}

export function normaliseTool(
  raw: string,
  args: Record<string, unknown> | undefined | null,
  cwd?: string,
): NormalisedTool {
  const name = canonicalOpenCodeToolName(raw);
  const src = args ?? {};
  const path =
    str(src.file_path) ??
    str(src.filePath) ??
    (FILE_PATH_TOOLS.has(name) ? str(src.path) : undefined);
  const filePath = path && cwd && !isAbsolute(path) ? resolve(cwd, path) : path;
  const out: Record<string, unknown> = { ...src };
  if (name === "Bash" && cwd) {
    // Retrieval accounting runs at the project root, but the shell runs at the host location.
    const workdir = src.workdir ?? src.cwd ?? ".";
    if (typeof workdir === "string") out.workdir = resolve(cwd, workdir);
  }
  if (filePath) {
    out.file_path = filePath;
    if (typeof src.filePath === "string") out.filePath = filePath;
  }
  if (name === "Edit" && out.new_string === undefined && typeof src.newString === "string") {
    out.new_string = src.newString;
  }
  return {
    raw,
    name,
    args: out,
    filePath,
    command: str(src.command),
    description: str(src.description),
  };
}
