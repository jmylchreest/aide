# Hooks

Hooks let AIDE respond when your harness starts a session, receives a prompt, runs a tool or tries to stop. For example, AIDE can supply project decisions before the agent starts work and point out unfinished tasks before the turn ends.

The table uses command hook names. Your harness may expose a different event for the same step or omit it entirely.

For event payloads, handler mappings, and guidance on adding or upgrading an adapter, see [Adding or Upgrading a Harness](harness-integration.md).

## Hook Reference

| Hook               | Trigger                   | Purpose                                               |
| ------------------ | ------------------------- | ----------------------------------------------------- |
| `SessionStart`     | New conversation begins   | Initialize state, inject memories and decisions       |
| `SessionEnd`       | Session closes cleanly    | Cleanup session state, record metrics                 |
| `UserPromptSubmit` | User sends a message      | Match and inject skills (fuzzy trigger matching)      |
| `PreToolUse`       | Before tool execution     | Track tools, enforce agent roles, write guard         |
| `PostToolUse`      | After tool execution      | Update tool stats, capture partial memories, check AI comment bloat |
| `SubagentStart`    | Agent spawned             | Track active agents, inject memories                  |
| `SubagentStop`     | Agent finished            | Agent cleanup, update tracking                        |
| `Stop`             | Agent tries to end a turn | Check for unfinished work and request another turn if needed |
| `PreCompact`       | Before context compaction | Preserve state snapshot before summarization          |

## Codex native tools

Codex reports native patches as `apply_patch` even when a hook matched the
`Write` or `Edit` alias. AIDE checks each proposed file addition for an
existing target. After a patch it checks added code for unnecessary comments,
using the destination of a move. It ignores removed lines and unchanged context.

Codex reports shell commands as `Bash`. The existing pre-tool hook recognises
simple single-file reads and symbol searches with `cat`, `head`, `tail`,
`sed -n`, `rg` or `grep`, including common RTK wrappers. It passes the
arguments to the read or search check without executing the command. Targeted
reads skip large-file advice. Search enrichment requires an indexed match.
Pipelines, expansions, unrelated commands and arbitrary MCP names do not
trigger these specialised checks. The original call still goes through tool
tracking and enforcement.

## Hook Details

### SessionStart

Fires once at the beginning of every conversation. Responsible for:

1. **Initializing the aide binary**\
   Downloads if missing, starts MCP server
2. **Injecting memories**\
   Global memories (`scope:global`), project memories (`project:<name>`), recent session summaries
3. **Injecting decisions**\
   All current project decisions
4. **Setting initial state**\
   Mode, session ID, agent tracking
5. **MCP sync**\
   Synchronize server configurations across assistants (opt-in with `AIDE_MCP_SYNC=1`; disabled by default)

### UserPromptSubmit

Fires on every user message. The skill matcher scans the message against all known skill triggers:

1. Exact match check
2. Fuzzy match using Levenshtein distance (typo tolerance)
3. If matched, the skill's markdown content is injected into context

### PreToolUse

Fires before every tool execution. Handles:

- **Tool tracking**\
  Records which tools are used per session
- **Write guard**\
  Advises using a targeted edit when a write would replace an existing file.
- **Tool enforcement**\
  In swarm mode, restricts read-only agents from using write tools

### PostToolUse

Fires after every tool execution. Handles:

- **Tool stats and partial memories**\
  Updates session/agent tool counts and stores partial memories for checkpoints and summaries
- **Comment checker**\
  Detects excessive AI-generated comments in code output

### SubagentStart / SubagentStop

When the harness reports subagent events, AIDE can perform these tasks.

- Track active agent count
- Inject memories and decisions into new agents
- Clean up agent state on completion

### Stop

When the harness tries to stop, the [Autopilot](../modes/autopilot.md) hook can return a request to continue. The agent receives a summary of unfinished tasks or a checklist asking it to verify the work and run applicable tests. The harness decides how to handle the request.

The hook skips a repeated stop when the harness signals that a stop hook is already active. Session summaries and cleanup run through separate handlers.

### PreCompact

Before the harness summarises the conversation, AIDE can preserve context for the next turn. The available events depend on the adapter.

## Quality Guards

Three quality controls run via hooks:

### Write Guard (PreToolUse)

Prevents the `Write` tool from overwriting existing files. This forces the AI to use `Edit` instead, reducing accidental file clobbers.

