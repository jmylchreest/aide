#!/usr/bin/env node
/**
 * Subagent Tracker Hook (SubagentStart, SubagentStop)
 *
 * Tracks spawned subagents for HUD display and coordination.
 * Registers agents in aide-memory with their type, model, and task.
 * Also injects memory context for subagents (global preferences, decisions).
 *
 * SubagentStart data from Claude Code:
 * - agent_id, agent_type, session_id, prompt
 * - model, cwd, permission_mode
 *
 * SubagentStop data from Claude Code:
 * - agent_id, agent_type, output, success
 */

import {
  fetchSubagentMemories as fetchSharedSubagentMemories,
  formatSubagentContext,
  type SubagentMemories,
} from "../core/subagent-context.js";
import { execFileSync } from "child_process";
import { basename } from "path";
import { Logger } from "../lib/logger.js";
import {
  readStdin,
  setMemoryState,
  isFalsy,
  emitHookResult,
  installHookSafetyNet,
  findAideBinary,
  detectPlatform,
} from "../lib/hook-utils.js";
import { setSessionContext } from "../lib/anchor.js";
import {
  emitInjectionEvent,
  recordObserveEvent,
} from "../core/read-tracking.js";
import { refreshHud, invalidateHudRenderCache } from "../lib/hud.js";
import { ensureContextWindow } from "../core/context-window.js";
import {
  collectTranscriptUsage,
  recordModelUsage,
} from "../core/model-usage.js";
import { registerChildTranscript } from "../core/transcript-usage.js";

// Global logger instance
let log: Logger | null = null;

// Claude Code hook input format (uses hook_event_name, not event)
interface SubagentStartInput {
  hook_event_name: "SubagentStart";
  agent_id: string;
  agent_type: string;
  session_id: string;
  transcript_path?: string;
  cwd: string;
  permission_mode?: string;
  // Note: prompt and model are NOT provided by Claude Code
  // We'll need to get these from PreToolUse if needed
}

interface SubagentStopInput {
  hook_event_name: "SubagentStop";
  agent_id: string;
  agent_type: string;
  session_id: string;
  transcript_path?: string;
  agent_transcript_path?: string;
  stop_hook_active?: boolean;
  cwd: string;
  permission_mode?: string;
}

type HookInput = SubagentStartInput | SubagentStopInput;

interface HookOutput {
  continue: boolean;
  hookSpecificOutput?: {
    hookEventName: string;
    additionalContext?: string;
  };
}

/**
 * Get project name from git remote or directory name
 */
function getProjectName(cwd: string): string {
  try {
    // Try git remote first
    const remoteUrl = execFileSync(
      "git",
      ["config", "--get", "remote.origin.url"],
      {
        cwd,
        stdio: ["pipe", "pipe", "pipe"],
        timeout: 2000,
      },
    )
      .toString()
      .trim();

    // Extract repo name from URL
    const match = remoteUrl.match(/[/:]([^/]+?)(?:\.git)?$/);
    if (match) return match[1];
  } catch (err) {
    log?.debug(
      `getProjectName: git remote failed (not a git repo or no remote): ${err}`,
    );
  }

  // Fallback to directory name
  return basename(cwd) || "unknown";
}

/**
 * Fetch essential memories for subagent context injection
 *
 * Subagents get:
 * - Global preferences (scope:global)
 * - Project memories (project:<name>)
 * - Project decisions
 *
 * This ensures subagents respect user preferences, project context,
 * and architectural decisions.
 */
function fetchSubagentMemories(
  cwd: string,
  sessionId?: string,
): SubagentMemories {
  const empty: SubagentMemories = {
    global: [],
    project: [],
    decisions: [],
    overridingDecisions: [],
  };

  if (isFalsy(process.env.AIDE_MEMORY_INJECT)) {
    return empty;
  }

  const binary = findAideBinary(cwd, sessionId);
  if (!binary) {
    return empty;
  }

  return fetchSharedSubagentMemories(binary, cwd, getProjectName(cwd), {
    timeoutMs: 3000,
    onError: (section, err) => {
      log?.debug(
        `fetchSubagentMemories: ${section} fetch failed (optional): ${err}`,
      );
    },
  });
}

/**
 * Build context for subagent injection
 */
