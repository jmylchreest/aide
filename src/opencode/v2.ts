/**
 * OpenCode V2 wiring: translates `Plugin.define` domains onto AideEngine.
 * One setup() runs per location
 * (project directory); the returned cleanup runs on location shutdown.
 *
 * V2 replaces most V1 lifecycle events. Equivalents (verified live, see
 * scripts/opencode-probe/FINDINGS.md):
 *   first session.prompt hook   → sessionStarted (lazy, per session)
 *   session.prompt hook         → userPrompt
 *   session.context hook        → systemTransform (fires every step)
 *   session.compaction hook     → compaction
 *   session.experimental.idle   → persistence via session.synthetic (keeps the
 *                                 same execution going: preventive, not re-prompt)
 *   session.execution.*         → sessionStopped (summary + reflect)
 *   session.compaction.ended    → compacted
 *   session.step.ended          → model usage (per step; usage.updated is cumulative)
 *   session.deleted / cleanup   → sessionEnded
 */

import type { AideEngine } from "./core/engine.js";
import { createEngine } from "./core/engine.js";
import type { HostLogLevel, HostPort } from "./core/host.js";
import { resolveRootFrom } from "./resolve-root.js";
import { OpenCodeMeter } from "./meter.js";
import { drainObservations } from "../lib/background-observability.js";
import { debug, debugScope } from "../lib/logger.js";
import type { OpenCodeToolResult } from "./types.js";
import type {
  V2Context,
  V2Disposable,
  V2Event,
  V2ToolAfter,
} from "./v2-types.js";

const SOURCE = "opencode-v2";
const SKILL_COMMAND = "aide.skill-command";

export function createV2Host(ctx: V2Context): HostPort {
  return {
    // V2 gives plugins no log API; aide's debug log is the sink.
    async log(level: HostLogLevel, message: string): Promise<void> {
      debug(SOURCE, `[${level}] ${message}`);
    },
    async continueSession(sessionId: string, text: string): Promise<boolean> {
      try {
        await ctx.session.synthetic({ sessionID: sessionId, text, delivery: "queue" });
        return true;
      } catch (err) {
        debug(SOURCE, `session.synthetic failed: ${err}`);
        return false;
      }
    },
  };
}

export async function v2Setup(
  ctx: V2Context,
  pluginRoot?: string,
): Promise<() => Promise<void>> {
  const directory = ctx.location?.directory;
  const resolved = resolveRootFrom({
    directory,
    projectWorktree: ctx.location?.project?.directory,
  });
  const inLocation = debugScope(resolved.root);
  return inLocation(async () => {
    debug(
      SOURCE,
      `setup: location=${JSON.stringify(ctx.location)} app=${ctx.app?.name ?? "?"}@${ctx.app?.version ?? "?"} root=${resolved.root} hasProjectRoot=${resolved.hasProjectRoot}`,
    );

    const engine = await createEngine({
      cwd: resolved.root,
      toolCwd: directory ?? resolved.root,
      worktree: ctx.location?.project?.directory ?? resolved.root,
      host: createV2Host(ctx),
      pluginRoot,
      skipInit: !resolved.hasProjectRoot,
      attachToProject: true,
    });
    return wireV2(ctx, engine, inLocation);
  });
}

