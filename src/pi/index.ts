import { randomUUID } from "node:crypto";
import { dirname } from "node:path";
import { fileURLToPath } from "node:url";
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";
import { ensureBinInPath } from "../core/aide-client.js";
import { createEngine, type AideEngine } from "../core/engine/index.js";
import { piUsageEvent } from "../core/model-usage.js";
import { drainObservations } from "../lib/background-observability.js";
import { debug, setDebugCwd } from "../lib/logger.js";
import { findProjectRoot } from "../lib/project-root.js";
import { piAdapter, piBinary } from "./adapter.js";

const pluginRoot = dirname(fileURLToPath(new URL("../../package.json", import.meta.url)));
const contextType = "aide-context";

/** Pi replaces the extension instance on reload, fork and session switch. */
export default function aide(pi: ExtensionAPI) {
  let engine: AideEngine | undefined;
  let sessionID: string;
  let epoch = randomUUID();
  let checkpoint: string | undefined;
  let turnId: string | undefined;
  const pending = new Map<string, { tool: string; sessionID: string; callID: string; args: Record<string, unknown> }>();

  pi.on("session_start", async (event, ctx) => {
    if (!ctx.isProjectTrusted()) return;
    const { root, hasMarker } = findProjectRoot(ctx.cwd);
    if (!hasMarker) return;
    sessionID = ctx.sessionManager.getSessionId();
    setDebugCwd(root);
    const binary = await piBinary(pluginRoot);
    ensureBinInPath(dirname(binary));
    engine = await createEngine({
      binary, pluginRoot, cwd: root, toolCwd: ctx.cwd, worktree: ctx.cwd,
      attachToProject: true,
      host: {
        async log(level, message) { debug("pi", `[${level}] ${message}`); },
        // Pi continuations are returned at the settlement boundary below.
        async continueSession() { return false; },
      },
    }, piAdapter);
    await engine.sessionStarted(sessionID);
    if (process.env.AIDE_AGENT_NAME) engine.sessionAgent(sessionID, process.env.AIDE_AGENT_NAME);
    debug("pi", `session_start ${event.reason}`);
    pi.registerMcpServer("aide", {
      command: binary, args: ["mcp"], cwd: ctx.cwd,
      env: { AIDE_PLATFORM: "pi", AIDE_SESSION_ID: sessionID },
      exposure: "deferred", description: "AIDE project memory, decisions, code search and coordination",
    });
  });

  pi.on("before_agent_start", async event => {
    if (!engine) return;
    const system: string[] = [];
    await engine.systemTransform({ sessionID }, { system });
    if (system.length) event.systemPromptOptions.sections.aide = system.join("\n\n");
    const prompt = event.messageType === "user" ? event.prompt : "";
    // Pi expands /skill:name before this hook. Do not match the skill body.
    const explicit = /^<skill name="[^"]+" location="/.test(prompt);
    const additions: string[] = [];
    // Respect Pi's resource filters, collision resolution and --no-skills.
    const enabled = new Set(event.systemPromptOptions.skills
      .filter(skill => !skill.disableModelInvocation).map(skill => skill.filePath));
    await engine.userPrompt(sessionID, prompt, randomUUID(), explicit, text => additions.push(text), enabled);
    if (additions.length) return { message: {
      customType: contextType, content: additions.join("\n\n"), display: false, details: { epoch },
    } };
  });

  pi.on("turn_start", () => { turnId = randomUUID(); });
  pi.on("turn_end", event => {
    if (!engine) return;
    const usage = piUsageEvent(event.message, sessionID, event.messageEntryId);
    if (usage) {
      if (turnId) usage.attrs!.turn_id = turnId;
      engine.recordObserve([usage]);
    }
  });

  pi.on("tool_call", async event => {
    if (!engine) return;
    const call = { sessionID, tool: event.toolName, callID: event.toolCallId, args: event.input };
    try {
      await engine.toolBefore(call, { args: call.args });
      pending.set(call.callID, call);
    } catch (error) {
      return { block: true, reason: error instanceof Error ? error.message : String(error) };
    }
  });
  pi.on("tool_result", async event => {
    if (!engine) return;
    pending.delete(event.toolCallId);
    // Never flatten images, structured MCP responses or nested programmatic results.
    const part = event.content.length === 1 ? event.content[0] : undefined;
    const text = part?.type === "text" && !event.parentToolCallId && event.structuredContent === undefined
      ? part.text : undefined;
    const structured = event.structuredContent;
    const metadata = event.toolName === "bash" && structured && typeof structured === "object" && "exit_code" in structured
      ? { exit_code: structured.exit_code } : undefined;
    const result = { content: event.content, output: text, isError: event.isError, metadata };
    await engine.toolAfter({ tool: event.toolName, callID: event.toolCallId, sessionID, args: event.input, turnId }, result);
    if (part?.type === "text" && result.output !== undefined && result.output !== text) {
      return { content: [{ ...part, text: result.output }] };
    }
  });
  pi.on("tool_execution_end", async event => {
    // A later gate can block a call, or an abort can skip tool_result entirely.
    const call = pending.get(event.toolCallId);
    if (!call || !engine) return;
    pending.delete(event.toolCallId);
    await engine.toolAfter({ ...call, turnId }, { isError: event.isError });
  });

  pi.on("session_before_compact", async () => {
    if (engine) await engine.compaction({ sessionID, snapshotOnly: true }, { context: [] });
  });
  pi.on("session_compact_failed", () => engine?.compactionFailed(sessionID));
  pi.on("session_tree", () => {
    epoch = randomUUID();
    checkpoint = undefined;
    engine?.compacted(sessionID, "clear");
  });
  pi.on("session_compact", event => {
    if (!engine) return;
    epoch = randomUUID();
    checkpoint = undefined;
    engine.compacted(sessionID);
    // Automatic compaction can resume directly without another user prompt.
    engine.restoreCheckpoint(sessionID, event.compactionEntry.id, text => {
      checkpoint = text;
      return true;
    });
  });
  pi.on("context", event => {
    if (!engine) return;
    // A fresh engine sends a full snapshot. Retire old deltas on resume or
    // compaction without changing the user's stored transcript.
    const messages = event.messages.filter(m => m.role !== "custom" || m.customType !== contextType || (m.details as { epoch?: string } | undefined)?.epoch === epoch);
    if (checkpoint) {
      const index = messages.findIndex(m => m.role === "compactionSummary");
      const summary = messages[index];
      if (summary?.role === "compactionSummary") {
        messages[index] = { ...summary, summary: `${summary.summary}\n\n${checkpoint}` };
      }
    }
    if (checkpoint || messages.length !== event.messages.length) return { messages };
  });
  pi.on("agent_before_settle", event => {
    if (!engine || event.continue || event.outcome !== "completed") return;
    const reason = engine.persistenceReason(sessionID);
    if (reason) return { continue: true, entries: [...event.entries, {
      type: "custom_message", customType: "aide-continuation", content: reason, display: false,
    }] };
  });
  pi.on("agent_settled", event => {
    if (!event.aborted) engine?.sessionStopped(sessionID);
  });
  pi.on("session_shutdown", async event => {
    const current = engine;
    engine = undefined;
    if (!current) return;
    pending.clear();
    await drainObservations();
    if (event.reason !== "reload") await current.sessionEnded(sessionID);
  });
}
