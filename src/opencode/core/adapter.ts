/**
 * Bind both OpenCode generations to the shared in-process engine.
 * Host adapters translate their own shapes onto it:
 *   src/opencode/v1.ts  — V1 plugin hooks + events
 *   src/opencode/v2.ts  — V2 Plugin.define domains
 *
 * Inputs are neutral: session IDs, prompt text, tool calls normalised via
 * ./tools.ts, mutable system/context arrays. Host-specific operations
 * (logging, continuing a session) go through HostPort.
 *
 *   AideEngine method      V1 source                         V2 source
 *   ─────────────────────  ────────────────────────────────  ──────────────────────────────
 *   sessionStarted         event session.created             first session.prompt hook
 *   userPrompt             chat.message hook                 session.prompt hook
 *   persistenceReason      event session.idle                session.experimental.idle hook
 *   sessionStopped         event session.idle                event session.execution.*
 *   sessionEnded           event session.deleted             location shutdown (cleanup)
 *   compacted              event session.compacted           event session.compaction.ended
 *   toolBefore/After       tool.execute.before/after         tool.execute.before/after hooks
 *   compaction             experimental.session.compacting   session.compaction hook
 *   systemTransform        experimental.chat.system.transform session.context hook
 *   permission             permission.ask                    permission.evaluate hook
 *   shellEnv               shell.env                         shell.create.before hook
 *   skillCommands/Paths    config hook                       command.transform / skill.transform
 *   activateSkill          command.execute.before            command execute()
 */
import { createEngine as createSharedEngine, type EngineOptions } from "../../core/engine/index.js";
import type { EngineAdapter } from "../../core/engine/host.js";
import { syncMcpServers } from "../../core/mcp-sync.js";
import { canonicalOpenCodeToolName, normaliseTool } from "./tools.js";

export type { AideEngine } from "../../core/engine/index.js";

const openCode: EngineAdapter = {
  platform: "opencode",
  syncMcpServers: (cwd) => syncMcpServers("opencode", cwd),
  canonicalToolName: canonicalOpenCodeToolName,
  normaliseTool(raw, args, cwd, result) {
    // Some after hooks only supply the original arguments in metadata.
    return normaliseTool(raw, args ?? (result?.metadata?.args as Record<string, unknown> | undefined), cwd);
  },
  shellExitCode: (result) => result.metadata?.exit,
};

export function createEngine(options: EngineOptions) {
  return createSharedEngine(options, openCode);
}
