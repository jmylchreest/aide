// Dual-shape OpenCode probe plugin: V2 calls setup(), V1 calls server() (or
// iterates function exports). Every hook/event is appended as JSONL to
// $PROBE_OUT/<host>.jsonl so we can turn real payloads into test fixtures.
import { appendFileSync } from "fs";
import { join } from "path";

const OUT = process.env.PROBE_OUT ?? join(import.meta.dir, "..", "out");

function safe(v: unknown, depth = 0): unknown {
  if (depth > 6) return "[depth]";
  if (v === null || typeof v !== "object") return typeof v === "function" ? "[fn]" : v;
  if (Array.isArray(v)) return v.slice(0, 50).map((x) => safe(x, depth + 1));
  const o: Record<string, unknown> = {};
  for (const k of Object.keys(v as object).slice(0, 80)) {
    if (k === "env" || k === "environment") {
      o[k] = "[redacted]";
      continue;
    }
    try { o[k] = safe((v as any)[k], depth + 1); } catch (e) { o[k] = `[throws ${e}]`; }
  }
  return o;
}

function log(host: string, kind: string, data: unknown) {
  const line = JSON.stringify({ t: Date.now(), pid: process.pid, host, kind, data: safe(data) });
  appendFileSync(join(OUT, `${host}.jsonl`), line + "\n");
}

const MARK = "PROBE-CONTEXT-MARKER";
const continued = new Set<string>();

// ---------------------------------------------------------------- V2
async function setup(ctx: any) {
  if (typeof ctx.session?.hook !== "function") return;
  const H = "v2";
  log(H, "setup", { keys: Object.keys(ctx), location: ctx.location, app: ctx.app, options: ctx.options, cwd: process.cwd() });
  const ac = new AbortController();

  (async () => {
    try {
      for await (const ev of ctx.event.subscribe({ signal: ac.signal })) log(H, `event:${ev?.type}`, ev);
    } catch (e) { log(H, "event:loop-error", String(e)); }
  })();

  const regs: Array<{ dispose(): Promise<void> }> = [];
  const hook = async (domain: string, name: string, fn?: (e: any) => void | Promise<void>) => {
    try {
      regs.push(await ctx[domain].hook(name, async (e: any) => {
        log(H, `hook:${domain}.${name}`, e);
        if (fn) await fn(e);
      }));
    } catch (e) { log(H, `hook-register-error:${domain}.${name}`, String(e)); }
  };

  await hook("session", "prompt");
  await hook("session", "context", (e) => { e.system.push({ type: "text", text: MARK }); });
  await hook("session", "compaction");
  await hook("session", "experimental.idle", async (e) => {
    // Stop-blocking test: admit one synthetic message, expect the same
    // execution to continue instead of the session going idle.
    if (continued.has(e.sessionID)) return;
    continued.add(e.sessionID);
    try {
      const r = await ctx.session.synthetic({ sessionID: e.sessionID, text: "PROBE-CONTINUE", delivery: "queue" });
      log(H, "action:synthetic", r);
    } catch (err) { log(H, "action:synthetic-error", String(err)); }
  });
  await hook("tool", "execute.before");
  await hook("tool", "execute.after", (e) => {
    if (e.status === "error") log(H, "tool:error-detail", { message: e.error?.message, str: String(e.error), own: Object.getOwnPropertyNames(e.error ?? {}), proto: Object.getOwnPropertyNames(Object.getPrototypeOf(e.error ?? {}) ?? {}) });
  });
  await hook("permission", "evaluate");
  await hook("shell", "create.before", (e) => { e.env.PROBE_ENV = "v2-shell-env"; });

  try {
    regs.push(await ctx.command.transform((ed: any) => ed.add({
      name: "probe:hello", description: "probe command",
      execute: async (inv: any) => { log(H, "command:execute", inv); },
    })));
  } catch (e) { log(H, "command-transform-error", String(e)); }
  try {
    regs.push(await ctx.skill.transform((ed: any) => log(H, "skill:list", ed.list().map((s: any) => ({ id: s.id, name: s.name, path: s.path })))));
  } catch (e) { log(H, "skill-transform-error", String(e)); }
  if (process.env.PROBE_MCP_TRANSFORM) {
    try {
      regs.push(await ctx.mcp.transform((ed: any) => ed.set("aide", { type: "local", command: ["bun", join(import.meta.dir, "..", "mini-mcp.ts"), join(OUT, "mcp-plugin.log")], environment: { AIDE_FORCE_INIT: "1" } })));
      log(H, "mcp:transform-ok", {});
    } catch (e) { log(H, "mcp-transform-error", String(e)); }
  }
  try { log(H, "command:list", await ctx.command.list()); } catch (e) { log(H, "command-list-error", String(e)); }

  return async () => {
    log(H, "cleanup", {});
    ac.abort();
    for (const r of regs) await r.dispose().catch(() => {});
  };
}

// ---------------------------------------------------------------- V1
async function server(ctx: any) {
  const H = "v1";
  log(H, "server", { keys: Object.keys(ctx), directory: ctx.directory, worktree: ctx.worktree, project: ctx.project, cwd: process.cwd() });
  const h = (name: string, fn?: (i: any, o: any) => void) => async (i: any, o: any) => {
    log(H, `hook:${name}`, { input: i, output: o });
    if (fn) fn(i, o);
  };
  return {
    event: async ({ event }: any) => log(H, `event:${event?.type}`, event),
    config: async (c: any) => {
      log(H, "hook:config", { keys: Object.keys(c) });
      c.command ??= {};
      c.command["probe:hello"] = { template: "probe hello", description: "probe command" };
    },
    "command.execute.before": h("command.execute.before"),
    "tool.execute.before": h("tool.execute.before"),
    "tool.execute.after": h("tool.execute.after"),
    "experimental.chat.system.transform": h("experimental.chat.system.transform", (_i, o) => o.system.push(MARK)),
    "experimental.session.compacting": h("experimental.session.compacting"),
    "permission.ask": h("permission.ask"),
    "shell.env": h("shell.env", (_i, o) => { o.env.PROBE_ENV = "v1-shell-env"; }),
  };
}

export default { id: "aide-probe", setup, server };
