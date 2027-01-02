# Platform Comparison

Your agent can use the same project memory, decisions, code index and static analysis across harnesses. The main differences are how the harness delivers instructions, starts workers and handles the end of a turn.

## Feature Matrix

| Feature | Claude Code | Google Antigravity | Codex CLI | OpenCode | Pi |
| --- | --- | --- | --- | --- | --- |
| Skill guidance | Prompt hook | `PreInvocation` hook and native plugin skills | Prompt hook and native skill mentions | System instructions and slash commands | Prompt matching and `/skill:name` |
| Autopilot | Stop hook | Stop hook (`decision: "continue"`) | Stop hook | Continuation on idle | `agent_before_settle` |
| Subagent tracking | Start and stop hooks | `PreToolUse` `invoke_subagent` prompt priming | Start hook, with cleanup at turn end | Session events | Independent sessions only |
| Context compaction | Pre-compaction hook | Continuous partials + `PreInvocation` `initialNumSteps` reset | Before and after compaction | Plugin events | Snapshot and checkpoint restore |
| Installation | [Plugin marketplace](../getting-started/claude-code.md) | [Native plugin or CLI installer](../getting-started/antigravity.md) | [Plugin and hooks](../getting-started/codex.md) | [Plugin package](../getting-started/opencode.md) | [Pi package](../getting-started/pi.md) |

## Swarm Mode

The harness or an external orchestrator starts the workers. AIDE lets them share tasks, decisions and messages. A lifecycle hook tells AIDE that a worker has started or stopped. It does not launch the worker.

## Persistence (Autopilot Mode)

When the harness tries to stop, AIDE can ask the agent to finish outstanding tasks. Claude Code, Codex and Google Antigravity receive the request through a stop hook (Antigravity uses `decision: "continue"`). OpenCode receives it when the session goes idle. Pi receives it before the run settles. See [Autopilot](../modes/autopilot.md) for the release conditions.

## Subagent Lifecycle

Claude Code supplies start and stop events. The Codex integration initialises child context on `SubagentStart` and handles cleanup through `Stop`. Google Antigravity exposes no subagent lifecycle hooks, so AIDE primes spawned subagents by prepending context on `invoke_subagent` in `PreToolUse`. OpenCode tracks sessions through its plugin. See [Hooks](hooks.md) for the event mappings.

## Status

Use `aide status` or the web dashboard to inspect the current project from a terminal or browser. The terminal status line (HUD) has been retired.
