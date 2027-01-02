/**
 * Session and agent tool tracking — platform-agnostic.
 *
 * Extracted from src/hooks/tool-tracker.ts and src/hooks/post-tool-tracker.ts.
 * Tracks tool usage per-agent and updates session statistics.
 */

import { basename } from "path";
import { completeTool, setState, getState, incrementState } from "./aide-client.js";
import type { ToolUseInfo } from "./types.js";

/**
 * Format tool description for swarm status
 */
export function formatToolDescription(
  toolName: string,
  toolInput?: ToolUseInfo["toolInput"],
): string {
  if (!toolInput) return toolName;

  switch (toolName) {
    case "Bash":
      if (toolInput.command) {
        const cmd =
          toolInput.command.length > 40
            ? toolInput.command.slice(0, 37) + "..."
            : toolInput.command;
        return `Bash(${cmd})`;
      }
      return toolName;

    case "Read":
      if (toolInput.file_path) {
        const filename =
          basename(toolInput.file_path);
        return `Read(${filename})`;
      }
      return toolName;

    case "Edit":
    case "Write":
      if (toolInput.file_path) {
        const filename =
          basename(toolInput.file_path);
        return `${toolName}(${filename})`;
      }
      return toolName;

    case "Task":
      if (toolInput.description) {
        const desc =
          toolInput.description.length > 30
            ? toolInput.description.slice(0, 27) + "..."
            : toolInput.description;
        return `Task(${desc})`;
      }
      return toolName;

    case "Grep":
    case "Glob":
      return toolName;

    default:
      return toolName;
  }
}

/**
 * Track a tool use event (PreToolUse)
 */
export function trackToolUse(
  binary: string,
  cwd: string,
  info: ToolUseInfo,
): void {
  const { toolName, agentId, toolInput } = info;

  if (agentId && toolName) {
    const toolDesc = formatToolDescription(toolName, toolInput);
    setState(binary, cwd, "currentTool", toolDesc, agentId);
  }
}

/**
 * Update session state after tool completion (PostToolUse).
 *
 * Counters are session-scoped (agent:<sessionId>:<key>) so concurrent
 * sessions sharing one store track independently; without a sessionId the
 * legacy global keys are used.
 */
export function updateToolStats(
  binary: string,
  cwd: string,
  toolName: string,
  sessionId?: string,
  agentId?: string,
): void {
  if (completeTool(binary, cwd, toolName, sessionId, agentId) !== "unsupported") {
    return;
  }

  // Compatibility with older CLI/daemon pairs during an upgrade.
  const existingStartedAt = getState(binary, cwd, "startedAt", sessionId);
  if (!existingStartedAt) {
    setState(binary, cwd, "startedAt", new Date().toISOString(), sessionId);
  }

  // Concurrent background hooks share this counter. Never retry an ambiguous write.
  incrementState(binary, cwd, "toolCalls", sessionId);
  setState(binary, cwd, "lastToolUse", new Date().toISOString(), sessionId);
  setState(binary, cwd, "lastTool", toolName, sessionId);

  // trackToolUse sets currentTool for this agentId on every PreToolUse —
  // clear the same scope or swarm status shows the tool as forever-running.
  if (agentId) {
    setState(binary, cwd, "currentTool", "", agentId);
    if (agentId !== sessionId) {
      setState(binary, cwd, "lastTool", toolName, agentId);
      incrementState(binary, cwd, "toolCalls", agentId);
    }
  }
}
