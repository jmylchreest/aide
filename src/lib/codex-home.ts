import { homedir } from "os";
import { join, resolve } from "path";

export function getCodexGlobalConfigDir(): string {
  return process.env.CODEX_HOME
    ? resolve(process.env.CODEX_HOME)
    : join(homedir(), ".codex");
}
