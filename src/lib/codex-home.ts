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

/** Codex validates the merged TOML before registering marketplace servers.
 * Only an explicit stdio command can receive a project env overlay. */
export function codexOverlayProblem(project: unknown, user: unknown): string | undefined {
  if (!codexEnvOverlay(project)) return;
  if (user && typeof user === "object" && "command" in user &&
      typeof user.command === "string" && user.command.trim() && !("url" in user)) return;
  return "Project .codex/config.toml has [mcp_servers.aide.env] but no user server with a stdio command. " +
    "Codex validates this before loading marketplace MCP. Back up the file and move custom settings before removing the orphaned table.";
}

export function codexEnvOverlay(entry: unknown): boolean {
  if (!entry || typeof entry !== "object" || !("env" in entry)) return false;
  return (
    Object.keys(entry).length === 1 &&
    entry.env !== null &&
    typeof entry.env === "object" &&
    !Array.isArray(entry.env)
  );
}