/** Wire an engine to a V2 context. Exported for tests. */
export async function wireV2(
  ctx: V2Context,
  engine: AideEngine,
  inLocation = debugScope(engine.cwd),
): Promise<() => Promise<void>> {
  const regs: V2Disposable[] = [];
  const meter = new OpenCodeMeter();
  const started = new Set<string>();
  const ac = new AbortController();

  const register = async (what: string, fn: () => Promise<V2Disposable>) => {
    try {
      regs.push(await fn());
    } catch (err) {
      debug(SOURCE, `register ${what} failed: ${err}`);
    }
  };
  /** Run a hook body; log and swallow errors unless `rethrow` (intentional blocks). */
  const guard = (what: string, fn: () => Promise<void>, rethrow = false) => inLocation(async () => {
    try {
      await fn();
    } catch (err) {
      debug(SOURCE, `${what} failed${rethrow ? "" : " (non-fatal)"}: ${err}`);
      if (rethrow) throw err;
    }
  });
  const ensureStarted = async (sessionId: string) => {
    if (!sessionId || started.has(sessionId)) return;
    started.add(sessionId);
    debug(SOURCE, `session ${sessionId.slice(0, 12)} started`);
    await engine.sessionStarted(sessionId);
  };

  // ---------------------------------------------------------------- session
  await register("session.prompt", () =>
    ctx.session.hook("prompt", (e) =>
      guard("session.prompt", async () => {
        debug(SOURCE, `hook session.prompt session=${e.sessionID.slice(0, 12)} len=${e.prompt?.text?.length ?? 0}`);
        meter.prompt(e.sessionID, e.messageID);
        await ensureStarted(e.sessionID);
        await engine.userPrompt(
          e.sessionID, e.prompt.text, e.messageID, e.metadata?.[SKILL_COMMAND] === true,
          addition => { e.prompt.text += "\n\n" + addition; },
        );
      }),
    ),
  );

  await register("session.context", () =>
    ctx.session.hook("context", (e) =>
      guard("session.context", async () => {
        await ensureStarted(e.sessionID);
        if (e.agent) engine.sessionAgent(e.sessionID, e.agent);
        const system: string[] = [];
        await engine.systemTransform({ sessionID: e.sessionID, turnId: meter.current(e.sessionID) }, { system });
        for (const text of system) e.system.push({ type: "text", text });
        debug(SOURCE, `hook session.context session=${e.sessionID.slice(0, 12)} injected=${system.length}`);
      }),
    ),
  );

  await register("session.compaction", () =>
    ctx.session.hook("compaction", (e) =>
      guard("session.compaction", async () => {
        await ensureStarted(e.sessionID);
        const context: string[] = [];
        await engine.compaction({ sessionID: e.sessionID }, { context });
        for (const text of context) e.system.push({ type: "text", text });
        debug(SOURCE, `hook session.compaction session=${e.sessionID.slice(0, 12)} injected=${context.length}`);
      }),
    ),
  );

  await register("session.experimental.idle", () =>
    ctx.session.hook("experimental.idle", (e) =>
      guard("session.experimental.idle", async () => {
        // The session's own shells/subagents wake it again when they finish;
        // nudging now would race them.
        const own = e.background.filter((b) => b.sessionID === e.sessionID);
        if (own.length > 0) {
          debug(SOURCE, `idle session=${e.sessionID.slice(0, 12)}: ${own.length} own background job(s), not nudging`);
          return;
        }
        const reason = engine.persistenceReason(e.sessionID);
        if (!reason) return;
        const ok = await engine.host.continueSession(e.sessionID, reason);
        debug(SOURCE, `idle session=${e.sessionID.slice(0, 12)}: persistence continuation ${ok ? "queued" : "FAILED"}`);
        if (!ok)
          await engine.host.log("warn", "[aide:persistence] Could not continue session; work may be incomplete.");
      }),
    ),
  );

  // ---------------------------------------------------------------- tools
  await register("tool.execute.before", () =>
    ctx.tool.hook("execute.before", (e) =>
      guard(
        "tool.execute.before",
        async () => {
          debug(SOURCE, `hook tool.execute.before ${e.tool} call=${e.id}`);
          await ensureStarted(e.sessionID);
          meter.beginCall(e.sessionID, e.id);
          await engine.toolBefore(
            { tool: e.tool, sessionID: e.sessionID, callID: e.id, agent: e.agent },
            { args: asRecord(e.input) },
          );
        },
          true, // Intentional tool denials must reach the host.
      ),
    ),
  );

  await register("tool.execute.after", () =>
    ctx.tool.hook("execute.after", (e) =>
      guard("tool.execute.after", async () => {
        debug(SOURCE, `hook tool.execute.after ${e.tool} call=${e.id} status=${e.status}`);
        await toolAfter(engine, e, meter.endCall(e.sessionID, e.id));
      }),
    ),
  );

  // ---------------------------------------------------------------- permission / shell
  await register("permission.evaluate", () =>
    ctx.permission.hook("evaluate", (e) =>
      guard("permission.evaluate", async () => {
        const out = { status: e.effect };
        await engine.permission({ sessionID: e.sessionID, agent: e.agent, permission: e.action }, out);
        debug(SOURCE, `hook permission.evaluate ${e.action} ${e.effect} → ${out.status}`);
        if (out.status !== e.effect) e.effect = out.status;
      }),
    ),
  );

  await register("shell.create.before", () =>
    ctx.shell.hook("create.before", (e) =>
      guard("shell.create.before", async () => {
        // V2.4 does not give this hook a session ID. The model's shell tool
        // adds OPENCODE_SESSION_ID after this hook, so never infer it here.
        delete e.env.OPENCODE_SESSION_ID;
        await engine.shellEnv({}, { env: e.env });
        debug(SOURCE, `hook shell.create.before set=${Object.keys(e.env).filter((k) => k.startsWith("AIDE_")).join(",")}`);
      }),
    ),
  );

  // ---------------------------------------------------------------- commands / skills
  const commands = engine.skillCommands();
  await register("command.transform", () =>
    ctx.command.transform((ed) => inLocation(() => {
      for (const cmd of commands) {
        ed.add({
          name: cmd.name,
          description: cmd.description,
          execute: (inv) =>
            guard(`command ${cmd.name}`, async () => {
              await ensureStarted(inv.sessionID);
              const args = inv.prompt.text;
              const instruction = await engine.activateSkill(inv.sessionID, cmd.skill, args.trim());
              if (!instruction) return;
              await ctx.session.prompt({
                ...inv.prompt,
                sessionID: inv.sessionID,
                // Append to keep the original attachment mention offsets valid.
                text: args ? `${args}\n\n${instruction}` : instruction,
                delivery: inv.delivery,
                metadata: { [SKILL_COMMAND]: true },
              });
            }, true),
        });
      }
      debug(SOURCE, `registered ${commands.length} aide commands`);
    })),
  );

  // Expose aide skills to V2's native skill tool (V1 did this via skills.paths).
  // Prefix IDs with "aide-" so plugin skills do not occupy generic flat IDs
  // (for example "review") or get silently shadowed by user skills of the same
  // short name. Hyphens match OpenCode's ^[a-z0-9]+(-[a-z0-9]+)*$ rule.
  await register("skill.transform", () =>
    ctx.skill.transform((ed) => inLocation(() => {
      let added = 0;
      for (const cmd of commands) {
        const id = cmd.skill.startsWith("aide-") ? cmd.skill : `aide-${cmd.skill}`;
        if (ed.get(id)) continue; // explicit user/project override of the same namespaced ID wins
        try {
          ed.add({
            id,
            name: id,
            description: cmd.description,
            path: cmd.path,
            content: cmd.content,
          });
          added++;
        } catch (err) {
          debug(SOURCE, `skill add ${id} failed: ${err}`);
        }
      }
      debug(SOURCE, `registered ${added} aide skills with native skill tool`);
    })),
  );

  // ---------------------------------------------------------------- events
  const loop = inLocation(async () => {
    try {
      for await (const ev of ctx.event.subscribe({ signal: ac.signal })) {
        await guard(`event ${ev?.type}`, () => onEvent(engine, started, meter, ev));
      }
    } catch (err) {
      if (!ac.signal.aborted) debug(SOURCE, `event loop ended: ${err}`);
    }
  });

  debug(SOURCE, `wired: ${regs.length} registrations`);

  return () => inLocation(async () => {
    debug(SOURCE, `cleanup: ending ${started.size} session(s)`);
    ac.abort();
    for (const r of regs) await r.dispose().catch(() => {});
    // Let queued observations (tool tracking, partial memories) land first:
    // the host may exit right after cleanup, and session end reads them.
    const drained = await drainObservations();
    debug(SOURCE, `cleanup: observations ${drained ? "drained" : "drain timed out"}`);
    // Location shutdown is the V2 equivalent of the process ending a session
    // (Claude Code's SessionEnd): run the same teardown.
    for (const sessionId of started) await engine.sessionEnded(sessionId);
    started.clear();
    await Promise.race([loop, new Promise((r) => setTimeout(r, 100))]);
  });
}

