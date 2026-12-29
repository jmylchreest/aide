#!/usr/bin/env node
/**
 * Tool Observe Hook (PostToolUse + PostToolUseFailure)
 *
 * Single-purpose: record every Claude-native tool invocation as an
 * observe.KindToolCall event. Mirror image of the MCP middleware on the Go
 * side. Coverage depends on which events and payloads the host exposes.
 *
 * Claude Code fires PostToolUse only on success and PostToolUseFailure on
 * failure (the latter carries top-level is_error/error/exit_code). This hook is
 * registered for BOTH so failed tool calls are recorded with their error text —
 * the signal the friction detector reads.
 *
 * All taxonomy (tool → category/subtype) and the recording itself live in
 * src/core/tool-observe.ts so the OpenCode tool.execute.after handler can
 * reuse the same logic.
 */

import {
  readStdin,
  emitHookResult,
  installHookSafetyNet,
  findAideBinary,
  detectPlatform,
} from "../lib/hook-utils.js";
import { recordToolEvent } from "../core/tool-observe.js";
import { debug } from "../lib/logger.js";

const SOURCE = "tool-observe";

interface HookInput {
  hook_event_name: string;
  session_id: string;
  cwd: string;
  tool_name?: string;
  tool_use_id?: string;
  turn_id?: string;
  agent_id?: string;
  tool_input?: Record<string, unknown>;
  tool_result?: { success: boolean };
  // Claude Code passes the tool's actual output payload as tool_response.
  // Shape varies per tool (string for Bash, object for others).
  tool_response?: unknown;
  // PostToolUseFailure-only fields: the harness flags the failure at the top
  // level (PostToolUse never sets these — it only fires on success).
  is_error?: boolean;
  error?: string;
  exit_code?: number;
}

export async function runHook(input?: string): Promise<void> {
  installHookSafetyNet(SOURCE);
  try {
    input ??= await readStdin();
    if (!input.trim()) {
      emitHookResult();
      return;
    }
    const data: HookInput = JSON.parse(input);
    const cwd = data.cwd || process.cwd();
    const toolName = data.tool_name;
    if (!toolName) {
      emitHookResult();
      return;
    }
    const binary = findAideBinary(cwd, data.session_id);
    if (!binary) {
      emitHookResult();
      return;
    }
    recordToolEvent(binary, cwd, {
      toolName,
      toolInput: data.tool_input as ToolInput,
      toolResponse: data.tool_response,
      exitCode: data.exit_code,
      // PostToolUseFailure marks failure at the top level; PostToolUse omits
      // these (success only). Map both into the shared recorder.
      success:
        data.hook_event_name === "PostToolUseFailure" || data.is_error === true
          ? false
          : data.tool_result?.success,
      errorText: data.error,
      sessionId: data.session_id,
      host: detectPlatform(),
      invocationId: data.tool_use_id,
      turnId: data.turn_id,
      actorId: data.agent_id,
    });
    // Keep disclosure code off the hot path for other tool completions.
    if (/(?:decision|memory)_get$/.test(toolName) &&
        data.hook_event_name === "PostToolUse" && !data.is_error && !data.error &&
        data.tool_result?.success !== false) {
      const { getAnchoredRoot } = await import("../lib/anchor.js");
      const { HookDisclosure } = await import("../core/hook-disclosure.js");
      const { root } = getAnchoredRoot({ sessionId: data.session_id, cwd });
      new HookDisclosure(root, detectPlatform(), data.session_id, data.agent_id)
        .lookup(toolName, data.tool_input, data.tool_response);
    }
  } catch (err) {
    debug(SOURCE, `Hook error: ${err}`);
  }
  emitHookResult();
}

type ToolInput = {
  file_path?: string;
  offset?: number;
  limit?: number;
  command?: string;
  pattern?: string;
};

if (import.meta.main) void runHook();