function buildSubagentContext(memories: SubagentMemories): string {
  return formatSubagentContext(memories, { includeMessaging: true });
}

/**
 * Set state in aide-memory for an agent (wrapper with logging)
 */
function setAgentState(
  cwd: string,
  agentId: string,
  key: string,
  value: string,
): boolean {
  const truncatedValue = value.replace(/\n/g, " ").slice(0, 500);
  log?.debug(
    `setAgentState: setting ${key}="${truncatedValue}" for agent ${agentId}`,
  );
  const result = setMemoryState(cwd, key, truncatedValue, agentId);
  if (!result) {
    log?.warn(`setAgentState: failed to set ${key} for agent ${agentId}`);
  }
  return result;
}

/**
 * Handle SubagentStart event
 * Returns context to inject into the subagent
 */
async function processSubagentStart(
  data: SubagentStartInput,
): Promise<string | undefined> {
  const { agent_id, agent_type, session_id, cwd } = data;
  setSessionContext(session_id);

  // Only an explicit child start establishes this actor's context. Never
  // borrow the parent's epoch or let a replay replace a pending/reset child.
  const binary = findAideBinary(cwd, session_id);
  const host = detectPlatform();
  let window = null;
  if (
    binary &&
    typeof session_id === "string" &&
    typeof agent_id === "string" &&
    agent_id !== session_id &&
    agent_id !== "unknown"
  ) {
    window = ensureContextWindow(binary, cwd, {
      host,
      sessionId: session_id,
      actorId: agent_id,
    });
  }

  log?.info(
    `SubagentStart: agent_id=${agent_id}, type=${agent_type}, session=${session_id}`,
  );

  // Claude Code doesn't provide prompt/model in SubagentStart
  // Use agent_type directly as the type
  const type = agent_type;

  log?.debug(`SubagentStart: registering type=${type}`);

  // Register agent in aide-memory
  log?.start("registerAgent");
  setAgentState(cwd, agent_id, "status", "running");
  setAgentState(cwd, agent_id, "type", type);
  setAgentState(cwd, agent_id, "startedAt", new Date().toISOString());
  setAgentState(cwd, agent_id, "session", session_id); // Track which session owns this agent
  // Parent linkage for swarm queries: the orchestrator (session_id) spawned
  // this subagent (agent_id). Watch filters key off parent_session.
  // namespace stamps swarm-scoped memories the subagent creates.
  setAgentState(cwd, agent_id, "parent_session", session_id);
  setAgentState(cwd, agent_id, "namespace", `swarm:${session_id}`);
  log?.end("registerAgent");

  // Refresh HUD to show the new running agent
  log?.start("refreshHud");
  refreshHud(cwd, session_id);
  invalidateHudRenderCache(session_id);
  log?.end("refreshHud");

  // Fetch memories for subagent context injection
  log?.start("fetchMemories");
  const memories = fetchSubagentMemories(cwd, session_id);
  log?.end("fetchMemories", {
    globalCount: memories.global.length,
    projectCount: memories.project.length,
    decisionCount:
      memories.decisions.length + memories.overridingDecisions.length,
  });

  // Always build and inject context (messaging section is unconditional)
  const context = buildSubagentContext(memories);
  log?.info(
    `Injecting context for subagent: ${memories.global.length} preferences, ${memories.project.length} project, ${memories.decisions.length} decisions, ${memories.overridingDecisions.length} overriding`,
  );

  // Emit session observe event so SubagentStart is traceable in the dashboard
  if (binary) {
    recordObserveEvent(binary, cwd, {
      kind: "session",
      name: "subagent-start",
      category: "lifecycle",
      subtype: type,
      session: session_id,
      attrs: {
        agent_id,
        agent_type: type,
        host,
        actor_id: agent_id,
        context_status: window?.status ?? "unknown",
        ...(window ? { context_epoch: window.id } : {}),
      },
    });
  }

  return context;
}

/**
 * Handle SubagentStop event
 */
