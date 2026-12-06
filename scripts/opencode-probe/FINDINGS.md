# OpenCode V2 spike — findings (2026-11-30)

Tested live: OpenCode V2 `@opencode/cli` 2.4.3 and V1 1.18.35, offline against a fake
OpenAI-compatible model (`fake-llm.ts`), probe plugin `probe/index.ts`, isolated XDG homes.
Payload fixtures: `src/test/fixtures/opencode/{v1,v2}/*.json` (paths scrubbed to /work, /spike; shell env reduced).

## Settled

| Question | Answer (observed) |
|---|---|
| Dual export | `export default { id, setup, server }` (plain object, no `@opencode/plugin` import) works on both. V2 called only `setup`; V1 1.18.35 called only `server`. No double registration. |
| Instance model | One `setup` per location (directory); torn down on `location.shutdown` via the returned cleanup. Aide's per-cwd state fits. |
| `ctx.location` | `{ directory, project: { id, directory, canonical } }`. No `worktree`. `project.id` = root commit hash as in V1. |
| Logging | No log API on the V2 context. Need own logger (debug file / stderr). |
| V1 events Aide uses | **None fire on V2**: no `session.created`, `session.idle`, `session.deleted`, `session.compacted`, `message.part.updated`. |
| Session start | First signal is `session.prompt` hook (`{sessionID, messageID, prompt:{text, files}, delivery}`) — use for lazy session init + skill matching (replaces part-streaming dedup). |
| Context injection | `session.hook("context")`: `e.system.push({type:"text", text})` reached the model. Fires **every step** (4× in a 3-tool-call turn) — must be idempotent. Not run for title requests. |
| Compaction | `session.hook("compaction")` payload = context payload (+ optional `result`). Events `session.compaction.started/ended/failed` replace `session.compacted`. |
| Persistence / autopilot | `session.hook("experimental.idle")` + `ctx.session.synthetic({sessionID, text, delivery:"queue"})` **continued the same execution** — preventive stop-blocking, better than V1's reactive re-prompt. Payload `{sessionID, background:[…]}`; `background` lists running subagents/shells. |
| Tools | `tool.hook("execute.before"/"execute.after")`. Names/args changed: `bash`→`shell`, `read` takes `path` (not `filePath`). Need a V2 name/arg normalisation map for tool tracking. |
| Tool errors | `execute.after` with `status:"error"`; `error.message` readable but **non-enumerable** (JSON.stringify shows only `_tag`). Closes the FUTURES.md friction gap on V2. |
| Usage | `session.usage.updated` event: `{sessionID, cost, tokens:{input, output, reasoning, cache:{read, write}}}`. |
| End of execution | `session.execution.succeeded/failed/interrupted` (replace `session.idle` for summaries/reflection). |
| Permission | `permission.hook("evaluate")`: `{sessionID, agent, action:"shell", resources:[cmd], source:{type:"tool",…}, effect}`. |
| Shell env | `shell.hook("create.before")` env mutation worked (`PROBE_ENV` visible to the command). |
| Commands | `command.transform(ed => ed.add({name, description, execute}))` registered `probe:hello`. |
| Config compat | V2 accepts Aide's **current V1-shaped installer output**: `plugin: [...]` loaded the plugin; `mcp.aide {type, command, environment, enabled:true}` started the server with env and exposed its tools. V2 shape (`mcp.servers`) also works. **Installer can stay as-is.** |
| Plugin-registered MCP | `ctx.mcp.transform(ed => ed.set("aide", {type:"local", command, environment}))` works — V2 path could self-register MCP. |
| Same DB path, new schema | `~/.local/share/opencode/opencode.db` on both, but V2 tables are `session_v2`, `session_message`, `session_part` (V1: `session`, `message`, `part`). `skills/context-usage` queries break on V2. |

## Operational gotchas (for CI / dev)

- V2 runs a shared **background service on a fixed port (49374)**, regardless of HOME. Use `--standalone` for isolated runs.
- V2 resolves paths from `XDG_*` / passwd home, **not `$HOME`** — isolate with all four XDG vars.
- V1 first run with an `npm` provider stalls ~minutes on cold cache (package install) — pre-warm in CI.
- V1 may need `--print-logs` to see why a run is stuck.

## Side finding (V1, confirmed)

On V1 1.18.35 an `ask` permission emitted the `permission.asked` event but the `permission.ask`
plugin hook was **not** invoked — both for `external_directory` and with `permission: {bash: "ask"}`
forced (`PROBE_EXTRA`). The event's `tool` is `{messageID, callID}`; the category is `permission`.

## Still open

- `session.deleted` equivalent on V2 (session removal / archive) — not exercised; check
  `session.archived` / location shutdown for `aide session end` teardown.
- `skill.transform` for registering Aide skill directories (listing works; `add` untested).
- Subagent lifecycle: only visible via `experimental.idle.background` (kind `subagent`) and the
  `subagent` tool — no start/stop hooks.
