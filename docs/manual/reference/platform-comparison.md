# Platform Comparison

Your agent can use the same project memory, decisions, code index and static analysis across harnesses. The main differences are how the harness delivers instructions, starts workers and handles the end of a turn.

## Feature Matrix

| Feature | Claude Code | Codex CLI | OpenCode |
| --- | --- | --- | --- |
| Skill guidance | Prompt hook | Prompt hook and native skill mentions | System instructions and slash commands |
| Autopilot | Stop hook | Stop hook | Continuation on idle |
| Subagent tracking | Start and stop hooks | Start hook, with cleanup at turn end | Session events |
| Context compaction | Pre-compaction hook | Before and after compaction | Plugin events |
| Installation | [Plugin marketplace](../getting-started/claude-code.md) | [Plugin and hooks](../getting-started/codex.md) | [Plugin package](../getting-started/opencode.md) |

## Swarm Mode

The harness or an external orchestrator starts the workers. AIDE lets them share tasks, decisions and messages. A lifecycle hook tells AIDE that a worker has started or stopped. It does not launch the worker.

## Persistence (Autopilot Mode)

When the harness tries to stop, AIDE can ask the agent to finish outstanding tasks. Claude Code and Codex receive the request through a stop hook. OpenCode receives it when the session goes idle. See [Autopilot](../modes/autopilot.md) for the release conditions.

## Subagent Lifecycle

Claude Code supplies start and stop events. The Codex integration initialises child context on `SubagentStart` and handles cleanup through `Stop`. OpenCode tracks sessions through its plugin. See [Hooks](hooks.md) for the event mappings.

## Status Line / HUD

Use `aide status` to inspect the current project from a terminal. In Claude Code you can also configure the [status line](../features/statusline.md).
