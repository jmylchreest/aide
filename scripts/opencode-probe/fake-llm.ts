// Fake OpenAI-compatible chat-completions server for the OpenCode V1/V2 probe.
// Script per conversation (keyed off the request's messages):
//   no tool results yet          -> call the shell tool (echo $PROBE_ENV)
//   1 tool result                -> call the read tool on a missing file (forces a tool error)
//   last user msg PROBE-CONTINUE -> plain text "continued"
//   otherwise                    -> plain text "done"
// Requests without tools (titles, compaction) get a plain text reply.
// Every request body is appended to $OUT/requests-<label>.jsonl.
import { appendFileSync } from "fs";

const port = Number(process.env.PORT ?? 4999);
const out = process.env.OUT!;
const label = process.env.LABEL ?? "run";

type Msg = { role: string; content?: unknown; tool_calls?: unknown[] };
type ToolDef = { type: string; function: { name: string; parameters?: any } };

function text(c: unknown): string {
  if (typeof c === "string") return c;
  if (Array.isArray(c)) return c.map((p: any) => p?.text ?? "").join("");
  return "";
}

function fillArgs(tool: ToolDef, kind: "shell" | "read"): Record<string, unknown> {
  const props = tool.function.parameters?.properties ?? {};
  const req: string[] = tool.function.parameters?.required ?? Object.keys(props);
  const args: Record<string, unknown> = {};
  for (const name of new Set([...req, ...Object.keys(props)])) {
    const t = props[name]?.type;
    if (/command|cmd/i.test(name)) args[name] = "echo PROBE_ENV=$PROBE_ENV";
    else if (/path|file/i.test(name)) args[name] = process.env.PROBE_READ_PATH ?? "/nonexistent/probe-missing.txt";
    else if (req.includes(name)) args[name] = t === "number" || t === "integer" ? 1 : t === "boolean" ? false : "probe";
  }
  return args;
}

function decide(body: any): { tool?: { name: string; args: Record<string, unknown> }; text?: string } {
  const tools: ToolDef[] = body.tools ?? [];
  const msgs: Msg[] = body.messages ?? [];
  if (tools.length === 0) return { text: "Probe title" };
  const lastUser = [...msgs].reverse().find((m) => m.role === "user");
  if (lastUser && text(lastUser.content).includes("PROBE-CONTINUE")) return { text: "continued" };
  // Count tool results since the last real user prompt.
  const lastUserIdx = msgs.lastIndexOf(lastUser as Msg);
  const toolResults = msgs.slice(lastUserIdx + 1).filter((m) => m.role === "tool").length;
  const names = tools.map((t) => t.function.name);
  if (toolResults === 0) {
    const t = tools.find((t) => /^(bash|shell)$/.test(t.function.name));
    if (t) return { tool: { name: t.function.name, args: fillArgs(t, "shell") } };
  }
  if (toolResults === 1) {
    const t = tools.find((t) => /^read$/.test(t.function.name));
    if (t) return { tool: { name: t.function.name, args: fillArgs(t, "read") } };
  }
  return { text: `done (tools seen: ${names.join(",")})` };
}

const usage = { prompt_tokens: 120, completion_tokens: 12, total_tokens: 132 };

const server = Bun.serve({
  port,
  hostname: "127.0.0.1",
  async fetch(req) {
    const url = new URL(req.url);
    if (url.pathname.endsWith("/models"))
      return Response.json({ object: "list", data: [{ id: "probe-model", object: "model" }] });
    if (!url.pathname.endsWith("/chat/completions"))
      return new Response(`unhandled ${url.pathname}`, { status: 404 });
    const body = await req.json();
    const d = decide(body);
    appendFileSync(`${out}/requests-${label}.jsonl`, JSON.stringify({ path: url.pathname, decision: d, body }) + "\n");
    const id = "chatcmpl-probe";
    const base = { id, object: "chat.completion.chunk", created: 0, model: "probe-model" };
    const delta = d.tool
      ? { role: "assistant", tool_calls: [{ index: 0, id: `call_${Date.now()}`, type: "function", function: { name: d.tool.name, arguments: JSON.stringify(d.tool.args) } }] }
      : { role: "assistant", content: d.text };
    const finish = d.tool ? "tool_calls" : "stop";
    if (!body.stream) {
      return Response.json({
        id, object: "chat.completion", created: 0, model: "probe-model", usage,
        choices: [{ index: 0, finish_reason: finish, message: { role: "assistant", content: d.text ?? null, tool_calls: delta.tool_calls } }],
      });
    }
    const chunks = [
      { ...base, choices: [{ index: 0, delta, finish_reason: null }] },
      { ...base, choices: [{ index: 0, delta: {}, finish_reason: finish }] },
      { ...base, choices: [], usage },
    ];
    const sse = chunks.map((c) => `data: ${JSON.stringify(c)}\n\n`).join("") + "data: [DONE]\n\n";
    return new Response(sse, { headers: { "content-type": "text/event-stream" } });
  },
});
if (process.env.PROBE_PROVIDER_PORT) {
  appendFileSync(process.env.PROBE_PROVIDER_PORT, String(server.port));
}
console.error(`fake-llm listening on ${server.port} (${label})`);
