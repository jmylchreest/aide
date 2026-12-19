# Reviewing local sessions

## Recent project activity

Activity → Sessions starts with the latest 500 session events. Follow appends events up to a rolling window of 1,000. Earlier responses can fall outside that window. Open a session to inspect the counts behind each turn. Times are first observed responses. A missing turn identifier leaves a response unlinked.

The Codex collector attaches the rollout turn and cumulative thread counter to each response. OpenCode v2 links the prompt to an assistant message at step start. Its cumulative usage events stay separate from additive steps. The dashboard matches host and event source, deduplicates response IDs within a session and compares the observed sum with the latest compatible host total. A positive remainder may include title generation, other background work or missing events. It stays at session level. An absent, stale or inconsistent total leaves the difference unknown. OpenCode costs reflect host pricing. A zero can mean a local or unpriced model. Codex charges are unavailable here.

The notebook loads recent tool calls and injections by session. It links activity to turns only by matching an explicit turn ID in that session. Older events without this field stay in the session view. V2 records the prompt identity at tool start, so a queued follow-up cannot relabel a pending call. Native post-tool hooks forward a turn ID when the host provides it.

New live readers belong in the small source mapping in web/src/lib/liveSessions.ts. Verify cache and output semantics, response identity, prompt boundaries and snapshot ordering before enabling another source. Claude Code remains available through local reports pending a controlled live check.

## Local reports

Run from the AIDE checkout with Python 3.11 or newer. Select the report in Activity → Sessions. This is a local snapshot. Opening the file does not send it to the AIDE service. The project shown in the report comes from the export, independent of the current project switcher.

```sh
python3 aide-web/session_report.py --project "$PWD" --limit 5 > ~/aide-sessions.json
```

The limit applies per host. The exporter looks at the default home directories on Linux, matches the checkout path and excludes known subagent sessions. It uses local file formats observed during development. Different versions, linked checkouts, relocated stores, remote sessions and older logs can be missing. Report coverage describes the records recovered, not completeness across all hosts.

By default, the report includes tool names and counts. Prompts, arguments, tool outputs and replies are omitted. Counts and timestamps can still reveal activity. The optional `--include-text` flag writes **unredacted** user and assistant text and tool input previews, including commands. Use a private destination, keep reports outside version control and delete them when done. The reader excludes private reasoning text and raw tool outputs. Replies can still quote sensitive material. It keeps the final available text for a turn, which can omit earlier paragraphs and intermediate assistant updates.

## Reading a turn

Each model request shows its own cache counters and any host-reported cost. A cache read can cover earlier context, including instructions and previous messages. Neither tested transcript maps cached tokens to individual tool results. A reasoning-token count does not identify the effort setting.

Tool sizes measure UTF-8 text captured at the hook or stored in the transcript. The inspector rounds bytes divided by four up to estimate tokens. Enter an optional USD rate per million uncached tokens to price one hypothetical inclusion. Repeated context, truncation, caching and tokenizer differences can change the actual cost. This calculation never contributes to reported totals. The rate stays in the browser.

## Where the numbers come from

- **Codex** uses task boundaries and turn IDs in local rollout JSONL. It sums one usage record per response ID, ignoring duplicate event counters and running totals. Cached input is a subset of input. Recorded cache writes are separated from uncached input. Explicit effort settings come from turn context or configuration updates. Missing effort stays blank. The [Codex app server](https://developers.openai.com/blog/codex-as-a-platform) is worth testing as a stable alternative to reading rollout internals.
- **Claude Code** uses the parent chain in [project transcripts](https://code.claude.com/docs/en/how-claude-code-works). Tool results continue the parent request. The last usage record for each assistant message ID contributes once. Cache creation and reads are separate from ordinary input.
- **OpenCode** reads the SQLite database in a read-only transaction, joining legacy assistant messages by parent and parts by message. In v2 CLI sessions the exporter groups sequential assistant records after each user message until idle or compaction. It cannot reliably attribute overlapping prompts. The live adapter uses explicit prompt IDs. Cache reads and writes are separate. Compaction and synthetic messages retain usage but are excluded from the request histogram. The [session messages API](https://opencode.ai/docs/server/) offers an alternative for running hosts.
- Bar widths show shares of recorded input, cache reads, separate writes and output. Reasoning is never added to output. A missing cache field contributes no separate segment. These totals do not establish cost, savings or the amount of unique text.
- Counts of errors reflect explicit tool errors and nonzero command exits. A grep miss, for example, may have a nonzero exit even when it answers the question. A turn is not graded by this count. A turn can also have incomplete usage while a session is still running.

## Product decisions to test next

Use Sessions for conversations and individual turns. Keep Accounting for project-wide costs in tokens, retrieval overlap, work and context transformations. An event without a reliable turn ID remains visible in Observe. A time match alone should never assign a tool to a user request.

[Langfuse](https://langfuse.com/docs/observability/data-model) groups observations into traces and sessions. [Helicone](https://docs.helicone.ai/getting-started/quick-start) provides a gateway view of model requests. AIDE can use the host's own request IDs, tool results and local context evidence. The next increment should link retries, latency, test outcomes and AIDE context directly to the selected turn with a source and coverage indicator. A proxy alone cannot establish which local edit or test resolved an issue.

Shared tasks describe assignments, ownership and outcomes that can span sessions. They are distinct from private host checklists. Keep project-wide access for unclaimed work. Put agent state under advanced coordination, preserving its direct URL for debugging. Keep messages in one list with producer and recipient visible, then allow filtering by either endpoint. Avoid duplicating a broadcast across two lists.

[VS Code call hierarchy](https://code.visualstudio.com/docs/cpp/cpp-ide) is a useful model for switching between callers and callees. [GitHub code scanning](https://docs.github.com/en/code-security/how-tos/manage-security-alerts/manage-code-scanning-alerts/assess-alerts) shows source-to-sink paths where the analyzer provides them. Preserve that distinction. A call graph is not proof of data flow. AIDE findings currently lead to the source and file symbols. An exact code link checks name, file and line before presenting a graph. A missing graph can mean the index does not cover that definition.

## Tests

```sh
python3 -B -m unittest discover -s aide-web -p test_session_report.py
go test ./aide-web/...
cd aide-web/web
bun run check
bunx vitest run
bun run build
```

## Long conversations

The notebook shows 24 entries per page and keeps the original entry numbers when filtering. Search matches words across available prompts, answers, model names, record kinds and tool names. Text omitted during export is unavailable for search.

Enter a number in the jump field and press Enter to open that entry. The histogram opens the first turn in the chosen interval. Both actions clear the search. The histogram and usage totals cover the entire loaded conversation, including pages outside the current view. Background records appear in the index and stay out of the turn histogram.

Pause the live feed and use **Load older events** to extend the project history. Each request reads up to 500 session events, including the previous boundary timestamp. The dashboard deduplicates overlapping event IDs. If the whole page repeats at one timestamp, it reports that boundary instead of skipping records. **Back to recent events** returns to the rolling window. Tool and injection details have a separate recent-event window.

The displayed range counts loaded entries. It cannot establish how many older responses the host still retains. Live selection follows a turn ID when available, so earlier arrivals can renumber entries without replacing the selected turn.
