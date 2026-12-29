# CLI Reference

Full command reference for the `aide` binary.

## Daemon diagnostics

Run these commands from the project whose running daemon you want to inspect.

```bash
aide diagnostics start --for 15m
aide diagnostics status
aide diagnostics snapshot
aide diagnostics stop
```

Starting arms the Go flight recorder and prints the daemon PID and pprof URL. The default bind address is `127.0.0.1:0`, which lets the OS choose a free port. Use `--addr 127.0.0.1:6070` to request a particular port. A failed bind leaves diagnostics disarmed. Repeating start reports the existing session and its original expiry.

While armed, a unary application RPC, a streaming code-index request, or a recognized MCP tool call still running after 1.5 seconds triggers a trace snapshot. Long-lived subscription streams are exempt. A cooldown limits automatic snapshots to one per minute. Use `snapshot` to save the recent execution timeline manually. Inspect a snapshot with `go tool trace <file>`. The daemon retains the latest four captures under `.aide/_logs/diagnostics/`, with a 32 MiB limit per file. Review traces locally before sharing them.

Stopping the session or reaching its expiry closes the listener and disarms the recorder. For startup profiling, set `diagnostics.auto_arm=true` in AIDE config or `AIDE_DIAGNOSTICS_AUTO_ARM=1` in the daemon environment. Set a preferred loopback address with `diagnostics.addr` or `AIDE_DIAGNOSTICS_ADDR`. Environment values take precedence over the file, and an explicit start address overrides both.

Remove the retired `pprof.enable`, `pprof.addr`, `AIDE_PPROF_ENABLE`, and `AIDE_PPROF_ADDR` settings. Opt in to auto-arm if each daemon launch should enable both flight recording and pprof.

## Memory

```bash
aide memory add --category=learning --tags=testing "Prefers vitest"
aide memory search "authentication"
aide memory search "authentication" --compact
aide memory get <id>
aide memory list --category=learning
aide memory delete <id>
aide memory reindex                      # Rebuild search index
aide memory export --format=markdown     # Export to markdown
```

| Command          | Description                               |
| ---------------- | ----------------------------------------- |
| `memory add`     | Store a new memory with category and tags |
| `memory search`  | Full-text search across memories          |
| `memory list`    | List memories, optionally by category     |
| `memory get`     | Read a project memory by exact ID         |
| `memory delete`  | Delete a memory by ID                     |
| `memory reindex` | Rebuild the Bleve search index            |
| `memory export`  | Export memories to markdown               |

Use `--compact` with `memory list` or `memory search` for dated previews and IDs. Add `--format=json` for structured output. Project memories are observations. Consult effective decisions for governing rules.