- Only blocks when the target file already exists
- New files are allowed through
- Provides a clear error message directing to use `Edit`

### Comment Checker (PostToolUse)

Detects excessive AI-generated comments in code output. AI assistants tend to add verbose explanatory comments that clutter code. The checker flags this pattern.

### Tool Enforcement (PreToolUse)

In swarm mode, agent roles determine tool access:

| Role       | Tool Access |
| ---------- | ----------- |
| Architect  | Read-only   |
| Explorer   | Read-only   |
| Researcher | Read-only   |
| Executor   | Full access |

This prevents read-only agents from accidentally modifying the codebase.

## Platform Implementation

### Claude Code

The Claude plugin manifest registers command hooks. Claude Code delivers event payloads as JSON on stdin to AIDE’s hook scripts.

### Google Antigravity

Hooks ship directly inside AIDE's native Antigravity plugin (`hooks.json` at the plugin root) or are written to `~/.gemini/config/hooks.json` (and `.agents/hooks.json` with `--project`) by `aide-plugin install --platform antigravity`. Because Antigravity executes hooks synchronously and validates stdout against strict per-event `protojson` schemas, AIDE dispatches one batched in-process command per lifecycle event (`aide-plugin hook --platform antigravity <event>`):

- `SessionStart` initializes `.aide/`, syncs `~/.gemini/config/mcp_config.json`, runs bounded transcript usage catch-up, and emits welcome memories and decisions via `injectSteps`.
- `PreInvocation` matches skills and refreshes Loom context on `invocationNum === 0` (`lastUserInput`), and detects mid-session compaction when `initialNumSteps` drops so the context-window epoch resets and the resume checkpoint is re-injected.
- `PreToolUse` normalizes Antigravity's PascalCase tool arguments (`read_file`, `write_file`, `edit_file`, `run_command`, `grep_search`, `find_by_name`, `invoke_subagent`), enforces role denials (`decision: "deny"`), primes child subagents on `invoke_subagent` via argument `overwrite`, and queues non-blocking advisories (`write-guard`, `context-guard`, `search-enrichment`, `dependency-advisory`).
- `PostToolUse` records both successful and failed tool invocations (Antigravity passes top-level `error` on failure), updates tool stats and partial-memory state, and queues `comment-checker` warnings. Raw tool output is omitted from `PostToolUse` stdin, so `context-pruning` is inactive.
- `PostInvocation` drains queued `PreToolUse` and `PostToolUse` advisories immediately after each tool batch via `injectSteps`.
- `Stop` handles Autopilot continuation (`decision: "continue"`, guarded by `continuationActive`), scans `PLANNER_RESPONSE` token usage from `transcript.jsonl`, stores session summaries, cleans transient state, and runs `aide reflect`. Antigravity exposes no separate process-exit `SessionEnd` event.

### OpenCode

Hooks are implemented through the plugin system. OpenCode's session events are mapped to the same core hook functions, with some differences:

- No native status line support
- Subagent tracking is observational (no spawn control)
- V1 re-prompts after `session.idle` when persistence requires more work. V2 can queue synthetic input during `session.experimental.idle` to continue the active execution.

### Codex CLI

The promoted Codex plugin registers handlers in its own `hooks/hooks.json`.
Standalone installs use `~/.codex/hooks.json` or project settings. Both use
the AIDE CLI to adapt Codex events to the core hooks. Review sources and trust
in `/hooks` and keep one provider per handler.

- `SubagentStart` initializes the child's context window and supplies aide's subagent context.
- `PreCompact` suspends context comparisons; `PostCompact` establishes the completed reset. These hooks use the actor identity supplied by the host.
- Cleanup currently runs in the `Stop` hook. Codex also exposes `SubagentStop` and `SessionEnd`, which aide does not currently register in its generated Codex configuration.
- Upgrade via the active provider, restart Codex and review changed commands. See [Codex setup](../getting-started/codex.md).
- Hooks run inside Codex's sandbox, which denies socket `connect()` by default. When a daemon socket exists but is unreachable, aide fails fast with a sandbox-denial error instead of stalling into the hook timeout; hooks that need the daemon (e.g. tool-call observation) are silently skipped. To enable them, allow sandbox network access. See [Sandboxed Shells and the aide Daemon](../getting-started/codex.md#sandboxed-shells-and-the-aide-daemon)