async function onEvent(engine: AideEngine, started: Set<string>, meter: OpenCodeMeter, ev: V2Event): Promise<void> {
  const data = ev.data ?? {};
  const sessionId = typeof data.sessionID === "string" ? data.sessionID : "";
  // The event stream can carry other locations' sessions; only act on ours.
  if (!sessionId || !started.has(sessionId)) return;
  switch (ev.type) {
    case "session.execution.succeeded":
    case "session.execution.failed":
    case "session.execution.interrupted":
      debug(SOURCE, `event ${ev.type} session=${sessionId.slice(0, 12)}`);
      engine.sessionStopped(sessionId);
      break;
    case "session.compaction.ended":
      debug(SOURCE, `event ${ev.type} session=${sessionId.slice(0, 12)}`);
      engine.compacted(sessionId);
      break;
    case "session.step.started":
    case "session.usage.updated":
    case "session.step.ended": {
      const usage = meter.observe(sessionId, ev);
      if (usage) engine.recordObserve([usage]);
      debug(SOURCE, `event ${ev.type} session=${sessionId.slice(0, 12)} usage=${usage ? "recorded" : "skipped"}`);
      break;
    }
    case "session.deleted": {
      debug(SOURCE, `event ${ev.type} session=${sessionId.slice(0, 12)}`);
      meter.clear(sessionId);
      started.delete(sessionId);
      const drained = await drainObservations();
      if (!drained) debug(SOURCE, `Timed out draining observations for deleted session ${sessionId.slice(0, 12)}`);
      await engine.sessionEnded(sessionId);
      break;
    }
    default:
      break;
  }
}

async function toolAfter(engine: AideEngine, e: V2ToolAfter, turnId?: string): Promise<void> {
  const input = { tool: e.tool, sessionID: e.sessionID, callID: e.id, turnId, args: asRecord(e.input) };
  if (e.status === "error") {
    // error.message is non-enumerable on V2's Tool.Error: read it explicitly.
    const message = e.error?.message || e.error?._tag || "tool error";
    const failed = { isError: true, error: message, metadata: { status: "error" } };
    await engine.toolAfter(input, failed as OpenCodeToolResult);
    return;
  }
  const content = e.result.content ?? [];
  const textOnly = content.length > 0 && content.every((c) => c.type === "text");
  const original = textOnly ? content.map((c) => c.text ?? "").join("") : undefined;
  const result: OpenCodeToolResult = {
    title: "",
    output: original,
    metadata: e.result.metadata,
    ...(textOnly ? {} : { content }),
  };
  await engine.toolAfter(input, result);
  // Pruning / hints / comment warnings edit the rendered text; write it back.
  if (textOnly && typeof result.output === "string" && result.output !== original) {
    e.result.content = [{ type: "text", text: result.output }];
  }
}

function asRecord(v: unknown): Record<string, unknown> {
  return v && typeof v === "object" ? (v as Record<string, unknown>) : {};
}
