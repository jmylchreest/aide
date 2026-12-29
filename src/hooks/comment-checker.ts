#!/usr/bin/env node
/**
 * Comment Checker Hook (PostToolUse)
 *
 * Detects excessive or obvious comments in code written by AI agents.
 * Injects a warning via additionalContext to nudge the agent toward
 * cleaner code without blocking the tool call.
 *
 * Core logic is in src/core/comment-checker.ts for cross-platform reuse.
 */

import {
  readStdin,
  emitHookResult,
  installHookSafetyNet,
  findAideBinary,
} from "../lib/hook-utils.js";
import { setSessionContext } from "../lib/anchor.js";
import { debug } from "../lib/logger.js";
import {
  checkComments,
  getCheckableFilePath,
  getContentToCheck,
} from "../core/comment-checker.js";
import { emitInjectionEvent } from "../core/read-tracking.js";

import { codexPatchChanges, failedPatch } from "../lib/codex-patch.js";

const SOURCE = "comment-checker";

interface HookInput {
  hook_event_name: string;
  session_id: string;
  cwd: string;
  tool_name?: string;
  agent_id?: string;
  tool_input?: Record<string, unknown>;
  tool_response?: unknown;
  tool_result?: {
    success: boolean;
    duration?: number;
  };
  transcript_path?: string;
  permission_mode?: string;
}

interface HookOutput {
  continue: true;
  hookSpecificOutput?: {
    hookEventName: string;
    additionalContext?: string;
  };
}

async function main(): Promise<void> {
  try {
    const input = await readStdin();
    if (!input.trim()) {
      emitHookResult({ continue: true });
      return;
    }

    const data: HookInput = JSON.parse(input);
    const toolName = data.tool_name || "";
    const toolInput = data.tool_input || {};
    const cwd = data.cwd || process.cwd();
    const sessionId = data.session_id || "";
    setSessionContext(sessionId);

    const warnings = [];
    if (toolName.toLowerCase() === "apply_patch") {
      if (!failedPatch(data.tool_response) && !failedPatch(data.tool_result)) {
        for (const file of codexPatchChanges(toolInput)) {
          if (!file.lines.length) continue;
          const result = checkComments(
            file.path,
            file.lines.join("\n"),
            !file.add,
          );
          if (result.hasExcessiveComments)
            warnings.push({ filePath: file.path, result });
        }
      }
    } else {
      const filePath = getCheckableFilePath(toolName, toolInput);
      const content = getContentToCheck(toolName, toolInput);
      if (filePath && content) {
        const result = checkComments(filePath, ...content);
        if (result.hasExcessiveComments) warnings.push({ filePath, result });
      }
    }

    if (warnings.length) {
      for (const { filePath, result } of warnings) {
        debug(
          SOURCE,
          `Detected ${result.suspiciousCount} suspicious comments in ${filePath}`,
        );
        try {
          const binary = findAideBinary(cwd, data.session_id);
          if (binary && result.warning) {
            emitInjectionEvent(binary, cwd, {
              source: SOURCE,
              delivery: { channel: "tool", reason: SOURCE },
              subtype: "guard",
              content: result.warning,
              sessionId,
              attrs: {
                tool: toolName,
                file: filePath,
                suspicious_count: String(result.suspiciousCount),
              },
            });
          }
        } catch {
          // Non-fatal
        }
      }
      const output: HookOutput = {
        continue: true,
        hookSpecificOutput: {
          hookEventName: "PostToolUse",
          additionalContext: warnings
            .map(({ result }) => result.warning)
            .join("\n"),
        },
      };
      emitHookResult(output);
    } else {
      emitHookResult({ continue: true });
    }
  } catch (error) {
    debug(SOURCE, `Hook error: ${error}`);
    emitHookResult({ continue: true });
  }
}

installHookSafetyNet(SOURCE);

main();