async function processSubagentStop(data: SubagentStopInput): Promise<void> {
  const { agent_id, session_id, cwd, stop_hook_active } = data;
  const binary = findAideBinary(cwd, session_id);
  // Persist the explicit path before slower HUD work; SubagentStop can precede
  // the final transcript flush, even when its immediate usage write succeeds.
  if (
    binary &&
    detectPlatform() === "claude-code" &&
    data.agent_transcript_path
  ) {
    const registered = registerChildTranscript(
      binary,
      cwd,
      "claude-code",
      session_id,
      data.agent_transcript_path,
    );
    log?.debug(`Child transcript catch-up registered=${registered}`);
  }

  log?.info(
    `SubagentStop: agent_id=${agent_id}, session=${session_id}, stop_hook_active=${stop_hook_active}`,
  );

  // Mark as completed (Claude Code doesn't provide success/failure status)
  log?.start("updateAgentStatus");
  setAgentState(cwd, agent_id, "status", "completed");
  setAgentState(cwd, agent_id, "endedAt", new Date().toISOString());
  log?.end("updateAgentStatus");

  // Refresh HUD to remove the completed agent
  log?.start("refreshHud");
  refreshHud(cwd, session_id);
  invalidateHudRenderCache(session_id);
  log?.end("refreshHud");

  // Emit session observe event so SubagentStop is traceable in the dashboard
  if (binary) {
    recordObserveEvent(binary, cwd, {
      kind: "session",
      name: "subagent-stop",
      category: "lifecycle",
      session: session_id,
      attrs: { agent_id, agent_type: data.agent_type ?? "" },
    });

    // Internal compaction agents also report an explicit child transcript.
    // Reuse response identities so rows shared with the parent are deduplicated.
    if (
      detectPlatform() === "claude-code" &&
      typeof data.agent_transcript_path === "string" &&
      data.agent_transcript_path
    ) {
      const usage = collectTranscriptUsage(
        data.agent_transcript_path,
        "claude-code",
        session_id,
      );
      const acknowledged =
        !usage.events.length || recordModelUsage(binary, cwd, usage.events);
      log?.debug(
        `Child usage scan: ${usage.status}; limited=${usage.limited}; malformed=${usage.malformed}; records=${usage.events.length}; acknowledged=${acknowledged}`,
      );
    }
  }

  log?.debug(`SubagentStop: agent ${agent_id} marked as completed`);
}

async function main(): Promise<void> {
  try {
    const input = await readStdin();
    if (!input.trim()) {
      emitHookResult({ continue: true });
      return;
    }

    const data: HookInput = JSON.parse(input);
    const cwd = data.cwd || process.cwd();

    // Initialize logger
    log = new Logger("subagent-tracker", cwd);
    log.start("total");
    log.info(`Received event: ${data.hook_event_name}`);
    log.debug(`Full input: ${JSON.stringify(data, null, 2)}`);

    let additionalContext: string | undefined;

    // Dispatch based on event type from input (Claude Code uses hook_event_name)
    if (data.hook_event_name === "SubagentStart") {
      additionalContext = await processSubagentStart(
        data as SubagentStartInput,
      );
    } else if (data.hook_event_name === "SubagentStop") {
      await processSubagentStop(data as SubagentStopInput);
    } else {
      // TypeScript narrows to never here, but handle unexpected events gracefully
      log.warn(
        `Unknown event type: ${(data as { hook_event_name?: string }).hook_event_name || "undefined"}`,
      );
    }

    log.end("total");
    log.flush();

    // Output with optional context injection for subagents
    const output: HookOutput = { continue: true };
    if (additionalContext) {
      output.hookSpecificOutput = {
        hookEventName: "SubagentStart",
        additionalContext,
      };
      try {
        const binary = findAideBinary(cwd, data.session_id);
        if (binary) {
          const startData = data as SubagentStartInput;
          emitInjectionEvent(binary, cwd, {
            source: "subagent-tracker",
            delivery: { channel: "subagent", reason: "subagent-tracker" },
            subtype: "signal",
            name: "subagent-priming",
            content: additionalContext,
            sessionId: startData.session_id,
            attrs: {
              ...(startData.agent_id ? { agent_id: startData.agent_id } : {}),
              ...(startData.agent_type
                ? { agent_type: startData.agent_type }
                : {}),
            },
          });
        }
      } catch {
        // Non-fatal
      }
    }

    emitHookResult(output);
  } catch (error) {
    // Log error but don't block
    if (log) {
      log.error("Subagent tracker failed", error);
      log.flush();
    }
    emitHookResult({ continue: true });
  }
}

installHookSafetyNet("subagent-tracker");

main();
