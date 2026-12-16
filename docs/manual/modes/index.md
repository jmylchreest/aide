# Choosing a workflow

For most tasks, ask your agent to make a change and review the result as usual. Leave the mode unset for this default behaviour.

## When to use each workflow

| What you need | What to ask for |
| --- | --- |
| Keep working through a checklist when the assistant tries to stop | [Autopilot](./autopilot.md) uses a stop or idle hook to request another turn. |
| Split independent tasks between agents | [Swarm](./swarm.md) coordinates work through shared tasks and messages. Your harness or an external orchestrator starts the agents. |

A prompt such as `swarm 2` requests two workers from the Swarm skill. Your harness decides whether it can start them. AIDE has no `aide swarm 2` command.

## Check the active mode

A prompt can load skill instructions. To see which mode the runtime hooks actually read, check the global state.

```bash
aide state get mode
```

To clear the mode, run `aide state set mode ""`. This also affects other sessions sharing that state. It leaves running workers and their tasks alone.
