/**
 * OpenCode V1 wiring: translates V1 plugin hooks and events onto AideEngine.
 * No aide logic lives here — only V1 shapes.
 *
 * V1 events/hooks used:
 *   session.created → sessionStarted       session.idle → persistence re-prompt + sessionStopped
 *   session.deleted → sessionEnded         session.compacted → compacted
 *   message.part.updated → usage + userPrompt (text parts, deduped by part id)
 *   config → aide:<skill> commands + skills.paths   command.execute.before → activateSkill
 *   tool.execute.*, experimental.*, permission.ask, shell.env → engine handlers
 */

import { createEngine, type AideEngine } from "./core/engine.js";
import { createV1Host } from "./v1-host.js";
import { openCodeUsageEvent } from "../core/model-usage.js";
import { debug } from "../lib/logger.js";
import type {
  Hooks,
  OpenCodeClient,
  OpenCodeConfig,
  OpenCodeEvent,
  OpenCodePart,
  OpenCodeSession,
} from "./types.js";

const SOURCE = "opencode-v1";

/**
 * Create all OpenCode V1 hooks wired to the aide engine.
 */
export async function createHooks(
  cwd: string,
  worktree: string,
  client: OpenCodeClient,
  pluginRoot?: string,
  options?: { skipInit?: boolean; toolCwd?: string },
): Promise<Hooks> {
  const engine = await createEngine({
    cwd,
    toolCwd: options?.toolCwd,
    worktree,
    host: createV1Host(client),
    pluginRoot,
    skipInit: options?.skipInit,
  });
  return v1Hooks(engine);
}

export function v1Hooks(engine: AideEngine): Hooks {
  const assistantMessages = new Set<string>();
  return {
    event: ({ event }) => onEvent(engine, event, assistantMessages),
    config: async (input) => registerCommands(engine, input),
    "chat.params": async ({ sessionID, agent }) => {
      if (agent) engine.sessionAgent(sessionID, agent);
    },
    "command.execute.before": async (input, output) => {
      debug(SOURCE, `hook command.execute.before ${input.command} session=${short(input.sessionID)}`);
      if (!input.command.startsWith("aide:")) return;
      const instruction = await engine.activateSkill(
        input.sessionID,
        input.command.slice("aide:".length),
        input.arguments || "",
      );
      if (instruction) output.parts.push({ type: "text", text: instruction });
    },
    "tool.execute.before": async (input, output) => {
      debug(SOURCE, `hook tool.execute.before ${input.tool} call=${input.callID}`);
      await engine.toolBefore(input, output);
    },
    "tool.execute.after": async (input, output) => {
      debug(SOURCE, `hook tool.execute.after ${input.tool} call=${input.callID}`);
      await engine.toolAfter(input, output);
    },
    "experimental.session.compacting": async (input, output) => {
      const before = output.context.length;
      await engine.sessionStarted(input.sessionID);
      await engine.compaction(input, output);
      debug(SOURCE, `hook session.compacting session=${short(input.sessionID)} injected=${output.context.length - before}`);
    },
    "experimental.chat.system.transform": async (input, output) => {
      const before = output.system.length;
      if (input.sessionID) await engine.sessionStarted(input.sessionID);
      await engine.systemTransform(input, output);
      debug(SOURCE, `hook chat.system.transform session=${short(input.sessionID)} injected=${output.system.length - before}`);
    },
    "permission.ask": async (input, output) => {
      const before = output.status;
      await engine.permission(input, output);
      debug(SOURCE, `hook permission.ask ${input.permission ?? "?"} ${before} → ${output.status}`);
    },
    "shell.env": async (input, output) => {
      await engine.shellEnv({ sessionID: input.sessionID }, output);
      debug(SOURCE, `hook shell.env set=${Object.keys(output.env).filter((k) => k.startsWith("AIDE_")).join(",")}`);
    },
  };
}

const short = (id?: string) => (id ?? "?").slice(0, 12);

/** V1 events aide acts on; everything else is ignored (and not logged). */
const HANDLED_EVENTS = new Set([
  "session.created",
  "session.compacted",
  "session.idle",
  "session.deleted",
]);

