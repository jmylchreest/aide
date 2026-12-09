# OpenCode V2 probe findings

Tested live: OpenCode V2 `@opencode/cli` 2.4.3 and V1 1.18.35, offline against a fake
OpenAI-compatible model (`fake-llm.ts`), probe plugin `probe/index.ts`, isolated XDG homes.
Payload fixtures: `src/test/fixtures/opencode/{v1,v2}/*.json` (paths scrubbed to /work, /spike; shell env reduced).

## Settled

| Question | Answer (observed) |
|---|---|
| Dual export | `export default { id, setup, server }` (plain object, no `@opencode/plugin` import) works on both. V2 calls only `setup`. **Correction (2026-12-01):** V1 1.19.6 calls `server` *and* `setup` (with its V1 context); the spike missed it because the probe logged `setup` calls to `v2.jsonl`. `setup` must ignore non-V2 contexts. |
| Instance model | One `setup` per location (directory); torn down on `location.shutdown` via the returned cleanup. Aide's per-cwd state fits. |
| `ctx.location` | `{ directory, project: { id, directory, canonical } }`. No `worktree`. `project.id` = root commit hash as in V1. |
| Logging | No log API on the V2 context. Need own logger (debug file / stderr). |
| V1 events Aide uses | V2 uses prompt and context hooks rather than `message.part.updated`. Aide handles V2 execution and compaction events and listens for `session.deleted`. |
| Session start | First signal is `session.prompt` hook (`{sessionID, messageID, prompt:{text, files}, delivery}`) — use for lazy session init + skill matching (replaces part-streaming dedup). |
| Context injection | `session.hook("context")`: `e.system.push({type:"text", text})` reached the model. Fires **every step** (4× in a 3-tool-call turn) — must be idempotent. Not run for title requests. |
| Compaction | `session.hook("compaction")` payload = context payload (+ optional `result`). Events `session.compaction.started/ended/failed` replace `session.compacted`. |
| Persistence / autopilot | `session.hook("experimental.idle")` + `ctx.session.synthetic({sessionID, text, delivery:"queue"})` **continued the same execution** — preventive stop-blocking, better than V1's reactive re-prompt. Payload `{sessionID, background:[…]}`; `background` lists running subagents/shells. |
| Tools | `tool.hook("execute.before"/"execute.after")`. Names/args changed: `bash`→`shell`, `read` takes `path` (not `filePath`). Need a V2 name/arg normalisation map for tool tracking. |
| Tool errors | `execute.after` with `status:"error"`; `error.message` readable but **non-enumerable** (JSON.stringify shows only `_tag`). Closes the FUTURES.md friction gap on V2. |
| Usage | `session.usage.updated` is **cumulative** per session; `session.step.ended` `{sessionID, assistantMessageID, finish, tokens}` is per step (the V1 step-finish equivalent). |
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

## End-to-end with the real plugin (2026-12-01)

`e2e.sh` runs the packaged plugin (copy-src) on V1 1.18.35, V1 1.19.6 and V2 2.4.3 with
`AIDE_DEBUG=1`, `aide mcp`, a git project, and a fake model that runs a shell command, reads a
missing file and writes a comment-heavy file. All hooks and observations checked from
`.aide/_logs/debug.log`; aide-web (0.2.2, isolated HOME) shows the same tool calls, per-step
usage and injections for all three. Findings:

- **Observation worker never ran on OpenCode (V1 or V2).** It was spawned as
  `process.execPath worker.ts`; inside OpenCode execPath is the compiled opencode binary.
  Fixed with `BUN_BE_BUN=1`.
- V2 loads a plugin **directory** (package.json), not a file: "configured plugin path must be a
  directory".
- V1 does not call `tool.execute.after` for a failed tool; V2 does (`status:"error"`).
- V1 `message.part.updated` text parts carry no role; assistant text was treated as a prompt.
- V1 1.19.x `run` auto-rejects `external_directory` permissions, ending the session.
- Persistence: V2 `experimental.idle` + `session.synthetic` kept one execution going for 20
  continuations, then released at the cap. V1 re-prompted after idle.
- aide 0.2.2 (installed) predates `state increment`; persistence on current TS needs a newer
  binary (it safely allows stop otherwise). The E2E used a shim.

Harness quirks (not aide): V1 `run` intermittently stalls at startup ("init") before any plugin
hook, with any plugin; a bare `opencode --version` against the real home reproduced it once.
With `--print-logs`, V2 lost aide's detached workers. Don't override `XDG_RUNTIME_DIR`: aide's
sockets go there and long paths overflow the 108-byte limit.

## Lifecycle verification

- The V2 probe executes `aide:debug` with an attachment, requests compaction,
  and deletes the session. It checks the saved prompt and compaction checkpoint,
  checks that compaction preserves Aide's mode, and waits for Aide's session
  state to be removed.
- The packaged V2 plugin registers skills through `skill.transform`.
- The V2 shell creation hook does not expose a session ID. The model's `shell`
  tool sets `OPENCODE_SESSION_ID` after the hook.
