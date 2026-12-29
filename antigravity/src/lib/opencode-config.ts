import { homedir } from "node:os";
import { dirname, join, resolve } from "node:path";

export interface OpenCodeMcpServer {
  type?: string;
  command?: string[];
  environment?: Record<string, string>;
  enabled?: boolean;
  disabled?: boolean;
  [key: string]: unknown;
}

export interface OpenCodeMcpConfig {
  aide?: OpenCodeMcpServer;
  servers?: Record<string, OpenCodeMcpServer> | OpenCodeMcpServer;
  [key: string]: unknown;
}

export function getGlobalConfigPath(): string {
  const base = process.env.XDG_CONFIG_HOME || join(homedir(), ".config");
  return join(base, "opencode", "opencode.json");
}

/** Discover host config layers for inspection. Writes stay in the selected scope. */
export function openCodeLayers(cwd: string): Set<string> {
  const files = new Set<string>();
  function add(dir: string) {
    files.add(join(dir, "opencode.json"));
    files.add(join(dir, "opencode.jsonc"));
  }
  add(dirname(getGlobalConfigPath()));
  for (let dir = resolve(cwd); ; dir = dirname(dir)) {
    add(dir);
    add(join(dir, ".opencode"));
    if (dirname(dir) === dir) break;
  }
  if (process.env.OPENCODE_CONFIG) files.add(resolve(process.env.OPENCODE_CONFIG));
  if (process.env.OPENCODE_CONFIG_DIR) add(resolve(process.env.OPENCODE_CONFIG_DIR));
  return files;
}

export function configRecord(value: unknown): Record<string, unknown> | undefined {
  if (value && typeof value === "object" && !Array.isArray(value)) {
    return value as Record<string, unknown>;
  }
}

/** A legacy config may have a server literally named `servers`. */
export function nativeMcpServers(value: unknown): Record<string, OpenCodeMcpServer> | undefined {
  const record = configRecord(value);
  if (!record || record.type === "local" || record.type === "remote" ||
      typeof record.enabled === "boolean") return undefined;
  return record as Record<string, OpenCodeMcpServer>;
}
