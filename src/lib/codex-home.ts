import { homedir } from "os";
import { join, resolve } from "path";

export function getCodexGlobalConfigDir(): string {
  return process.env.CODEX_HOME
    ? resolve(process.env.CODEX_HOME)
    : join(homedir(), ".codex");
}

/** Recognize installed AIDE hooks and local dev scripts, including quoted paths. */
export function isAideHookCommand(command?: string): boolean {
  if (!command) return false;
  return command.includes("aide-plugin") || /index\.ts["']? hook/.test(command);
}
