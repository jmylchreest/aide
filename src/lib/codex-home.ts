import { homedir } from "os";
import { join, resolve } from "path";

export function getCodexGlobalConfigDir(): string {
  return process.env.CODEX_HOME
    ? resolve(process.env.CODEX_HOME)
    : join(homedir(), ".codex");
}

/** Match complete launchers. An arbitrary index.ts or package name is not ours. */
export function isAideHookCommand(command?: string): boolean {
  if (!command) return false;
  const launcher = command.match(/^(.+) hook [a-z][a-z0-9-]*$/)?.[1];
  if (!launcher) return false;
  return (
    /^(?:.*[\\/])?aide-plugin(?:\.cmd)?$/.test(launcher) ||
    /^bunx (?:-y )?@jmylchreest\/aide-plugin(?:@[^\s]+)?$/.test(launcher) ||
    /^bunx --bun --package @jmylchreest\/aide-plugin@\d+\.\d+\.\d+ aide-plugin$/.test(
      launcher,
    ) ||
    /^bun .+[\\/]src[\\/]cli[\\/]index\.ts['"]?$/.test(launcher)
  );
}

/** A project can add environment variables to the inherited user server. */
export function codexEnvOverlay(entry: unknown): boolean {
  if (!entry || typeof entry !== "object" || !("env" in entry)) return false;
  return (
    Object.keys(entry).length === 1 &&
    entry.env !== null &&
    typeof entry.env === "object" &&
    !Array.isArray(entry.env)
  );
}
