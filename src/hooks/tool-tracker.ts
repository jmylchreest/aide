#!/usr/bin/env node
/**
 * Tool Tracker Hook (PreToolUse)
 *
 * Tracks the currently running tool for swarm status.
 * Sets currentTool in aide-memory before tool execution.
 */

import {
  readStdin,
  emitHookResult,
  installHookSafetyNet,
  findAideBinary,
} from "../lib/hook-utils.js";
import { trackToolUse } from "../core/tool-tracking.js";
import { debug } from "../lib/logger.js";

const SOURCE = "tool-tracker";

interface HookInput {
  hook_event_name: string;
  session_id: string;
  cwd: string;
  tool_name?: string;
  agent_id?: string;
  tool_input?: {
    command?: string;
    description?: string;
    prompt?: string;
    file_path?: string;
    model?: string;
    subagent_type?: string;
  };
  transcript_path?: string;
  permission_mode?: string;
}

export async function runHook(input?: string): Promise<void> {
  installHookSafetyNet(SOURCE);
  try {
    input ??= await readStdin();
    if (!input.trim()) {
      emitHookResult({ continue: true });
      return;
    }

    const data: HookInput = JSON.parse(input);
    const cwd = data.cwd || process.cwd();
    const agentId = data.agent_id || data.session_id;
    const toolName = data.tool_name || "";

    if (agentId && toolName) {
      const binary = findAideBinary(cwd, data.session_id);

      if (binary) {
        trackToolUse(binary, cwd, {
          toolName,
          agentId,
          toolInput: data.tool_input,
        });
      }
    }

    emitHookResult({ continue: true });
  } catch (error) {
    debug(SOURCE, `Hook error: ${error}`);
    emitHookResult({ continue: true });
  }
}

if (import.meta.main) void runHook();
