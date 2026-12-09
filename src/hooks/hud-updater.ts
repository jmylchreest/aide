#!/usr/bin/env node
/**
 * HUD Updater Hook (PostToolUse)
 *
 * Updates the terminal status line with current aide state.
 * Shows: mode, model tier, active agents, context usage
 *
 * Output is written to .aide/state/hud.txt for the terminal to display.
 */

import { Logger, debug } from "../lib/logger.js";
import {
  readStdin,
  emitHookResult,
  installHookSafetyNet,
  findAideBinary,
} from "../lib/hook-utils.js";
import { setSessionContext } from "../lib/anchor.js";

const SOURCE = "hud-updater";
import { updateToolStats } from "../core/tool-tracking.js";
import { toolFailureText } from "../core/tool-observe.js";
import { storePartialMemory } from "../core/partial-memory.js";
import {
  getAgentStates,
  loadHudConfig,
  getSessionState,
  formatHud,
  writeHudOutput,
  invalidateHudRenderCache,
} from "../lib/hud.js";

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

async function main(): Promise<void> {
  let log: Logger | null = null;

  try {
    const input = await readStdin();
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
    log = new Logger("hud-updater", cwd);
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
        // Subagent activity must reach the statusline on the next repaint,
        // not after the render cache TTL.
        if (agentId && agentId !== sessionId) {
          invalidateHudRenderCache(sessionId);
        }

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

    // Load config and get state
    log.start("loadHudConfig");
    const config = loadHudConfig(cwd, sessionId);
    log.end("loadHudConfig");

    log.start("getSessionState");
    const state = getSessionState(cwd, sessionId);
    log.end("getSessionState", state);

    log.start("getAgentStates");
    const allAgents = getAgentStates(cwd);
    // Filter to ONLY show agents from the current session
    const agents = sessionId
      ? allAgents.filter((a) => a.session === sessionId)
      : [];
    log.end("getAgentStates", {
      total: allAgents.length,
      filtered: agents.length,
    });

    // Format and write HUD (includes per-agent lines)
    log.start("formatHud");
    const hudOutput = formatHud(config, state, agents, cwd);
    log.end("formatHud");
    log.debug(`HUD output: ${hudOutput}`);

    log.start("writeHudOutput");
    writeHudOutput(cwd, hudOutput, sessionId);
    log.end("writeHudOutput");

    log.end("total");
    log.flush();

    // Always continue
    emitHookResult({ continue: true });
  } catch (error) {
    if (log) {
      log.error("HUD update failed", error);
      log.flush();
    }
    emitHookResult({ continue: true });
  }
}

installHookSafetyNet(SOURCE);

main();
