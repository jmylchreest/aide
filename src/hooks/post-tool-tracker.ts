#!/usr/bin/env node
/**
 * Post-tool tracker hook (PostToolUse)
 *
 * Updates session/agent tool statistics and stores partial memories for
 * checkpoints and summaries.
 */

import { Logger } from "../lib/logger.js";
import {
  readStdin,
  emitHookResult,
  installHookSafetyNet,
  findAideBinary,
} from "../lib/hook-utils.js";
import { setSessionContext } from "../lib/anchor.js";
import { updateToolStats } from "../core/tool-tracking.js";
import { toolFailureText } from "../core/tool-observe.js";
import { storePartialMemory } from "../core/partial-memory.js";

const SOURCE = "post-tool-tracker";

interface HookInput {
  hook_event_name: string;
  session_id: string;
  cwd: string;
  tool_name?: string;
  agent_id?: string;
  tool_input?: {
    file_path?: string;
    command?: string;
    description?: string;
    [key: string]: unknown;
  };
  tool_response?: unknown;
  tool_result?: {
    success: boolean;
    duration?: number;
  };
  transcript_path?: string;
  permission_mode?: string;
}

export async function runHook(input?: string): Promise<void> {
  installHookSafetyNet(SOURCE);
  let log: Logger | null = null;

  try {
    input ??= await readStdin();
    if (!input.trim()) {
      emitHookResult({ continue: true });
      return;
    }

    const data: HookInput = JSON.parse(input);
    const cwd = data.cwd || process.cwd();
    const toolName = data.tool_name || "";
    const agentId = data.agent_id || data.session_id;
    const sessionId = data.session_id;
    setSessionContext(sessionId);

    // Initialize logger
    log = new Logger(SOURCE, cwd);
    log.start("total");
    log.debug(
      `Processing PostToolUse for tool: ${toolName}, agent: ${agentId}, session: ${sessionId}`,
    );

    // Update session state (per-agent tracking) — delegates to core
    if (toolName) {
      log.start("updateSessionState");
      const binary = findAideBinary(cwd, data.session_id);
      if (binary) {
        updateToolStats(binary, cwd, toolName, sessionId, agentId);

        // Write a partial memory for significant tool uses
        storePartialMemory(binary, cwd, {
          toolName,
          sessionId,
          filePath: data.tool_input?.file_path,
          command: data.tool_input?.command,
          description: data.tool_input?.description,
          success: !toolFailureText(data.tool_result?.success, data.tool_response ?? data.tool_result),
        });
      }
      log.end("updateSessionState");
    }

    log.end("total");
    log.flush();

    // Always continue
    emitHookResult({ continue: true });
  } catch (error) {
    if (log) {
      log.error("Tool tracking failed", error);
      log.flush();
    }
    emitHookResult({ continue: true });
  }
}

if (import.meta.main) void runHook();
