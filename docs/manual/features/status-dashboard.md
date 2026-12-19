# Status Dashboard

`aide status` shows a comprehensive view of AIDE's internal state.

## Usage

```bash
aide status          # Full dashboard
aide status --json   # Machine-readable JSON
```

## Output

The dashboard includes:

- **Version and project info**\
  aide version, project root, current mode
- **Server**\
  whether MCP/gRPC server is running, uptime
- **File watcher**\
  watched paths, directory count, debounce delay, pending files
- **Code index**\
  files, symbols, and references indexed
- **Findings analysers**\
  per-analyser status, last run time, finding counts by severity
- **MCP tools**\
  all tools with per-tool execution counts
- **Stores**\
  paths and sizes of all data files
- **Environment**\
  active `AIDE_*` environment variables

## Status Line (Claude Code)

AIDE can display session info in Claude Code's status line, showing mode, duration, task counts, and token usage.

Add to `.claude/settings.json`:

```json
{
  "statusLine": {
    "type": "command",
    "command": "bun ~/.claude/bin/aide-hud.ts"
  }
}
```

Example output:

```
[aide(0.0.40)] mode:idle | 12m | tasks:done(6) wip(0) todo(0) | 5h:115K ~<1m
```

Shows: version, current mode, session duration, task status, 5-hour token usage, and estimated time to rate limit.

## AIDE Dashboard

Run `aide dashboard` from your project directory. AIDE downloads the dashboard if needed and opens it in your browser. The equivalent command with both defaults shown is `aide dashboard --port 8080 --open`. Change the port if 8080 is busy, or use `--open=false` to skip opening a browser.

Choose a project and open **Status** to check its daemon and code index. Use **Decisions** to review project rules and **Findings** to inspect analysis results. See the [dashboard commands](../reference/cli.md#dashboard) for startup and upgrade options.

### Choose a checkout

Open **Projects** and look for the worktree under its repository. Check the branch and path when two rows have the same project name. Open the checkout you want, then use **Symbols**, **Findings** or **Survey**. The symbol graph shows callers and callees. A shared daemon can serve several checkouts, each with its own analysis results.

If a worktree is missing, use **Show unindexed worktrees**. A checkout needs its own index before you can compare results. Background housekeeping repairs stale search entries and schedules low-priority survey refreshes. Different branches and edits can still produce different counts.

### Follow a turn

1. Open **Activity → Sessions** and choose a session. The bar separates cache reads, uncached input, cache writes and output.
2. Use the activity chart, search or the turn number to find a request. The notebook shows 24 entries per page. Pause live updates to load older events.
3. Select a turn to inspect model requests. One user message can produce several requests. Each row shows the model’s usage and any reported price. The reasoning count and the effort setting describe different things.
4. Check **Tools and injections** for linked activity. If the host omitted a turn ID, switch to recent session events. A nearby timestamp alone cannot identify the originating turn.

For prompts, responses and tool arguments, see [local session reports](../reference/model-usage.md#local-session-reports). [Watch a revenue investigation in Codex and OpenCode](https://jmylchreest.github.io/aide/demos/#turns).

### Token evidence

Open **Activity → Accounting** for a project. Session and date filters apply to the report.

**Overview** shows aide's contribution alongside recorded model usage:

- Output reductions compare measured text before and after processing. Proposed
  rewrites remain separate because the host may ignore them.
- Potential retrieval reductions compare recorded retrieval text with verified
  full-file references, counting each file version once per context window.
  Added text remains visible, and incomplete windows do not receive a savings
  estimate.
- Aide operations and prepared context show work performed and context overhead.
- Model counters include input, output, cached and uncached input, cache writes
  and reasoning where the host supplies them. Missing values remain unknown.

Token estimates are labelled. Cache and reasoning counters can be subsets of
input and output; text comparisons can also overlap. The report does not add
these values into a combined savings total or claim a billing reduction.
**Details** holds individual operations and context-window evidence;
**Accounting** explains measurement boundaries and coverage.

Recent events are filtered by session and date in the daemon before the result
limit is applied. A failed load shows unknown event coverage with a retry action;
it is not displayed as an empty history. Upgrade and restart both the daemon and
dashboard together so date-filtered queries use compatible versions.

### Context and subagents

Context windows are scoped by host, session and actor. Explicit subagent-start
hooks in Claude Code and Codex initialize the child's own window. Replayed starts
preserve existing state, including a pending compaction or newer reset. This
requires a CLI and daemon that support atomic state initialization; older or
unavailable components leave the child's context unknown.

Codex installations also need refreshed hook registration. In a development
checkout, rerun `./aide-dev-toggle.sh dev`; for an installed release, rerun
`aide-plugin install --platform codex`. Restart the host and daemon after the
upgrade. A rebuild alone does not add missing lifecycle hooks. Existing child
actors without a recorded start remain unknown; test with a newly started actor.

Compaction hooks use the reported actor identity. OpenCode uses each session's
identity, including child sessions, through creation and compaction. When a host
does not supply the necessary lifecycle or identity evidence, the report retains
that uncertainty. A provider cache expiry alone does not reset context evidence.

Historical observations are not reassigned after an upgrade. An unknown context
can prevent comparisons in otherwise matching windows: event receipt time alone
cannot prove which window produced a delayed result. These coverage limits do
not establish that aide saved nothing; they mean a reduction is not established
by the available records.
