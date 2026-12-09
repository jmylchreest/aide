# OpenCode V2 compatibility plan

Status: implemented on `feat/opencode-v2` (2026-12-01) · Verified end-to-end on OpenCode V2 2.4.3 and
V1 1.18.35 / 1.19.6 (`scripts/opencode-probe/e2e.sh`) · CI smoke job not done (see Slice 6)

## Outcome summary

All slices landed. Beyond the plan, end-to-end runs of the real plugin found and fixed:
- aide's observation worker never ran on OpenCode at all (spawned via the opencode binary);
- V1 calls the default export's `setup` too, which started a second engine and blanked debug logs;
- V1 treated assistant text as user prompts for skill matching / reflection;
- queued observations were lost when a host exited right after a tool call.
See `scripts/opencode-probe/FINDINGS.md`.

## Goal

Make the aide OpenCode plugin (`@jmylchreest/aide-plugin`) work on OpenCode V2 **while keeping V1 support**,
from one npm package, with V1 behaviour unchanged at every merge.

V1 plugins do not run on V2: the plugin API was replaced (`Plugin.define({ id, setup })` with
domain-scoped hooks), and the V1 events aide relies on no longer fire. The server/client API also
moved to `@opencode/client`.

## Approach

One package, one default export that both hosts understand (verified live on both):

```ts
export default { id: "aide", setup: v2Setup, server: v1Plugin };
```

V2 calls only `setup`; V1 (≥ 1.18.29) calls `server` — and 1.19.x also calls `setup` with its V1
context, so `setup` ignores non-V2 contexts. Behind both sits a host-neutral core
extracted from today's `src/opencode/hooks.ts`, so each feature is implemented once and wired twice.

```
                 ┌───────────── src/opencode/index.ts (dual default export) ─────────────┐
                 │                                                                         │
   V1 host ──▶ server()  src/opencode/v1.ts            src/opencode/v2.ts  setup() ◀── V2 host
                 │  V1 hooks + events                  V2 domains: session/tool/   │
                 │                                     permission/shell/command/   │
                 │                                     event/mcp                   │
                 └──────────────▶  src/opencode/core/  (host-neutral handlers)  ◀───┘
                                    + HostPort { log, continueSession }
                                    + tool-name normalisation
                                          │
                                   src/core/*  +  aide binary
```

## V1 → V2 mapping (verified)

| aide needs | V1 (today) | V2 |
|---|---|---|
| Project root | `ctx.directory`, `ctx.worktree`, `ctx.project.worktree` | `ctx.location.directory`, `ctx.location.project.{id,directory,canonical}` (no worktree) |
| Logging | `client.app.log` | **none** — own logger |
| Session start / init | `session.created` event | first `session.hook("prompt")` per sessionID (lazy) |
| Skill matching on user text | `message.part.updated` + dedup | `session.hook("prompt")` → `prompt.text` |
| System-prompt injection | `experimental.chat.system.transform` | `session.hook("context")` → `e.system.push({type:"text", text})` — **fires every step** |
| Compaction context | `experimental.session.compacting` | `session.hook("compaction")` (same payload as context, + optional `result`) |
| Compacted signal | `session.compacted` event | `session.compaction.ended` event |
| Persistence (autopilot) | `session.idle` event → `client.session.prompt` (reactive) | `session.hook("experimental.idle")` → `ctx.session.synthetic({sessionID, text, delivery:"queue"})` — **continues the same execution (preventive)** |
| Summary / reflect on stop | `session.idle` event | `session.execution.succeeded` event |
| Session teardown | `session.deleted` event | `session.deleted` event + location cleanup |
| Slash commands | `config` hook → `command[...] = { template }` + `command.execute.before` | `command.transform(ed => ed.add({ name, description, execute }))` |
| Skill dirs for native skill tool | `config` hook → `skills.paths` | `skill.transform` (add untested) |
| Tool tracking | `tool.execute.before/after` | `tool.hook("execute.before"/"execute.after")` |
| Tool failures | not observable | `execute.after` with `status:"error"`; `error.message` is **non-enumerable** |
| Permission | `permission.ask` | `permission.hook("evaluate")` (`action`, `resources`, `effect`) |
| Shell env | `shell.env` | `shell.hook("create.before")` → `e.env` |
| Token usage | `message.part.updated` (step parts) | `session.step.ended` event (`session.usage.updated` is cumulative) |
| MCP server | installer writes `mcp.aide` | installer config works as-is; plugin can also self-register via `ctx.mcp.transform` |

Tool names/args per host (observed):

| Logical | V1 | V2 |
|---|---|---|
| shell | `bash` `{command, description}` | `shell` `{command, …}` |
| read | `read` `{filePath}` | `read` `{path}` |

## Slices

