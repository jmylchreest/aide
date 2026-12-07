---
sidebar_label: Harness Integration
title: Adding or Upgrading a Harness
---

# Adding or Upgrading a Harness

AIDE translates host events at the adapter boundary. This register maps the events AIDE actually wires to its handlers, the data those handlers consume, and the points where a host can report native instruction files. The installed host and the AIDE adapter have separate versions. Check both when changing an integration.

The current register is based on [AIDE main at `4d152f5`](https://github.com/jmylchreest/aide/tree/4d152f5). OpenCode V2 and the Loom refresh contract are identified separately because they are developed on other branches.

## Hook and listener register

### Claude Code and Codex

Claude Code runs the commands in [the Claude plugin manifest](https://github.com/jmylchreest/aide/blob/4d152f5/.claude-plugin/plugin.json) with JSON on stdin. Codex's [hook generator](https://github.com/jmylchreest/aide/blob/4d152f5/src/cli/codex-config.ts) registers `aide-plugin hook <handler>` commands. Its [dispatcher](https://github.com/jmylchreest/aide/blob/4d152f5/src/cli/hook.ts) normalizes known aliases, sets `AIDE_PLATFORM=codex`, and invokes the shared scripts under `src/hooks/`.

| Host event | Claude Code handlers | Codex handlers | Data and behavior |
| --- | --- | --- | --- |
| `SessionStart` | `session-start`, `usage-catchup` | Same | Use `session_id`, `cwd`, and available startup and transcript data. Resolve the project, initialize session state, and emit initial context. Usage catch-up reads available transcript usage. |
| `UserPromptSubmit` | `skill-injector`, `usage-catchup` | Same | Use `prompt`, `session_id`, and `cwd`. Match and emit skills for the current prompt. The prompt text gives no native file inventory. |
| `PreToolUse` | `tool-tracker`, `write-guard`, `pre-tool-enforcer`, `context-guard`, `search-enrichment`, `agent-signals` | Same except `agent-signals` | Use `tool_name`, `tool_input`, caller identity, and the host's correlation IDs when present. Track calls, enforce write and role policy, and supply applicable context. Return guard decisions in the host's format. |
| `PostToolUse` | `tool-observe`, `hud-updater`, `comment-checker`, `context-pruning` | Same | Use tool identity, input, and result where available. Observe success, update HUD state, and inspect eligible output. The adapter must check which output changes the host can apply. |
| `PostToolUseFailure` | `tool-observe` | Same | Keep the tool call and its error linked. A failure has no success result to synthesize. |
| `SubagentStart` | `subagent-tracker` | Same | Use the parent session and `agent_id` or role from the host. Track the child and supply its context when supported. |
| `SubagentStop` | `subagent-tracker` | Unregistered | Claude Code closes child tracking using the child identifier. Codex supports this host event and the current AIDE generator leaves it unregistered. |
| `PreCompact` | `pre-compact` | Same | Use the session or actor and compaction trigger when supplied. Save state and suspend context comparisons while compaction is pending. |
| `PostCompact` | Unregistered | `post-compact` | Codex confirms the actor's context reset. AIDE only treats a completed compaction as a reset. |
| `Stop` | `persistence`, `session-summary`, `agent-cleanup`, `reflect` | `persistence`, `session-summary`, `agent-cleanup`, `session-end` | Use stop state and the available transcript. Handle continuation decisions separately from observational work. |
| `SessionEnd` | `session-end`, `usage-catchup` | Unregistered | End session-scoped state and record final usage where available. The generated Codex config calls its cleanup from `Stop`. |

Common command-hook fields are `hook_event_name`, `session_id`, `cwd`, and, where available, `transcript_path`, `agent_id`, `agent_name`, `permission_mode`, and `tool_use_id`. The [normalizer](https://github.com/jmylchreest/aide/blob/4d152f5/src/lib/hook-utils.ts) accepts known camel-case aliases such as `sessionId`, `toolInput`, and `workingDirectory`. Preserve the distinction between the session and a child actor. Use the launch checkout for file and project attribution. Treat missing correlation fields as unknown.

Keep stdout reserved for the host output protocol. Send diagnostics to the AIDE debug log. AIDE's [hook policy](https://github.com/jmylchreest/aide/blob/4d152f5/src/lib/hook-policy.ts) identifies observational handlers that can run in the background. Guard and context handlers need the host's synchronous response boundary. Consult the host's schemas for allowed outputs and differences between the CLI, managed app server, and IDE. [Claude Code hooks](https://code.claude.com/docs/en/hooks) · [Codex hooks](https://learn.chatgpt.com/docs/hooks)

### OpenCode V1

The [OpenCode V1 adapter](https://github.com/jmylchreest/aide/blob/4d152f5/src/opencode/hooks.ts) registers plugin callbacks. It keeps the host session identifier and location and translates the payload into AIDE's shared behavior.

| OpenCode hook or event | AIDE listener | Data and behavior |
| --- | --- | --- |
| `config` | `createConfigHandler` | Register AIDE commands and skill discovery paths in the host config. |
| `command.execute.before` | `createCommandHandler` | Use command name, arguments, and session ID to prepare a skill invocation. |
| event `session.created` | `handleSessionCreated`, `establishContext` | Use `properties.info.id`; initialize session tracking and prepare welcome context. |
| event `session.compacted` | `establishContext`, pruning tracker, `updateContextWindow` | Use the session ID to confirm that compaction completed. |
| event `session.idle` | `handleSessionIdle` | Evaluate persistence and session-summary work at idle. |
| event `session.deleted` | `handleSessionDeleted` | Use the session ID to clean up tracked session state. |
| event `message.part.updated` | `openCodeUsageEvent`, `handleMessagePartUpdated` | Read `properties.part` and its session/message identity. Observe usage and match skills where applicable. |
| `tool.execute.before` | `createToolBeforeHandler` | Use tool name, call ID, session ID, and arguments for policy, tracking, and tool-input adjustments. |
| `tool.execute.after` | `createToolAfterHandler` | Use the completed tool's identity and output for observation and supported output adjustments. |
| `permission.ask` | `createPermissionHandler` | Check host permission requests against AIDE's agent-role policy. |
| `shell.env` | `createShellEnvHandler` | Add the AIDE session and actor environment to the host shell boundary. |
| `experimental.session.compacting` | `createCompactionHandler` | Preserve context and prepare a partial summary before compaction. |
| `experimental.chat.system.transform` | `createSystemTransformHandler` | Receives system text blocks, session context, and model identity. Appends AIDE's welcome, skill, and session context. The registered interface supplies no typed loaded-file paths. |

### OpenCode V2 adapter in review

[PR #138](https://github.com/jmylchreest/aide/pull/138) adds the V2 adapter on top of [PR #137](https://github.com/jmylchreest/aide/pull/137). The [reviewed V2 registration source](https://github.com/jmylchreest/aide/blob/09ae2a77a3b3313e90044e0776ef4d11f783a81d/src/opencode/v2.ts) uses these boundaries.

| OpenCode V2 boundary | AIDE behavior in PR #138 |
| --- | --- |
| `session.prompt` | Lazily initialize the session and handle the submitted prompt and skill matching. |
| `session.context` | Ensure the session is started, run the shared system transform, and append text to `event.system` before a model request. |
| `session.compaction` | Run the shared compaction handler and add preserved context. |
| `session.experimental.idle` | Apply V2 persistence while the current execution is still active. The adapter can queue synthetic continuation input. |
| `tool.execute.before`, `tool.execute.after` | Map tool identity, parameters, results, and failures into the shared engine. |
| `permission.evaluate`, `shell.create.before` | Apply permission policy and pass shell environment at the V2 boundaries. |
| `command.transform`, `skill.transform` | Register AIDE commands and publish skills through V2 transforms. |
| `session.execution.succeeded`, `session.execution.failed`, `session.execution.interrupted` | Mark the tracked execution stopped. |
| `session.compaction.ended`, `session.step.ended` | Confirm compaction and record per-step usage, respectively. |
| `session.deleted`, location teardown | Drain observations and end tracked session state; dispose registrations at teardown. |

The adapter scopes events to the sessions it started in its own location. `session.instructions.updated` is present in the PR's fixtures. The adapter does not yet consume it for Loom. [V2 plugin migration](https://opencode.ai/docs/build/plugins/migrate-v1)

## Loaded instruction evidence

Report only files the host has actually placed in the relevant model context. A configured glob, a file-change notification, a normal tool read, and a transcript path are different kinds of evidence. Keep evidence scoped to the host, location, session, and applicable actor or request. When the host exposes deltas, apply removals and clear or rebuild the inventory when context is replaced, compacted, or moved. A later file edit by itself gives no assurance that the host has read the new contents.

| Harness boundary | What it exposes | What an adapter can report |
| --- | --- | --- |
| **Claude Code `InstructionsLoaded`** | Absolute `file_path`, scope (`memory_type`), `load_reason`, and optional `globs`, `trigger_file_path`, and `parent_file_path`. It covers native Claude files, imported files, and lazy or conditional rules. | Report the event's `file_path`. Use the trigger and parent fields only for provenance. The event is asynchronous, so the first startup injection may run before evidence arrives. Direct `AGENTS.md` loading through Claude's Project instructions setting gives no event. AIDE main has no listener registered for it. [Claude Code event schema](https://code.claude.com/docs/en/hooks#instructionsloaded) |
| **Claude Code `SessionStart`, `UserPromptSubmit`, `FileChanged`** | Session data, a prompt, or a changed path, respectively. | Use those events to refresh context or invalidate old evidence. They provide no loaded-file inventory. [Claude Code hook schemas](https://code.claude.com/docs/en/hooks) |
| **Codex `SessionStart`, `UserPromptSubmit`, and compaction hooks** | Session, checkout, prompt or trigger, and optional transcript path. | Request fresh context at a supported injection boundary. The documented payloads give no native file list to populate `already_injected`. Keep native discovery rules and transcript formats out of the evidence path. [Codex hook schemas](https://learn.chatgpt.com/docs/hooks) |
| **OpenCode V1 system transform** | An array of system strings, without typed filepath metadata in AIDE's adapter interface. | Keep the inventory empty until a supported version exposes authoritative files. Text found in a prompt is insufficient to identify a configured local source uniquely. |
| **OpenCode V2 `session.context`** | Experimental `metadata.experimental.instructions` gives `{key, text}` per assembled source. In v2.4.4, the `core/instructions` source renders local paths or URLs in its text. This is a grouped, version-specific rendering. | Prefer a structured path inventory when the host provides one. Any adapter that extracts paths from the v2.4.4 rendering needs version-pinned fixtures, strict source and format checks, and a fail-open path for ambiguous input. A key alone is insufficient. Skip URLs for local path matching. [V2 model request hooks](https://opencode.ai/docs/build/plugins/server#model-requests) · [OpenCode v2.4.4 rendering](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/core/src/instruction-discovery.ts) |
| **OpenCode V2 `session.instructions.updated`** | A session-scoped delta from source keys to content hashes or a removal marker. The v2.4.4 discovery source uses `core/instructions` for the whole group. | Invalidate or refresh evidence for changed sources. The group delta contains no per-file absolute paths. Rendered updates can mention removed files or show diffs, so a path mentioned in an update is insufficient evidence by itself. [OpenCode instruction state](https://github.com/anomalyco/opencode/blob/v2.4.4/packages/core/src/instructions/index.ts) · [PR #138 event fixture](https://github.com/jmylchreest/aide/blob/09ae2a77a3b3313e90044e0776ef4d11f783a81d/src/test/fixtures/opencode/v2/event_session.instructions.updated.json) |

## Loom refresh contract

The Loom development work for [issue #140](https://github.com/jmylchreest/aide/issues/140) supplies a common read-only refresh command. This interface is separate from the hook register on main.

- The AIDE daemon owns the configured watch set. It watches parent directories for exact files, configured roots and subdirectories for globs, eligible symlink targets, and managed decision and memory stores. Discovery applies the glob and file-safety rules before publishing a snapshot. Ordinary one-shot `aide-loom` commands take a snapshot and exit. The explicit `watch` command is the standalone long-running mode.
- Any adapter can request a fresh render with `aide session context`. With `--harness-context-stdin` it can pass an `already_injected` array of absolute local file paths. Resolve aliases to real paths on both sides. Filter matching guidance and references for that request. Keep the watched inventory and structured decision and memory records available.
- `--if-loom-unchanged=HASH` uses the previous response's `loom_context_hash` for the same context request. The comparison includes the effect of suppression. A change in either the current sources or the evidence can require a new result. When debug logging is enabled, log the skipped source and path without logging its contents.
- A filepath is evidence of what the adapter says is currently loaded. If an adapter has only an old observation after a source edit, it should drop that observation until it has fresh evidence. If a host only supports appending context, future requests can stop receiving a duplicate from AIDE. Earlier copies can remain in host history.

```sh
printf '%s\n' '{"already_injected":["/absolute/path/to/AGENTS.md"]}' |
  aide session context --harness-context-stdin
```

## Adding or upgrading an adapter

1. Identify the host version, entry point, config scope, transport, and supported hook interface. Record what happens for existing, new, and resumed sessions.
2. Capture representative payload fixtures from that version. Include startup, tool success and failure, child actors, compaction, and termination. Normalize aliases at the boundary and preserve host correlation IDs and permission semantics.
3. Wire existing shared handlers where the event semantics match. Separate side effects from request-time context rendering. Only startup runs initialization; use the read-only context request to refresh instructions.
4. Identify which payloads prove a file was actually loaded. Verify session and actor isolation, alias resolution, edits and removals, and uncertain evidence. Keep the inventory empty on versions that cannot supply it reliably.
5. Test against the real host and update the installer, plugin manifest or generator, this register, and the platform's getting-started page where their behavior changes. Exercise an upgrade with existing config and compare tool names, shell environment, policy responses, prompt injection, and cleanup. Test the host's failure and timeout behavior without corrupting stdout.

Use [Hooks](hooks.md) for the user-facing behavior and [Platform Comparison](platform-comparison.md) for the feature overview.
