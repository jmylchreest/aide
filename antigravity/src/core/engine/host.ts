/** Runtime services scoped to a host instance, not shared across projects. */
export type HostLogLevel = "debug" | "info" | "warn" | "error";

export interface HostPort {
  /** Best effort: implementations must not throw. */
  log(level: HostLogLevel, message: string): Promise<void>;
  /** Return false if the host cannot accept a persistence continuation. */
  continueSession(sessionId: string, text: string): Promise<boolean>;
}

export interface NormalisedTool {
  /** Preserve the host name for raw_tool attribution. */
  raw: string;
  name: string;
  /** A copy with canonical keys; do not mutate the live call. */
  args: Record<string, unknown>;
  filePath?: string;
  command?: string;
  description?: string;
}

/** Mutable text for enrichment, plus original observation and MCP evidence. */
export interface EngineToolResult {
  title?: string;
  output?: string;
  metadata?: Record<string, unknown>;
  content?: unknown[];
  _meta?: Record<string, unknown>;
  isError?: boolean;
}

/** Static platform conventions, independent of the host's lifecycle API. */
export interface EngineAdapter {
  readonly platform: string;
  syncMcpServers?(cwd: string): void;
  canonicalToolName(raw: string): string;
  normaliseTool(raw: string, args: Record<string, unknown> | undefined, cwd: string, result?: EngineToolResult): NormalisedTool;
  /** Raw status for validation, only consulted for canonical Bash calls. */
  shellExitCode(result: EngineToolResult): unknown;
}
