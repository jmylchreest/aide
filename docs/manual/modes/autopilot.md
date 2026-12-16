# Autopilot

Use Autopilot when you have a checklist and want the assistant to keep working through it. For example, ask it to fix the failing tests, rerun the suite and report any remaining failures.

## Activation

Ask for `autopilot fix the failing tests` to load the skill instructions. The persistence hook checks the global `mode` value. You can set it explicitly and check it before starting work.

```bash
aide state set mode autopilot
aide state get mode
```

## How it works

When the harness tries to stop, AIDE checks the task list. If work remains, AIDE asks the harness to continue. A stop hook can block the end of the turn and return instructions to the agent. A harness that reports idle events can instead receive a follow-up prompt.

- If the hook finds incomplete todos, it asks the assistant to continue.
- If it finds a nonempty list of completed todos, it clears the mode.
- If it has no todos to check, it asks the assistant to verify its work.

AIDE allows up to 20 continuation requests per session. At the next check it releases the mode. If the session counter cannot be updated, the hook allows the assistant to stop.

The hook relies on reported task status. Ask for test output or other evidence when you need to verify a result.

## Stop Autopilot

```bash
aide state set mode ""
```

The mode is shared by sessions using the same global state. Each session has its own continuation counter.
