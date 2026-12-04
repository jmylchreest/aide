import { homedir } from "node:os";
import { join } from "node:path";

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