Order: `1 → 1b → 2 → 3 → 4a → {4b, 4c, 4d, 5} → 6`. Slices 1–3 change nothing for V1 users
(except 1b's deliberate fixes). 4a is the first slice where aide is usable on V2.

---

### Slice 1 — Spike assets + HostPort seam
**Size:** S · **Depends on:** — · **Behaviour change:** none

- Commit the spike harness to `scripts/opencode-probe/` (fake OpenAI-compatible model, probe plugin,
  run script, findings) and the captured payloads to `src/test/fixtures/opencode/{v1,v2}/`.
- Introduce `HostPort { log(level, message), continueSession(sessionId, text) }` in
  `src/opencode/core/host.ts`.
- Replace the ~8 `client.app.log` calls and the `client.session.prompt` re-prompt in `hooks.ts` with
  the V1 `HostPort` implementation.

**Done when:** existing `src/test/opencode-*.test.ts` pass unchanged; no direct `state.client.*` use
left outside the V1 HostPort.

### Slice 1b — Tool-name normalisation (fixes V1 bugs)
**Size:** S · **Depends on:** 1 · **Behaviour change:** yes, V1 bug fixes

The spike showed current V1 sends lowercase tool names and camelCase args, so today:
- `createToolBeforeHandler` records `args.file_path` (always undefined on V1 — real key is `filePath`);
- the eco-mode check in `createPermissionHandler` compares against `Edit`/`Write`/`Bash` (never matches).

- Add `normaliseTool(host, tool, args) → { name, filePath?, command?, description? }` in
  `src/opencode/core/tools.ts` covering V1 and V2 names (table above, extended for edit/write/glob/grep).
- Use it at every tool-name/arg read site in `hooks.ts`.
- Also confirm whether V1's `permission.ask` hook still fires on 1.18.x — in the spike an `ask`
  permission emitted the `permission.asked` event but did **not** call the hook. If dead, note it and
  decide whether to move the logic to the event or drop it.

**Done when:** fixture-driven tests prove file paths and commands are captured for V1 `bash`/`read`/
`edit`/`write` payloads and V2 `shell`/`read`.

**Outcome (done):** the gap was wider than the two sites above. `partial-memory`, `tool-tracking` and
`tool-enforcement` match Claude Code names (`Write`, `Bash`, ...), so on V1 they never matched
OpenCode's lowercase names either. `normaliseTool` maps onto that canonical vocabulary (reusing
`canonicalToolName` from `core/tool-observe.ts`), so V1 OpenCode now writes partial memories, gets
`Bash(cmd)`/`Read(file)` HUD labels, and reports tool stats under the same names as Claude Code.
`permission.ask` confirmed dead on V1 1.18.35 (forced `bash: "ask"`: event fired, hook did not);
its input also carries the category in `permission`, with `tool` = `{messageID, callID}`. Kept,
reading `permission`; V2's `permission.evaluate` gives the logic a live path in 4b.

### Slice 2 — Split `hooks.ts` into host-neutral core + contract tests
**Size:** M (split into 2a lifecycle/events and 2b tools/permission/shell/system/compaction if review gets heavy) · **Depends on:** 1b · **Behaviour change:** none

- Move handler bodies into `src/opencode/core/` as functions over neutral inputs
  (sessionId, prompt text, normalised tool call/result/error, system array) returning what to inject.
- `hooks.ts` becomes `src/opencode/v1.ts`: thin V1 wiring only (~150 lines).
- Add a shared **contract suite** (`src/test/opencode-contract.test.ts`) parameterised by host adapter,
  driven by the committed fixtures. V1 adapter only for now.
- Make context injection idempotent per (session, step) — required by V2, harmless on V1.

**Done when:** all existing OpenCode tests + the contract suite pass on V1; `v1.ts` contains no logic
beyond translating V1 shapes.

### Slice 3 — Dual-export shell
**Size:** S · **Depends on:** 2 · **Behaviour change:** none on V1

- `src/opencode/v2.ts` with `setup(ctx)`: resolve root from `ctx.location` (extend `resolveProjectRoot`
  to accept a location input), init aide, log via the V2 logger, return cleanup.
- Entry default export `{ id: "aide", setup, server }`. Decide whether to keep the named `AidePlugin`
  export for V1 < 1.18.29 (the V1 loader calls every exported function — test for double load).
- `@opencode/plugin` as a **devDependency** for types only; no runtime import.
- Add the V2 fake context to the contract suite (all V2 cases `todo` until slice 4).

**Done when:** probe run shows aide loads exactly once on V1 1.18.x and V2 2.4.x.

### Slice 4a — V2 lifecycle + context injection (minimum viable V2)
**Size:** M · **Depends on:** 3