Use `aide memory --layer=personal add CONTENT` to write a user-owned fact or observation. It accepts `--category=TYPE`, `--tags=a,b`, and `--personal-store=ID`. Read it back with `aide memory --layer=personal list --format=json`. See [Loom personal memories](../features/loom.md#write-personal-memories).

## Decisions

```bash
aide decision set auth-strategy "JWT with refresh tokens" --rationale="Stateless"
aide decision get auth-strategy
aide decision search "token expiry" --limit=5
aide decision list --compact --effective
aide decision get auth-strategy --effective
aide decision list
aide decision list --origin=all
aide decision history auth-strategy
aide decision delete auth-strategy
```

| Command            | Description                                        |
| ------------------ | -------------------------------------------------- |
| `decision set`     | Record a decision for a topic (appends to history) |
| `decision get`     | Get the current (latest) decision                  |
| `decision search`  | Rank effective topics by keyword or path (default 8, maximum 50). Use `decision list` with `--layer` to restrict discovery to one layer. |
| `decision list`    | List this store's decision topics (`--origin` to widen) |
| `decision history` | Show full history for a topic                      |
| `decision delete`  | Delete a decision topic                            |
| `decision adopt`   | Promote a subscribed peer's decision into this store (see Sync & Subscriptions) |

Use `decision list --compact --effective` to browse the governing topics or `decision search QUERY` to find likely matches. A preview can omit qualifications. Expand a topic with `decision get TOPIC --effective` to see its rationale, supporting details and any competing sources. These commands support `--format=json`. Discovery uses cached peer snapshots.

Use `aide decision --layer=personal set TOPIC DECISION` to write a standing personal instruction, or `aide decision --layer=personal import FILE` to import an exact decision revision. Pass `--personal-store=ID` to select a named destination. Personal `get` and `list` also accept `--personal-store=ID` and `--project=NAME` for explicit project-tag matches. See [Loom personal stores and decisions](../features/loom.md#personal-stores-and-decisions).

`decision set` accepts optional `--context=JSON` with `applicability` and `supersedes`.
Applicability can be freeform text or a structured `project`/`context` object, including
repository-relative `paths` guidance. New decisions default to no restriction and no
label. Omit the flag on edits to preserve existing metadata; `--context='{}'` clears
both fields. See [Optional applicability](/docs/features/decisions#optional-applicability)
for examples and selector semantics.

`decision list` shows this store's own decisions by default. Pass `--origin`
to also list rules that are in force here but stored elsewhere in the estate:

| Value    | Shows additionally                            |
| -------- | --------------------------------------------- |
| `parent` | Ancestors on the anchor chain                 |
| `peer`   | Subscribed peers                              |
| `all`    | Both                                          |

These are additive and never shadow local decisions. A topic decided nearer
always wins (local > parent > peer), matching what `session init` injects. An
`ORIGIN` column appears when a non-local row is present. Inherited entries are
read-only from here; use `decision adopt` to copy one into this store.

## Tasks

```bash
aide task create "Implement user model" --description="Create User struct"
# Set id to the task ID printed by create.
token=$(aide task claim "$id" --agent=executor-1 --token-only) || exit 1
AIDE_CLAIM_TOKEN="$token" aide task complete "$id" --result="Done"
unset token
aide task list --status=pending
aide task delete "$id"
```

| Command         | Description                           |
| --------------- | ------------------------------------- |
| `task create`   | Create a new task (starts as pending) |
| `task release`  | Bind a pending task to a verified checkout |
| `task claim`    | Atomically claim a task for an agent  |
| `task complete` | Mark a task as done with a result     |
| `task list`     | List tasks, optionally by status      |
| `task delete`   | Delete a task                         |

### Completion and retries

Every successful claim returns a private, single-use token. Keep it with
the claiming worker, separate from messages, task evidence and shared logs.
Use `--token-only` to capture it in a script. Supply `AIDE_CLAIM_TOKEN`
for the completion command or pass `--claim-token=TOKEN`. A task ID or an
agent name alone cannot complete a claim. Pending standalone tasks still
support direct completion. Claim each swarm task first.

A repeated completion returns an error, including a retry with the same
result. After a timeout, read the task with `aide task list --json` and
compare the saved result. The first completion time and result are final.

Pause dispatch and finish in-flight claims before upgrading. Stop old workers,
including CLI processes that can open the store directly. Upgrade the daemon,
board publishers and workers together, then restart the daemon and reconnect
MCP sessions. Resume dispatch after checking the board.

Across gRPC, an old worker gets an upgrade error before a new daemon records
a claim. A new worker encountering a legacy daemon receives a restart request
and leaves the task untouched. The worker never retries via the legacy claim
or completion methods. The same precautions apply before a downgrade.

Board reads omit the token. If a worker loses it or a claim predates
tokens, stop the worker, reconcile its effects with the coordinator and
create a replacement task for any remaining work.

### Verified dependent tasks

Use a shared parent session for the board and task. Upgrade the daemon and
all publishers together. A board opts in with its first pending attempt.
Ordinary tasks remain independently claimable until a successful release.
Queue the dependent with its worker only after release succeeds.

1. Read `swarm:integration:SESSION`. Pick a unique attempt ID. Use session
   and attempt IDs without colons. Capture the full commit of the local
   target branch before testing.
2. Write `pending` with the current attempt as `previous`. Omit `previous`
   for the first attempt. AIDE checks the predecessor, retires the old
   check and records the attempt in one transaction. A new batch can
   supply an updated `workers` array at this point.
3. Run the full gate on the captured revision. Publish one terminal status
   with the same attempt, target and revision. Use `passed` or `failed`
   for completed checks, `cancelled` for explicit cancellation and
   `incomplete` for missing results. The runner determines cancellation
   from job state independently of the numeric exit. On authorized resume,
   confirm cleanup and run a fresh attempt.
4. Read `swarm:verification:SESSION:ATTEMPT` for the retained record.
   A stale write returns an error. Read the current board before retrying.

For example, start a retry of V1 on the local integration branch.

```bash
rev=$(git rev-parse refs/heads/integration)
aide state set swarm:integration:run1 \
  "{\"target\":\"integration\",\"revision\":\"$rev\",\"attempt\":\"V2\",\"previous\":\"V1\",\"status\":\"pending\"}"
```

After the complete gate passes on that revision, publish the result and
release the pending task created with `--parent-session=run1`. Set `task`
to its ID and `worker` to the absolute path of a clean checkout at that commit.

```bash
aide state set swarm:integration:run1 \
  "{\"target\":\"integration\",\"revision\":\"$rev\",\"attempt\":\"V2\",\"status\":\"passed\"}"
aide task release "$task" --parent-session=run1 --attempt=V2 --revision="$rev" --worktree="$worker"
```

Pass those exact values to the worker. Start work only after a successful claim.

```bash
token=$(aide task claim "$task" --agent=C --parent-session=run1 --attempt=V2 --revision="$rev" --worktree="$worker" --token-only) || exit 1
# After the worker completes the assigned stage
AIDE_CLAIM_TOKEN="$token" aide task complete "$task" --result="Design reviewed"
unset token
```

Both operations check the current pass, repository identity, clean worker checkout, HEAD
and target branch. A stale claim leaves the task pending. Verify the new
revision, refresh the checkout and release again. Keep the checkout isolated
during work. Git refs can change after the handoff.

## Messages

```bash
aide message send "User model ready" --from=executor-1
aide message send "Can you review?" --from=executor-2 --to=executor-1
aide message list --agent=executor-1
aide message ack <id> --agent=executor-1
```

| Command        | Description                            |
| -------------- | -------------------------------------- |
| `message send` | Send a message (broadcast or directed) |
| `message list` | List messages for an agent             |
| `message ack`  | Acknowledge a message as read          |

## State

```bash
aide state set mode autopilot
aide state set stage review --agent=worker-1
aide state init-bounded pending '{}' --agent=usage-queue --max-agent-entries=32 --json
aide state get stage --agent=worker-1
aide state list
aide state clear --agent=worker-1
```

| Command       | Description                             |
| ------------- | --------------------------------------- |
| `state set`   | Set a state value (global or per-agent) |
| `state increment` | Atomically increment a nonnegative counter; absent state starts at 1 |
| `state init-bounded` | Create absent state atomically within a per-agent entry limit |
| `state get`   | Get a state value                       |
| `state list`  | List all state entries                  |
| `state clear` | Clear agent state or use `--all` to clear mutable state. Verification history survives both operations. |

`state increment KEY [--agent=ID] [--json]` returns the persisted value from
one transaction. Invalid or overflowing counters produce an error without
changing the stored value. An older daemon that lacks this operation must be
restarted after upgrading; the client never falls back to separate reads and writes.

`state init-bounded` requires `--agent` and `--max-agent-entries` (1 to 4096).
An existing key in that namespace is returned unchanged, even at capacity;
creating another key at capacity fails. The lookup, count, and insertion share
one transaction. Older daemons reject this operation without falling back to
an unbounded write.

## Code

```bash
aide code index                          # Index codebase (incremental)
aide code search "getUser"               # Search symbols
aide code symbols src/auth.ts            # List file symbols
aide code references getUserById         # Find call sites
aide code read-check src/auth.ts --json  # Check if file is indexed and fresh
aide code stats                          # Index statistics
aide code clear                          # Clear index
```

| Command           | Description                                        |
| ----------------- | -------------------------------------------------- |
| `code index`      | Index the codebase using tree-sitter (incremental) |
| `code search`     | Search symbol definitions                          |
| `code symbols`    | List all symbols in a specific file                |
| `code references` | Find all call sites of a symbol                    |
| `code read-check` | Check if a file is indexed and unchanged           |
| `code stats`      | Show index statistics                              |
| `code clear`      | Clear the code index                               |

## Findings

```bash
aide findings run                         # Run all analysers
aide findings run --analyser=complexity   # Run specific analyser
aide findings search "high complexity"    # Search findings
aide findings list --severity=critical    # List by severity
aide findings list --file=src/auth        # List by file
aide findings stats                       # Health overview
aide findings accept <id1> <id2>          # Accept specific findings
aide findings accept --analyzer=clones    # Accept all clone findings
aide findings accept --all                # Accept all findings
aide findings clear                       # Clear all findings
```

| Command           | Description                                  |
| ----------------- | -------------------------------------------- |
| `findings run`    | Run analysers (all or specific)              |
| `findings search` | Full-text search across findings             |
| `findings list`   | List findings by severity, file, or analyser |
| `findings stats`  | Codebase health overview                     |
| `findings accept` | Accept (dismiss) findings by ID or filter    |
| `findings clear`  | Clear all findings                           |

:::note
Both `--analyser=` and `--analyzer=` spellings are accepted on all findings commands.
:::

## Survey

```bash
aide survey run                          # Run all 3 analyzers
aide survey run --analyzer=topology      # Run specific analyzer
aide survey search "auth"               # Search survey entries
aide survey list --kind=module           # List by entry kind
aide survey list --kind=tech_stack       # Detected technologies
aide survey list --kind=entrypoint       # Entry points
aide survey list --kind=churn            # High-change files
aide survey stats                        # Overview by analyzer and kind
aide survey graph getUserById            # Call graph (callers + callees)
aide survey graph --symbol=main \
    --direction=callers --max-depth=3    # Callers only, deeper traversal
aide survey clear                        # Clear all survey data
aide survey clear --analyzer=churn       # Clear specific analyzer
```

| Command         | Description                                          |
| --------------- | ---------------------------------------------------- |
| `survey run`    | Run analyzers (topology, entrypoints, churn, or all) |
| `survey search` | Full-text search across survey entries               |
| `survey list`   | List entries by analyzer, kind, or file              |
| `survey stats`  | Aggregate counts by analyzer and kind                |
| `survey graph`  | Build call graph for a symbol (callers/callees/both) |
| `survey clear`  | Clear survey data (all or by analyzer)               |

## Grammar

```bash
aide grammar list                        # List all grammars (built-in + available + installed)
aide grammar list --installed            # Only installed grammars
aide grammar install ruby                # Install a specific grammar
aide grammar install --all               # Install all available grammars
aide grammar install                     # Install from lock file
aide grammar remove ruby                 # Remove a downloaded grammar
aide grammar remove --all                # Remove all downloaded grammars
aide grammar scan                        # Detect languages in current project
aide grammar scan --json                 # JSON output
```

| Command           | Description                                    |
| ----------------- | ---------------------------------------------- |
| `grammar list`    | List grammars (built-in, available, installed) |
| `grammar install` | Download and install dynamic grammars          |
| `grammar remove`  | Remove downloaded grammars                     |
| `grammar scan`    | Scan project for languages used                |

## Share

Use [decision sharing with Lefthook](../features/decisions.md#sharing-via-git) to automate this workflow.

```bash
aide share show --json                   # Inspect the sharing policy and counts
aide share export                        # Export according to project policy
aide share export --decisions            # Export project decisions only
aide share import --decisions --dry-run  # Preview incoming revisions
aide share import                        # Import according to project policy
```

The default directory is `.aide/shared/`. Decisions are enabled by default. Memory sharing is opt-in. Set `share.auto_import` to `true` in `.aide/config/aide.json` to import at session start.

## Sync & Subscriptions

```bash
aide sync                                # Fetch all subscribed peer context
aide sync platform-team                  # Fetch one subscription
aide sync --timeout=2m                   # Per-subscription deadline (default 60s)
aide decision adopt api-style --from=platform-team  # Promote a peer decision locally
```

A failing subscription is reported and skipped, the rest still sync, and
the command exits non-zero if any failed. CI can use it as a red light.

Subscriptions name peer context sources in `.aide/config/aide.json`:

```json
{ "subscriptions": [
    { "name": "platform-team", "url": "git@host:platform/context.git", "branch": "main" },
    { "name": "proto-repo",    "path": "../protos" }
] }
```

`aide sync` fetches git subscriptions into `.aide/cache/remotes/<name>/`
(local `path` subscriptions are read in place). Peer records form a
**read-only layer**: their decisions appear in session context labeled
`from peer <name>`, at the lowest precedence (local > ancestors > peers),
and are **never re-exported**. You only publish records you authored or
explicitly adopted. Only decisions cross project boundaries; memories and
state never do. `aide decision adopt TOPIC [--from=PEER]` is the promotion
verb: it copies the peer's current decision into the local store as a new
local decision stamped with adoption provenance. Adopt reads only the
local cache (never the network), and `--from` is required when more than
one peer publishes the topic. Session init refreshes any subscription
cache older than 1 hour, under a single 5-second deadline shared across
subscriptions, silently serving the stale cache when offline; session-end
publishing gets 10 seconds.

A subscription with `"publish": true` is two-way: `aide sync` also writes
this project's own decisions into it. It fetches, resets to the remote head,
applies records, commits and pushes, retrying on a push race. Write-once record
files named by identity make concurrent publishers safe: colliding paths
are structurally impossible, so no merge machinery is needed. Publishing
respects the `share.decisions.export_filter` policy and never includes
memories. An empty repository works as a starting point. The first
publish bootstraps it.

No external scheduler is needed in either direction: the session
lifecycle is the clock. Session **start** refreshes stale subscription
caches (reads); session **end** publishes publish-enabled subscriptions
(writes). Decisions are only ever made inside sessions, so the session
ending is the publish event. Both are bounded and offline-silent; an
unreachable remote never blocks startup or teardown, and unpublished
records simply ship at the next session end. `aide sync` remains the
manual lever for forcing either side immediately.

## Global Flags

```bash
aide --store parent decision set api-style "REST"   # write into the nearest containing project
aide --store top decision set go-version "1.26"     # write into the estate root
aide --project-root /path/to/proj memory list       # run against any store
```

`--store` re-targets the whole invocation onto another member of this
project's anchor chain: `parent` (nearest container), `top` (outermost
ancestor), or an explicit chain-member path. Hard errors, never silent
fallback: the estate root has no parent, non-chain paths are rejected
(unrelated stores are `--project-root`'s job), and the target must already
have a `.aide` store. A write never bootstraps another project's store.

## Decision Cascade

Sessions in a project with ancestors (see `aide anchor`) inherit ancestor
decisions into their injected context, nearest-wins: a topic decided
locally shadows every ancestor version. Inherited entries are labeled
`inherited from parent <name>` with an override hint. Reads go through the
ancestor's daemon socket when live, else a short read-only open, never a
writable open of another project's store. CLI/MCP `decision get` remains
store-local (placement is physical); the cascade is a context-injection
feature. Subscribed peers layer in below ancestors (see Sync &
Subscriptions). Disable both with `AIDE_CASCADE_DISABLED=1`.

## Anchor

```bash
aide anchor                              # Resolved root, provenance, parent scopes
aide anchor --json                       # Full machine-readable payload
aide anchor --cwd=/path/to/dir           # Probe from another directory
```

A read-only resolution probe: prints the project root aide would use, which
marker decided it (`.git` directory/worktree/submodule, `.aide`, env
override), the project identity, and the anchor chain, including the project itself
plus VCS-evidenced parent scopes (a submodule's superproject, ancestor
repositories that contain it). It never creates `.aide/` and exits 0 even
when no marker is found, so it is safe to run anywhere. Use it as a "what would
happen?" command for worktree, submodule, and nested-repo layouts.

The `--json` payload is the contract consumed by the hook layer (persisted
per session under `~/.aide/anchors/` and `.aide/state/anchor.json`).

## Token (Experimental)

```bash
aide token stats                         # Observed text and paired output changes
aide token stats --details               # Context windows and historical breakdowns
aide token stats --json                  # JSON output
aide token summary                       # Recent token events
aide token summary --limit=20            # Last 20 events
aide token summary --details             # Retrieval status and evidence limits
aide token stats --session=ID --since=24h # Selected session and period
aide token cleanup                       # Remove events older than 90 days (cleanup.token_max_age)
aide token cleanup --max-age=168h        # Custom retention
```

| Command         | Description                                   |
| --------------- | --------------------------------------------- |
| `token stats`   | Show text accounting and evidence coverage    |
| `token summary` | List recent token events                      |
| `token cleanup` | Remove old token events (default 90 days)     |

Token tracking is experimental. New observations record supported UTF-8 text bytes at a host-hook or MCP-server boundary, with token estimates computed centrally using `utf8-bytes/3-v1`. Opaque media and provider framing are excluded. Generated argument text covers edit/write content fields, not all tool arguments. Host and server observations can overlap and must not be summed; neither alone confirms final delivery to the model.

`stats --json` adds a versioned `accounting` object with `by_stage`, `arguments`, `legacy_events`, `missing_payload`, `missing_identity`, and `estimator`. Missing payload is unknown, distinct from a known empty result. Coverage counts describe recorded observations, not the unknown number of unseen calls. An absent accounting object means the server does not support this report.

`accounting.transformations` reports paired before/after UTF-8 text, with central token estimates and signed reductions (negative means added text). `rewrite_candidate` is a Claude-compatible replacement proposal; `adapter_change` measures the output changed by aide's OpenCode adapter, including added annotations. Keep these stages separate. Neither proves host acceptance, final model delivery or provider savings. The report includes at most 64 recently recorded context-window/stage groups; `windows_limited` signals omitted groups while stage totals still cover every selected pair. Missing/pending context identity stays unwindowed. Malformed pairs are counted separately. Transform observations are not counted as additional tool calls or result consumption.

Existing JSON fields remain available. `total_saved`, `saved_by_tool` and `by_saving_type` are legacy comparison estimates, not verified savings or inferred avoided calls. `total_read` includes result estimates from shell/search/network tools; `total_written` covers generated argument text where measured, and historical modification estimates. Historical methods remain mixed. These compatibility fields exclude host-reported model usage and avoided-call inference. Conditional retrieval comparisons are separate from the historical savings fields.

Both `stats` and `summary` accept `--session`, `--since` (RFC3339 timestamp or duration such as `24h`) and `--until` (inclusive RFC3339 timestamp). `summary --last=N` remains a deprecated alias for `--limit=N`: its historical implementation limits events, not sessions.

Retrieval evidence appears in `token summary --details`, event JSON attributes, and expandable web Details rows. Recognised aide outline/symbol calls are also observed at the host hook boundary. A surviving `aide/retrieval` MCP metadata receipt binds source hashes to matching returned text; missing or mismatched metadata stays unverified. Native reads and simple `cat`/`sed -n` shell reads are checked against regular project files up to 8 MiB. A full-file match proves matching text was observed; a range match only verifies those lines against a current snapshot, not the undisplayed version. Recognised `rg`/`grep` searches are search observations, not file delivery. Unsupported shell syntax, command continuations without their original command, missing payloads, failures and pending executions do not establish coverage. These events support conditional retrieval comparisons, not inferred avoided calls.

Codex shell hooks may omit the command's execution directory. Relative file targets therefore require an explicit valid `workdir` or `cwd` in the tool input before aide resolves a file baseline. Otherwise `retrieval_reason=unknown_shell_workdir` explains the missing target and source references; measured text bytes and failure/search/pending classification remain available. Absolute file paths remain verifiable. Matching text in the project root alone does not prove a command read that file.

For a recognised simple `rg`/`grep` command, exit code 1 remains a search observation: it is the normal no-selected-matches status, not a retrieval error. Explicit host failures, interrupts and timeouts still take precedence. Other nonzero read/search exits mark failed retrievals. Hook-level `exit_code`, response `exit_code`/`exitCode`, and the existing OpenCode bash hook's `metadata.exit` feed the same validator. Malformed or conflicting statuses cannot certify source coverage. Missing output remains unknown; a measured empty result remains zero bytes. These classifications describe retrieval evidence and do not turn every nonzero shell command into a tool-level friction event. See the [GNU grep exit-status contract](https://www.gnu.org/software/grep/manual/html_node/Exit-Status.html) and [ripgrep's exit-status handling](https://github.com/BurntSushi/ripgrep/blob/master/crates/core/main.rs).

`accounting.retrievals` groups selected host retrieval observations by host, session, actor and context epoch. Each file/SHA-256 baseline counts once per window, and each whole result (including batch formatting and errors) counts once. Matching full-file results contribute their costs; source ranges cannot mint an unproven file-version baseline. Comparisons require a verified aide source receipt and no detected evidence gaps. Unclassified shell text is reported separately and suppresses the comparison. Missing payloads, unresolved targets, changed-but-unverified ranges, identity gaps, malformed evidence and date filters that clip retained window history also suppress it. Estimated-token differences use the same central per-event/per-file estimator as other accounting. Negative differences preserve overhead.

The default CLI reports window counts; `token stats --details` explains conditional comparisons, and JSON/web Details expose the sequence and source identities. Reports retain at most 64 windows, 256 source versions per window and 64 displayed steps; step limits do not truncate measured window totals. Open windows can change as later calls arrive. A later observed reset or unknown-continuity epoch is a boundary marker, not proof of complete collection. Retention and unsupported host/shell paths still limit coverage. An observation that no full-file result appears in selected records is not a measured avoided call. Cache expiry alone does not split windows, and comparisons are never multiplied by subsequent turns.

In the Dashboard, **Activity → Accounting** opens on an Overview with headline estimates and a compact recorded-activity chart. Details contains tool/source breakdowns and event evidence; Accounting contains collection diagnostics, measurement methods and historical estimates. Date/session filters apply across all three views. Headline totals and the activity chart are aggregated centrally over every selected event, independently of the recent-events page size. Chart gaps mean no measured data; activity is not a savings or context-budget burndown. Host and server results are selectable, never added together. Historical estimates remain separately labelled.

Accounting also shows small before/after bars for each transformation boundary. Details holds the context-window table and per-event recovery paths. The Overview remains compact. Each paired result counts once, without multiplying by subsequent turns or cache reuse.

The compact **Aide work** link opens a Details table of recorded MCP operations: call counts, reported errors, measured elapsed tool time and returned UTF-8 text. The same table appears in `token stats --details`; JSON exposes `accounting.work` (version 1), with totals and `by_tool` counters. Accounting's expandable coverage section distinguishes missing measurements from measured zero. An older server without this field reports unavailable data, while a supported empty selection reports no recorded operations.

This subtotal counts MCP server-result observations once, excluding overlapping host observations and unobserved or background work. Session and date filters apply; calls without session attribution appear only in project totals. Elapsed time is summed tool wall time: concurrent calls can overlap, so it is neither CPU time nor task duration or model time saved. Returned text is the same server text already in stage accounting, not additional usage or confirmed model delivery. Older observations retain unknown outcomes and timing unless explicitly recorded; recorded errors remain errors. Returning without an error does not establish useful or correct task completion. Assess quality with task-specific verification alongside model usage and recorded aide work, rather than treating fewer tokens as success.

Before shortening output, aide retains the original under `.aide/artifacts/tool-output/` and includes its path in the replacement. Failed retention leaves the output intact. Error shortening preserves opening context and final diagnostic lines. Claude replacements support documented Bash objects and pure-text MCP results; unsupported native or mixed-media results remain intact. Missing session/invocation/window evidence prevents Claude pruning. Recovery artifacts are separate from token-event retention and are not removed by `token cleanup`.

MCP results with measured text carry an `aide/work` metadata receipt identifying the operation, tool and text checksum. The shared Claude Code, Codex and OpenCode recorder accepts it only when the observed text and tool match. Token reports can then attach server work to the observed host/session/actor/invocation. Host versions may drop metadata or reformat output, leaving attribution unknown. The supported aide connection names are `mcp__aide__…`, `mcp__plugin_aide_aide__…` and OpenCode's `aide_…`; custom names are not guessed. Missing identity, contradictory receipts and ambiguous operation IDs prevent a join. Equal retries deduplicate; contradictory receipts remain separate observations so the report cannot silently select the first. They never create additional server operations.

These joins are computed from retained project evidence when reading token stats and token events; raw Observe records remain unchanged. Joined token-event attributes include `work_attribution=receipt` and `work_id`. Date selection uses each event's original timestamp, and conflicting evidence outside the date selection still prevents attribution. Host/server quantities remain separate, and a join does not supply context-window continuity, cache information or final-delivery proof. Historical calls without receipts remain unattributed.

`accounting.by_stage.aide_context` measures prepared context text from instrumented injection paths. CLI `token stats --details` and web Accounting show it separately. Claude Code/Codex hooks generally record individual source excerpts; OpenCode records strings appended to command, system and compaction output. Event attributes distinguish `content_boundary=source_text` from `appended_text`. This is not a complete prompt-size comparison across hosts: source records can omit wrappers, host transformations may follow, and repeated preparations can overlap or be resubmitted. Empty measured text remains zero; older unmeasured injections remain historical estimates. UTF-8 bytes, including non-ASCII text, use the central estimator. These observations do not add to tool-result activity, generated arguments or the MCP-work subtotal.

`accounting.model_usage` separately reports captured host counters, grouped by host/source/model with availability counted for each field. CLI `token stats --details` and web Accounting expose the breakdown; Overview links to it compactly. These are partial observations, not full session totals, billing or savings. See [Model usage accounting](./model-usage.md) for host differences, collection limits and verification steps.

## Doctor

Run `aide doctor` from the checkout you want to inspect. It checks the
invoking CLI, Bun, project configuration, the binary link, store files, the
shared MCP primary and assistant settings. Checks run before normal startup
so inspecting a fresh checkout does not create a database or checkout ID.

```bash
aide doctor --list                    # Available checks, prerequisites and fixes
aide doctor --harness codex           # Shared checks plus Codex
aide doctor --check opencode.mcp      # One check and its prerequisites
aide doctor --check binary --json     # Inspect the link and available repair
aide doctor --check binary --fix      # Create and verify a missing link
```

### Interpreting results

The default harness selection is `all`. Use `--harness claude`, `codex` or
`opencode` to narrow the report. Doctor inspects user settings, the checkout
and the current directory when nested inside the same repository. It respects
`CLAUDE_CONFIG_DIR`, `CODEX_HOME` and `XDG_CONFIG_HOME`. The same file
reached through multiple paths counts once.

- Codex checks include marketplace and direct MCP ownership, SessionStart
  hooks and their feature flag. Doctor warns when direct `bunx` or `npx`
  launchers specify different AIDE versions across settings layers.
  For duplicates, doctor names the plugin and direct registration files.
  Review the direct entry before changing either file.
- OpenCode plugin and MCP checks are separate. A plugin-only install can be
  intentional. MCP sync can copy a server registration into a profile that
  lacks the plugin. Enabled local servers need a command. Doctor compares
  package specs as written, including version ranges, and resolves local
  builds to their package directories. Unpinned packages are informational
  unless doctor finds conflicting versions.
- Claude Code checks compare the plugin flags in user, project and local
  settings. Conflicting observations warrant checking the active profile.

Settings describe configuration. They cannot prove that a session loaded a
plugin. Doctor reads JSON settings and Codex TOML without running launchers.
It reports unreadable files, including unsupported JSON with comments.
The daemon check identifies the shared primary, which can differ from both
the invoking CLI and a harness's pinned version. It also warns if the primary
reports a different database from the selected store. Review launchers before
restarting sessions because the first session may become primary.

Store checks cover file presence and size. Use `aide status` for live
watcher and index statistics. A missing daemon is normal between sessions.

### Running from source

With `go run`, doctor skips comparing the temporary executable with a
working project link. Neither startup nor `doctor --fix` will point the link
at a temporary executable or cached Go build. Use an installed binary for
repairs. Missing and broken links still produce warnings.

A local version of `0.0.0` means the release version is unknown. Doctor
reports the daemon comparison as information and compares commits when
both are available. The text report hides the checkout line when both
paths refer to the same directory. JSON retains both paths.

### Repair and automation

`--fix` enables only the missing project binary link repair. It can create
parent directories and the link at `.aide/bin/aide` (`aide.exe` on Windows).
It preserves existing files and links, leaves assistant settings alone and
never restarts sessions. An invalid explicit project root prevents fallback
repair. The runner checks the link again before reporting success.

`--json` emits one report with `schema_version` (1), `version`, `project`,
`checkout` when available, `errors`, `warnings` and `checks`. Each finding
has a stable `id`, `level`, `message` and optional `fields`, `action` and
`fix`. Fields can include paths, settings layers and observed versions.
Review paths before sharing. An `action` gives manual advice. A `fix` names
an available automatic repair. Use `--list --json` for the check catalog.

Levels are `ok`, `info`, `fixed`, `skipped`, `warning` and `error`. A failed
prerequisite skips dependent checks. Errors exit 1. Warnings alone exit 0.

## Status

```bash
aide status                              # Full dashboard
aide status --json                       # JSON output
```

Shows version, server status, file watcher, code index, findings analysers, MCP tools, stores, and environment variables.

The server line (and `serverState` in `--json`) has three states:

| State                   | Meaning                                                                                                                                                                                                                    |
| ----------------------- | -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| `running`               | Connected to the daemon over `.aide/aide.sock`                                                                                                                                                                              |
| `not-running`           | No daemon socket; store sections are read directly from disk                                                                                                                                                                |
| `unreachable-sandboxed` | A daemon socket exists but this shell's sandbox denies `connect()` (e.g. Codex sandboxed execs). The daemon is likely running but unverifiable, so direct store reads are skipped because they would stall on the daemon's locks |

## Dashboard

Run `aide dashboard` to open the [project dashboard](../features/status-dashboard.md) in your browser. AIDE downloads the executable if needed. The default address is `127.0.0.1:8080`.

```bash
aide dashboard                         # Start and open the dashboard
aide dashboard --port 8080 --open      # Set both defaults explicitly
aide dashboard --port 3000             # Use another port
aide dashboard --open=false            # Start without opening a browser
aide dashboard download                # Download without starting
aide dashboard version                 # Show the installed version
aide dashboard upgrade                 # Update the dashboard
```

## Other Commands

```bash
aide session init                        # Initialize session
aide session context --brief             # Preview a brief without startup maintenance
aide session context --full              # Request complete context for one read
aide session end --session=ID            # End session (teardown + metrics)
aide upgrade                             # Self-upgrade binary
aide mcp                                 # Start MCP server (and gRPC primary)
aide version                             # Show version
```

| Command        | Description                                                                                                       |
| -------------- | ----------------------------------------------------------------------------------------------------------------- |
| `session init` | Initialize a new session                                                                                          |
| `session context` | Read the current snapshot without startup cleanup or shared import |
| `session end`  | End a session: broadcast the end message, clear transient state, record metrics (`--session=ID [--duration=MS]`) |
| `upgrade`      | Self-upgrade the aide binary                                                                                      |
| `daemon`       | Start the gRPC daemon                                                                                             |
| `mcp`          | Start the MCP server (stdio)                                                                                      |
| `version`      | Show the installed version                                                                                        |

`session init` and `session context` accept `--brief` or `--full` to override [context disclosure](../getting-started/configuration.md#project-brief) for one request. Set `context.disclosure_mode` to `progressive` or `complete` for a persistent choice.

Prompt adapters use `session context --decisions-only` to refresh progressive decisions without querying project memories or surveys. When the adapter also refreshes Loom guidance, `--refresh-decisions` requests a decision snapshot even if `--if-loom-unchanged` matches. A matching Loom hash alone cannot establish that project rules are unchanged.