async function onEvent(
  engine: AideEngine,
  event: OpenCodeEvent,
  assistantMessages: Set<string>,
): Promise<void> {
  if (HANDLED_EVENTS.has(event.type))
    debug(SOURCE, `event ${event.type} session=${short(extractSessionId(event))}`);
  switch (event.type) {
    case "session.created":
      await engine.sessionStarted(extractSessionId(event));
      break;
    case "session.compacted":
      engine.compacted(extractSessionId(event));
      break;
    case "session.idle": {
      const sessionId = extractSessionId(event);
      // V1 has no stop-blocking: persistence re-prompts after the session idles.
      const reason = engine.persistenceReason(sessionId);
      if (reason) {
        if (await engine.host.continueSession(sessionId, reason)) {
          debug(SOURCE, `Re-prompted session ${sessionId.slice(0, 8)} for persistence`);
        } else {
          await engine.host.log(
            "warn",
            "[aide:persistence] Session went idle but persistence mode is active. Work may be incomplete.",
          );
        }
      }
      engine.sessionStopped(sessionId);
      break;
    }
    case "session.deleted":
      await engine.sessionEnded(extractSessionId(event));
      break;
    case "message.updated": {
      // Text parts carry no role; remember assistant messages (announced
      // before their parts stream) so their text isn't treated as a prompt.
      const info = event.properties.info as { id?: string; role?: string } | undefined;
      if (info?.id && info.role === "assistant") {
        assistantMessages.add(info.id);
        if (assistantMessages.size > 1000) {
          const keep = Array.from(assistantMessages).slice(-500);
          assistantMessages.clear();
          for (const id of keep) assistantMessages.add(id);
        }
      }
      break;
    }
    case "message.part.updated": {
      const part = event.properties.part as OpenCodePart | undefined;
      if (!part) break;
      const usage = openCodeUsageEvent(part);
      if (usage) engine.recordObserve([usage]);
      // Skill matching: user text parts only
      const messageID = (part as { messageID?: string }).messageID;
      if (part.type === "text" && !part.synthetic && !part.ignored &&
          !(messageID && assistantMessages.has(messageID))) {
        const text = (part as { text?: string }).text;
        if (text) await engine.userPrompt(extractSessionId(event), text, part.id || "");
      }
      break;
    }
    default:
      break;
  }
}

/**
 * Extract session ID from a V1 event. Shapes differ:
 * - session.created/deleted/updated: { properties: { info: { id: string } } }
 * - session.idle/compacted:          { properties: { sessionID: string } }
 * - message.part.updated:            { properties: { part: { sessionID: string } } }
 */
export function extractSessionId(event: OpenCodeEvent): string {
  const info = event.properties.info as OpenCodeSession | undefined;
  if (info?.id) return info.id;
  const sessionID = event.properties.sessionID as string | undefined;
  if (sessionID) return sessionID;
  const part = event.properties.part as OpenCodePart | undefined;
  if (part && "sessionID" in part && part.sessionID) return part.sessionID;
  return "unknown";
}

function registerCommands(engine: AideEngine, input: OpenCodeConfig): void {
  try {
    // Register skill directories with OpenCode's native skill discovery as a
    // fallback, so the native `skill` tool can also find them.
    const raw = input as Record<string, unknown>;
    const skillsConfig = raw.skills as { paths?: string[]; urls?: string[] } | undefined;
    const existingPaths = skillsConfig?.paths ?? [];
    const newPaths = engine.skillPaths().filter((p) => !existingPaths.includes(p));
    if (newPaths.length > 0) {
      raw.skills = { ...skillsConfig, paths: [...existingPaths, ...newPaths] };
    }

    if (!input.command) input.command = {};
    const commands = engine.skillCommands();
    for (const cmd of commands) {
      // User config takes priority
      if (input.command[cmd.name]) continue;
      input.command[cmd.name] = {
        // IMPORTANT: Template wording must NOT trigger the native "skill" tool.
        // The instructions are injected by command.execute.before.
        template: `Follow the aide "${cmd.skill}" instructions included with this request. Do NOT use the skill tool.\n\n$ARGUMENTS`,
        description: cmd.description,
      };
    }
    debug(SOURCE, `Registered ${commands.length} aide commands via config hook`);
  } catch (err) {
    debug(SOURCE, `Config hook failed (non-fatal): ${err}`);
  }
}
