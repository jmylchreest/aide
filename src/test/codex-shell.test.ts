import { describe, expect, it } from "vitest";
import { codexShellTool } from "../lib/codex-shell.js";
import { checkContextGuard } from "../core/context-guard.js";

describe("native Codex shell read adaptation", () => {
  it.each([
    ["cat src/main.ts", { file_path: "src/main.ts" }],
    ["rtk cat -- -file.ts", { file_path: "-file.ts" }],
    ["rtk proxy /bin/cat 'a folder/file.ts'", { file_path: "a folder/file.ts" }],
    ['cat "C:\\Program Files\\file.ts"', { file_path: "C:\\Program Files\\file.ts" }],
    ["head file.ts", { file_path: "file.ts", limit: 10 }],
    ["tail -23 file.ts", { file_path: "file.ts", limit: 23 }],
    ["rtk proxy head -n 80 -- file.ts", { file_path: "file.ts", limit: 80 }],
    ["tail --lines=3 file.ts", { file_path: "file.ts", limit: 3 }],
    ['sed -n "4p" file.ts', { file_path: "file.ts", offset: 4, limit: 1 }],
    ["rtk proxy sed -n '18,23p' 'name 1.ts'", { file_path: "name 1.ts", offset: 18, limit: 6 }],
  ])("maps %s without changing the command", (command, fields) => {
    const tool = Object.freeze({ command, cwd: "/repo", workdir: "subdir" });
    expect(codexShellTool(tool)).toEqual({
      tool_name: "Read",
      tool_input: { ...fields, cwd: "subdir" },
    });
  });

  it("preserves targeted bounds when the context guard sees the adapted input", () => {
    const read = codexShellTool({ command: "sed -n '1,7p' source.ts" })!;
    expect(read.tool_input).toEqual({ file_path: "source.ts", offset: 1, limit: 7 });
    expect(checkContextGuard(read.tool_name, read.tool_input, "/repo", "test").shouldAdvise).toBe(false);
  });
});

describe("native Codex shell symbol searches", () => {
  it.each([
    ["rg mySymbol", { pattern: "mySymbol" }],
    ["rtk rg -n 'mySymbol' src/", { pattern: "mySymbol", path: "src/" }],
    ['rtk proxy grep -rin "mySymbol" "a folder"', { pattern: "mySymbol", path: "a folder" }],
    ["grep -F -e _name file.go", { pattern: "_name", path: "file.go" }],
    ["rg --line-number -- MyClass .", { pattern: "MyClass", path: "." }],
  ])("maps %s to the pattern expected by search enrichment", (command, fields) => {
    expect(codexShellTool({ command, cwd: "/repo" })).toEqual({
      tool_name: "Grep",
      tool_input: { ...fields, cwd: "/repo" },
    });
  });
});

describe("unsupported shell input stays on the original hook path", () => {
  it.each([
    "", "rtk proxy", "node cat foo", "/custom/cat src", "cat", "cat -", "cat a b",
    "cat $HOME/file", 'cat "$FILE"', "cat $(whoami)", "cat ./src/*.ts",
    "cat a > other", "cat x; echo fail", "cat a | cat", "cat a && true",
    "cat a\nrm x", "cat 'unfinished", 'cat "bad\\"name"', "cat ~user/notes",
    "cat name # comment", "head -n zero x", "tail -n +8 x", "tail -f x",
    "head -n 999999999999999999999999 x", "sed -n '9,2p' x", "sed -i 's/a/b/' x",
    "sed -n '1p;2p' x", "rg --files", "rg --files-with-matches name",
    "rg 'expr.*' src", "rg -f patterns src", "grep -e One -e Two src",
    "grep '$VALUE' file", "grep 'multi word' src", "rg foo a b", "grep a -",
    "rtk proxy git grep Symbol", "rtk proxy rtk rg Widget", "echo cat file",
  ])("declines %s", (command) => {
    expect(codexShellTool({ command })).toBeUndefined();
  });

  it("ignores malformed commands and invalid directories", () => {
    for (const input of [null, "cat a", [], {}, { command: ["cat", "a"] },
      { command: "cat a", workdir: 4 }, { command: "cat a", cwd: "\0" }])
      expect(codexShellTool(input)).toBeUndefined();
  });
});
