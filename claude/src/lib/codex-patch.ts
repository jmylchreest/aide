/** Codex supplies one apply_patch command for all the files in a tool call.
 * Only additions belong to the new content. Context and removals can contain
 * comments that predate the agent's changes. Never read or apply the patch. */
export function codexPatchChanges(input: unknown) {
  const patch =
    typeof input === "string"
      ? input
      : (input as { command?: unknown } | null)?.command;
  if (typeof patch !== "string" || patch.length > 1024 * 1024) return [];
  const lines = patch.trim().replace(/\r\n/g, "\n").split("\n");
  if (lines[0] !== "*** Begin Patch" || lines.at(-1) !== "*** End Patch")
    return [];
  const files: { path: string; add: boolean; lines: string[] }[] = [];
  let file: (typeof files)[number] | undefined;
  for (let i = 1; i < lines.length - 1; i++) {
    const line = lines[i];
    const header = /^\*\*\* (Add|Update|Delete) File: (.+)$/.exec(line);
    if (header) {
      file = undefined;
      if (header[1] === "Delete") continue;
      const add = header[1] === "Add";
      let path = header[2];
      if (!add && lines[i + 1].startsWith("*** Move to: ")) {
        path = lines[++i].slice("*** Move to: ".length);
      }
      if (!path.trim() || path.includes("\0")) return [];
      file = { path, add, lines: [] };
      files.push(file);
    } else if (file && line.startsWith("+")) {
      file.lines.push(line.slice(1));
    } else if (
      line &&
      (!file || file.add || !/^(?:@@| |-|\*\*\* End of File$)/.test(line))
    ) {
      return [];
    }
  }
  return files;
}

export function failedPatch(response: unknown): boolean {
  if (!response || typeof response !== "object") return false;
  const { success, exit_code, exitCode, status, error } = response as Record<
    string,
    unknown
  >;
  const code = exit_code ?? exitCode;
  return (
    success === false ||
    !!error ||
    status === "failed" ||
    (typeof code === "number" && code !== 0)
  );
}
