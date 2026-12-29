/**
 * Recognise one ordinary file read or symbol search. This is a classifier for
 * advisory hooks only. Never run, expand or rewrite the original shell input.
 */
type ShellTool = {
  tool_name: "Read" | "Grep";
  tool_input: Record<string, unknown>;
};

// Accept complete quoted words and simple unquoted paths. Skip compound shell
// syntax rather than guessing the meaning of a pipeline, expansion or redirect.
function words(command: string): string[] | undefined {
  if (command.length > 8192 || /[\r\n\0]/.test(command)) return;
  const result: string[] = [];
  const token = /(?:'([^']*)'|"([^"$\x60]*)"|([^\s'"$&;|<>~(){}*?[\]#!%\x60^]+))(?=\s|$)/y;
  let i = 0;
  while (i < command.length) {
    if (command[i] === " " || command[i] === "\t") {
      i++;
      continue;
    }
    token.lastIndex = i;
    const match = token.exec(command);
    if (!match) return;
    const [, single, double, bare] = match;
    const word = single ?? double ?? bare;
    if (!word || /%[^%]+%/.test(word)) return;
    // In POSIX shells unquoted backslashes escape characters. Quoted drive
    // paths such as "C:\code\index.ts" need no escape processing.
    if (bare && bare.includes("\\") && process.platform !== "win32") return;
    if (double && /\\\\|\\$/.test(double)) return;
    result.push(word);
    i = token.lastIndex;
  }
  return result;
}

function readArgs(name: string, args: string[]): Record<string, unknown> | undefined {
  let offset: number | undefined;
  let limit: number | undefined;
  if (name === "head" || name === "tail") {
    limit = 10;
    if (args[0] === "-n" || args[0] === "--lines") {
      args.shift();
      if (!/^[1-9]\d*$/.test(args[0])) return;
      limit = Number(args.shift());
    } else {
      const count = /^(?:-n?|--lines=)([1-9]\d*)$/.exec(args[0]);
      if (count) {
        limit = Number(count[1]);
        args.shift();
      }
    }
  } else if (name === "sed") {
    if (args.shift() !== "-n") return;
    const range = /^([1-9]\d*)(?:,([1-9]\d*))?p$/.exec(args.shift() ?? "");
    if (!range) return;
    offset = Number(range[1]);
    const last = Number(range[2] ?? range[1]);
    if (!Number.isSafeInteger(last) || last < offset) return;
    limit = last - offset + 1;
  } else if (name !== "cat") return;

  if (limit !== undefined && !Number.isSafeInteger(limit)) return;
  if (args[0] === "--") args.shift();
  else if (args[0]?.startsWith("-")) return;
  if (args.length !== 1 || args[0] === "-") return;
  return {
    file_path: args[0],
    ...(offset !== undefined && { offset }),
    ...(limit !== undefined && { limit }),
  };
}

function searchArgs(name: string, args: string[]): Record<string, unknown> | undefined {
  // Only consume known flag shapes. For example, the next word after -f
  // names a file of patterns and must never be sent to code search.
  const flags = name === "rg" ? /^-[niSwFH]+$/ : /^-[niwrRFH]+$/;
  while (args[0]?.startsWith("-")) {
    const flag = args.shift()!;
    if (flag === "--" || flag === "-e") break;
    if (!flags.test(flag) &&
        !["--line-number", "--fixed-strings", "--ignore-case", "--word-regexp"].includes(flag))
      return;
  }
  const pattern = args.shift();
  if (!pattern || !/^[A-Za-z_][A-Za-z_0-9-]*$/.test(pattern)) return;
  if (args.length > 1 || args[0]?.startsWith("-")) return;
  return args.length ? { pattern, path: args[0] } : { pattern };
}

export function codexShellTool(input: unknown): ShellTool | undefined {
  if (!input || typeof input !== "object" || Array.isArray(input)) return;
  const { command, workdir, cwd } = input as Record<string, unknown>;
  if (typeof command !== "string") return;
  const directory = workdir ?? cwd;
  if (directory != null && (typeof directory !== "string" || !directory || /[\0\r\n]/.test(directory))) return;
  const args = words(command);
  if (!args) return;
  if (args[0] === "rtk") {
    args.splice(0, args[1] === "proxy" ? 2 : 1);
  }
  const name = args.shift()?.replace(/^\/(?:usr\/)?bin\//, "");
  if (!name) return;
  const search = name === "grep" || name === "rg";
  const fields = search ? searchArgs(name, args) : readArgs(name, args);
  if (!fields) return;
  if (directory) fields.cwd = directory;
  return { tool_name: search ? "Grep" : "Read", tool_input: fields };
}
