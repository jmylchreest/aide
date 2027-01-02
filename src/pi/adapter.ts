import { homedir } from "node:os";
import { join, resolve } from "node:path";
import type { EngineAdapter } from "../core/engine/host.js";
import { canonicalToolName } from "../core/tool-observe.js";
import { binaryLocation } from "../lib/binary-runtime.js";
import { downloadAideBinary } from "../lib/binary-install.js";
import { getArchPackageSuffix } from "../lib/binary-resolve.js";

/** npm ships exact-version optional binaries. Git has the source workspaces,
 * not their build artifacts; never install into the checkout or target repo. */
export async function piBinary(root: string): Promise<string> {
  const { binary, version } = binaryLocation(root);
  if (binary) return binary;
  const arch = getArchPackageSuffix();
  if (!version || !arch) throw new Error("No matching AIDE release for this platform");
  const dir = join(homedir(), ".cache", "aide", "pi", version, arch);
  const result = await downloadAideBinary(dir, { quiet: true, pluginVersion: version });
  if (!result.path) throw new Error(result.message);
  return result.path;
}

function toolName(raw: string): string {
  if (raw === "find") return "Glob";
  if (raw === "ls") return "LS";
  return canonicalToolName(raw) ?? raw;
}

export const piAdapter: EngineAdapter = {
  platform: "pi",
  canonicalToolName: toolName,
  normaliseTool(raw, input, cwd) {
    const name = toolName(raw);
    const args = { ...input };
    let filePath: string | undefined;
    if (["read", "edit", "write"].includes(raw) && typeof args.path === "string") {
      const path = args.path.replace(/^@/, "");
      filePath = path.startsWith("~/") ? resolve(homedir(), path.slice(2)) : resolve(cwd, path);
      args.file_path = filePath;
    }
    if (raw === "edit" && Array.isArray(args.edits)) {
      const edits = args.edits.map(e => ({ old_string: e.oldText, new_string: e.newText }));
      args.edits = edits;
      args.new_string = edits.map(e => e.new_string).join("\n");
    }
    if (name === "Bash") args.workdir = cwd;
    const command = typeof args.command === "string" ? args.command : undefined;
    return { raw, name, args, filePath, command };
  },
  // Pi signals shell errors through isError, not a structured exit status.
  shellExitCode: () => undefined,
};