- `ctx.event.subscribe({ signal })` loop in `setup`, aborted by cleanup.
- Lazy session init on first `session.prompt` per sessionID (welcome context, memories, decisions).
- `session.hook("context")` system injection (idempotent).
- `session.compaction.ended` → context-window/pruning bookkeeping (V1 `session.compacted` path).
- `session.execution.succeeded` → session summary + `aide reflect run`.
- **Open:** session teardown (`aide session end`). Investigate `session.archived`, session removal
  events, and `location.shutdown`; pick one and document it.

**Done when:** on V2, memories/decisions reach the model (verified with the probe harness) and the
contract suite's lifecycle cases pass for both hosts. Ship as "V2 preview" if desired.

### Slice 4b — V2 tools, permission, shell
**Size:** S–M · **Depends on:** 4a (event loop), 1b

- `tool.hook("execute.before"/"execute.after")` via `normaliseTool`.
- `status:"error"` → `recordToolEvent({ errorText: error.message })` (read `.message` explicitly).
  Remove the OpenCode caveat from `FUTURES.md`.
- `permission.hook("evaluate")`, `shell.hook("create.before")`.

### Slice 4c — V2 commands + skills
**Size:** M · **Depends on:** 4a

- Register `aide:<skill>` via `command.transform`; `execute` injects skill instructions directly
  (`ctx.session.synthetic` / prompt), removing the V1 "don't use the skill tool" template workaround on V2.
- Skill matching from `session.hook("prompt")`.
- Register aide skill directories via `skill.transform` (verify `add` works).

### Slice 4d — V2 compaction, persistence, usage
**Size:** M · **Depends on:** 4a

- `session.hook("compaction")` → push aide compaction context into `e.system`.
- Persistence: `session.hook("experimental.idle")` + `ctx.session.synthetic(... delivery:"queue")`;
  respect `background` (don't nudge while own subagents/shells run). Guard against nudge loops.
- `session.usage.updated` → model-usage observe events (replaces `openCodeUsageEvent`).

### Slice 5 — Installer / CLI
**Size:** S · **Depends on:** 3 · can run alongside 4b–4d

- V2 accepts the current V1-shaped output (`plugin`, `mcp.aide` with `enabled`), so **no format change**.
- `status`: detect host version (`opencode --version`) and report V1/V2; recognise `plugins` and
  `mcp.servers.aide` shapes too, so `status`/`uninstall` work on configs users migrated by hand.
- `adapters/opencode/generate.ts`: V2 needs a plugin **directory**, not a file.
- Optional: on V2, self-register the MCP server from the plugin via `ctx.mcp.transform` instead of
  config (decide; would let `install` skip MCP config on V2).

### Slice 6 — Docs, skill, CI smoke, release
**Size:** S–M · **Depends on:** 4a–4d, 5

- `docs/docs/getting-started/opencode.md` + `adapters/opencode/README.md`: V1/V2 support matrix,
  revised Known Limitations (tool errors now captured on V2; persistence preventive on V2;
  still no subagent lifecycle hooks — only `experimental.idle.background`).
- `skills/context-usage`: V2 tables are `session_v2` / `session_message` / `session_part` (same DB path).
  Add V2 queries with detection.
- CI smoke job: run the probe harness against pinned V1 and V2 binaries (`--standalone`, isolated
  `XDG_*`, pre-warmed V1 provider cache). **Not done:** `e2e.sh` exists and passes locally, but V1
  `run` stalls intermittently at startup (before any plugin hook), so a CI job needs retry/quarantine
  design first, plus an aide binary built from the branch (the E2E's persistence check needs
  `state increment`, newer than the 0.2.2 release).

## Testing notes (from the spike)

- V2 runs a shared background service on fixed port **49374** regardless of HOME — always use
  `--standalone` in tests.
- V2 resolves paths from `XDG_*` (or the passwd home), **not `$HOME`** — set all four XDG vars.
- V1 with an `npm` provider stalls on a cold package cache — pre-warm in CI.
- Plugin-only probing needs no API keys: the fake model in `scripts/opencode-probe/` drives tool calls,
  a tool error, and the idle continuation deterministically.

## Open questions

1. ~~V2 session teardown signal~~ `session.deleted`, plus location cleanup (process end, like Claude
   Code's SessionEnd), after draining queued observations.
2. ~~Named `AidePlugin` export?~~ Retained for existing generated development shims. The supported V1 loader (1.18.29+) selects the default object's server.
3. ~~MCP via config vs self-registration?~~ Config on both hosts: one path, verified on both.
4. ~~Is V1's `permission.ask` hook dead on 1.18.x?~~ Yes on 1.18.35 (Slice 1b).
5. V1 end-of-support: none planned; revisit when OpenCode announces V1 EOL.
