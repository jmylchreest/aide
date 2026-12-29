# Configuration

AIDE reads optional settings from `~/.aide/config/aide.json` and the project’s `.aide/config/aide.json`. Environment variables override supported file settings. The [Loom inventory](../features/loom.md) and its source policies are user-owned. Define them in the user file.

## Environment Variables

| Variable                         | Description                                      |
| -------------------------------- | ------------------------------------------------ |
| `AIDE_DEBUG=1`                   | Enable debug logging (logs to `.aide/_logs/`)    |
| `AIDE_FORCE_INIT=1`              | Force initialization in non-git directories      |
| `AIDE_CODE_WATCH=0`              | Disable file watching for auto-reindex (default: on; equivalent to `code.watch` in `.aide/config/aide.json`) |
| `AIDE_CODE_WATCH_DELAY=30s`      | Delay before re-indexing after file changes      |
| `AIDE_CODE_RESPECT_GITIGNORE=0`  | Scan paths your `.gitignore` excludes (default: on; equivalent to `code.respect_gitignore` in `.aide/config/aide.json`). See [File Exclusions](#file-exclusions) |
| `AIDE_INDEX_NON_VCS=1`           | Allow watcher/indexing in non-VCS dirs (default: refuse) |
| `AIDE_INDEX_WORKERS=N`           | Parallel parser workers for code indexing (default: NumCPU, capped at 32) |
| `AIDE_CONTEXT_INJECTION_ENABLED=0` | Stop adding project knowledge to sessions and subagents automatically. |
| `AIDE_CONTEXT_DISCLOSURE_MODE` | Override [context disclosure](#project-brief) with `complete` or `progressive`. |
| `AIDE_CONTEXT_INJECTION_TOKEN_BUDGET` | Set the [context budget](#context-budget) in estimated tokens. |
| `AIDE_CONTEXT_INCLUDE_CODEBASE_MAP=0` | Omit the codebase map from injected context. |
| `AIDE_CASCADE_DISABLED=1`        | Disable all cross-project decision layers in session context: the ancestor cascade and the peer subscription layer (session-start fetch and session-end publish included) |
| `AIDE_MCP_SYNC=1`                | Enable cross-assistant MCP server sync (default: disabled; accepts `1`/`true`/`on`/`yes`; `0`/`false`/`off`/`no` keeps it off) |
| `AIDE_MEMORY_SCORING_DISABLED=1` | Disable memory scoring (use chronological order) |
| `AIDE_MEMORY_DECAY_DISABLED=1`   | Disable recency decay in memory scoring          |
| `AIDE_SHARE_AUTO_IMPORT=1`       | Import shared records per policy at session start   |
| `AIDE_MAINTENANCE_COMPACT_ON_EXIT=0` | Disable automatic bolt-store compaction when the daemon/MCP server exits (default: on) |
| `AIDE_REFLECT=1`                 | Enable the reflect Stop hook (extracts instinct proposals from session observe events). Accepts any truthy value: `1`/`true`/`on`/`yes`. Equivalent to `reflect.enabled=true` in `.aide/config/aide.json`. Env wins when set; otherwise the config file value wins; otherwise default off. |

## Context settings

Use `context.*` to control what AIDE delivers to the agent. Use [`memory.scoring_enabled` and `memory.decay_enabled`](../features/memory-scoring.md#disable-recency-decay) to control how AIDE ranks memories, including for `aide memory list --scored`.

| Setting | Default | Effect |
| --- | --- | --- |
| `context.injection_enabled` | `true` | Set to `false` to stop automatic delivery of decisions, memories and other session knowledge to agents and subagents. Explicit lookups, skills and unrelated hooks remain available. |
| `context.disclosure_mode` | `complete` | Choose `progressive` to start with a [project brief](#project-brief) and receive updates on later prompts. |
| `context.injection_token_budget` | `8000` | Limit the estimated tokens in [rendered context](#context-budget). Zero disables AIDE’s limit. |
| `context.include_codebase_map` | `true` | Include the survey map when available. Set to `false` to omit it while keeping survey tools available. |

AIDE resolves each setting separately. Environment variables override project settings, which override global settings. A project budget can therefore coexist with a global disclosure mode. Run `aide config show --all` to see the resolved values and their sources.

### Existing configurations

Existing files and environment variables still work. AIDE reads `memory.injection_token_budget` as an alias for `context.injection_token_budget`. The new key wins if both appear in the same file. An old project key still overrides a new global key.

`aide config get`, `set` and `unset` accept either budget key. Reading a file leaves it unchanged. Setting the budget writes only the new key, and unsetting it removes both names from the selected file.

| Environment variable | Older names in order of preference |
| --- | --- |
| `AIDE_CONTEXT_INJECTION_ENABLED` | `AIDE_MEMORY_INJECT` |
| `AIDE_CONTEXT_DISCLOSURE_MODE` | `AIDE_DISCLOSURE_MODE`, then `AIDE_CONTEXT_MODE` (`brief` for progressive, `full` for complete) |
| `AIDE_CONTEXT_INJECTION_TOKEN_BUDGET` | `AIDE_MEMORY_INJECTION_TOKEN_BUDGET` |
| `AIDE_CONTEXT_INCLUDE_CODEBASE_MAP` | `AIDE_SURVEY_INJECT` |

The new environment variable takes priority over older names. Set overrides in the shell that launches the harness.

## Project brief

The default disclosure mode is `complete`. The AIDE repository opts into `progressive` in its tracked `.aide/config/aide.json`. Use the same setting in another project or in `~/.aide/config/aide.json` for all your projects.

```json
{
  "context": {
    "disclosure_mode": "progressive"
  }
}
```

Run `aide config get context.disclosure_mode` to see the resolved mode. Run `aide config set context.disclosure_mode complete` to opt a project out. Linked Git worktrees share the main checkout's project settings. Start a new session after switching modes.

The session CLI flags `--brief` and `--full` override the disclosure mode for one request, including any environment override.

The brief selects all effective decisions with their scope, precedence, supersession and provenance. Ordinary rules can defer their rationale. Overrides and combined assessments keep their qualifications. Expand a relevant `[more]` topic with `decision_get` using `effective=true` before acting. Search helps locate rules and has no effect on their authority.

When available, the brief includes up to four module hubs, one recent session preview and up to three ranked project memory previews with dates and IDs. Global preferences and admitted personal context retain their existing handling. Memories are evidence about past work. Retrieve one in full with `memory_get`. No classifier, extra model call or new record metadata is required.

Claude Code, Codex and Antigravity receive the welcome context at session start. OpenCode keeps orientation in the stable system prefix and delivers the initial decisions and memories with the first prompt, then sends changes. OpenCode V2 requires assembled messages in `session.context` for those updates.

Linked worktrees share project guidance and use the launching checkout's stored survey while its code index rebuilds. If a session context read fails, look for a `context-fetch` injection event with `delivery_outcome=failed`. It records the reason, elapsed time and timeout without storing the response or error text. A successful empty or unchanged result produces no failure event.

### Context budget

Run `aide config set context.injection_token_budget 4000` to set a project budget of 4,000 estimated tokens. Use `aide config set --global context.injection_token_budget 4000` to change your user default. Harness limits still apply even when the budget is zero.

The CLI uses this setting to select memories. The adapter also budgets the rendered context, including headings, record IDs, guidance and any resume checkpoint. It allows three UTF-8 bytes per estimated token. When space runs short, it favours whole rules over history and previews. If rules are pending, inspect `decision_list(effective=true)` before acting. Progressive delivery retries omitted rules on later prompts. A single rule larger than the available space requires explicit retrieval.

The Codex installer and dev toggle set `additionalContextLimit` on handlers that return context. A user install uses the global budget, and project installs and development builds include the project setting. When AIDE’s budget is disabled, the generated Codex limit remains 8,000. Refresh the installation after increasing the setting, then restart Codex. Until then the adapter respects the lower of the runtime budget and the installed handler limit. Older registrations without a limit use the [Codex default of 2,500](https://developers.openai.com/codex/hooks/#large-hook-output).

### Updates and reminders

In progressive mode, a prompt can add, replace or withdraw a rule. A change to supporting detail also invalidates an earlier expansion. AIDE keeps the previous guidance if the refresh fails. A confirmed context reset makes the rules eligible again at the next writable boundary.

After eight intervening prompts away from a topic, an explicit mention or a matching repository path can prompt one short reminder. Changes take priority. An elapsed interval alone never triggers a reminder. This initial threshold is a trial setting. Memories are historical observations and receive no periodic reminders.

Short-lived hooks keep a private file of fingerprints, delivery depth, timestamps and counters under `.aide/state/`, scoped to harness, session, actor and window. The delivery file contains no prompts or record text. OpenCode keeps its delivery state in memory. AIDE records a full lookup when the host exposes a matching successful AIDE tool result. Antigravity currently reports status alone. Explicit retrieval remains available at all times.

## Where env vars are read from

aide is invoked from three surfaces, each with a different env scope. Setting
an `AIDE_*` var in the wrong place is a common gotcha. This table maps each
var to where it actually needs to live:

| Variable               | Read by              | Set where                                           |
| ---------------------- | -------------------- | --------------------------------------------------- |
| `AIDE_CODE_WATCH`      | hooks + CLI + daemon | shell that launches the harness, **or** MCP env block |
| `AIDE_CODE_WATCH_DELAY`| daemon               | MCP env block (used at daemon startup)              |
| `AIDE_CASCADE_DISABLED`| CLI (`session init`/`session end`, spawned by hooks) | shell that launches the harness |
| `AIDE_DEBUG`           | hooks + CLI          | shell that launches the harness                     |
| `AIDE_FORCE_INIT`      | CLI                  | shell at CLI invocation time                        |
| `AIDE_INDEX_NON_VCS`   | daemon               | MCP env block                                       |
| `AIDE_MCP_SYNC`        | session-start hook and OpenCode engine | shell that launches the harness |
| `AIDE_CONTEXT_INJECTION_ENABLED` | session CLI and adapters | shell that launches the harness |
| `AIDE_CONTEXT_INJECTION_TOKEN_BUDGET` | session CLI, adapters and Codex registration | shell that launches the harness or runs installation |
| `AIDE_CONTEXT_DISCLOSURE_MODE` | session CLI, hooks and OpenCode plugin | shell that launches the harness |
| `AIDE_CONTEXT_INCLUDE_CODEBASE_MAP` | session adapters | shell that launches the harness |
| `AIDE_MEMORY_SCORING_DISABLED` | daemon       | MCP env block                                       |
| `AIDE_MEMORY_DECAY_DISABLED`   | CLI scoring and session startup | CLI environment or the shell that launches the harness. See [Disable recency decay](../features/memory-scoring.md#disable-recency-decay). |
| `AIDE_PROJECT_ROOT`    | CLI                  | shell at CLI invocation                             |
| `AIDE_REFLECT`         | hooks + CLI          | **either** shell **or** `reflect.enabled` in `.aide/config/aide.json` |
| `AIDE_SHARE_AUTO_IMPORT` | session-start hook | shell that launches the harness                     |

**MCP env block** = the `env` (Claude Code) or `environment` (OpenCode)
mapping under the aide MCP server in the harness's config. This block only
propagates to the MCP daemon subprocess only. Hooks do not inherit it.

**Shell env at harness launch** = what's exported in your shell when you run
`claude` / `opencode`. The harness's process env (and therefore its spawned
hooks) inherits these.

### Claude Code

To set an env var visible to both hooks and the MCP daemon, the cleanest
place is the user-level `~/.claude/settings.json`:

```json
{
  "env": {
    "AIDE_REFLECT": "1",
    "AIDE_CODE_WATCH": "1"
  }
}
```

Or in your shell rc (`~/.zshrc` / `~/.bashrc`):

```bash
export AIDE_REFLECT=1
export AIDE_CODE_WATCH=1
```

Either works. Claude Code's process env inherits both.

### OpenCode

OpenCode reads env from the launching shell. Same `export` pattern in your
shell rc. The aide plugin's `environment` block in `opencode.json` only
propagates to the aide MCP daemon, not to OpenCode's own process or its
spawned hooks.

### `.aide/config/aide.json` for project-local settings

For settings that should travel with the project (not the developer):

```json
{
  "share": { "auto_import": true },
  "reflect": { "enabled": true },
  "memory":  { "scoring_enabled": true, "decay_enabled": true }
}
```

The Go-side config layer reads this file. The TS-side `reflect.enabled`
check (used by `skill-injector.ts` for the convergence user-prompt emit)
also reads this file directly. Env vars take precedence over file values.

## Project Configuration

To [share a decision log through Git](../features/decisions.md#sharing-via-git), commit `"share": { "auto_import": true }` in `.aide/config/aide.json`. This enables import at session start across harnesses. Use `AIDE_SHARE_AUTO_IMPORT=1` to opt in locally when the project has no setting.

Project-level settings can be stored in `.aide/config/aide.json`:

```json
{
  "findings": {
    "complexity": {
      "threshold": 10
    },
    "coupling": {
      "fanOut": 15,
      "fanIn": 20
    },
    "clones": {
      "windowSize": 50,
      "minLines": 6
    },
    "deadcode": {
      "watch": true
    }
  }
}
```

| Setting                         | Default | Description                                  |
| ------------------------------- | ------- | -------------------------------------------- |
| `findings.complexity.threshold` | 10      | Cyclomatic complexity threshold per function |
| `findings.coupling.fanOut`      | 15      | Maximum outgoing imports before flagging     |
| `findings.coupling.fanIn`       | 20      | Maximum incoming imports before flagging     |
| `findings.clones.windowSize`    | 50      | Sliding window size in tokens for detection  |
| `findings.clones.minLines`      | 6       | Minimum clone size in lines to report        |
| `findings.deadcode.watch`       | true    | Run the dead-code analyser on file change. It is the most expensive analyser (a whole-index pass plus text verification), so set `false` to leave it to `aide findings scan` |

| `code.respect_gitignore`        | true    | Apply the repo's `.gitignore` rules to analysis. See [File Exclusions](#file-exclusions) |
| `cleanup.enabled`               | true    | Master switch for retention pruning (daemon loop + session-init sweep) |
| `cleanup.observe_max_age`       | 2160h   | TTL for observe/telemetry events, 90 days (`0` = keep forever) |
| `cleanup.task_max_age`          | 2160h   | TTL for completed tasks, 90 days (pending/claimed are never pruned) |
| `cleanup.state_max_age`         | 2160h   | TTL for per-agent session state, 90 days |
| `cleanup.token_max_age`         | 2160h   | TTL for token events, 90 days |
| `maintenance.compact_on_exit`   | true    | Rewrite bolt stores to reclaim free pages when the daemon/MCP server exits |

Retention runs in the background loop of whichever long-lived process holds
the store (the daemon or the MCP primary, every 15m) and, when neither is
running, as a rate-limited sweep at session init, so data older than the
configured TTLs is always removed either way. Memories and decisions are
never retention-pruned: they are knowledge, not telemetry.

Values in `aide.json` serve as project-level defaults. CLI flags override config file values. If neither is set, the built-in defaults apply.

## Managing Configuration from the CLI

Rather than editing `aide.json` by hand, use the `aide config` command family. It
reads and writes the same `.aide/config/aide.json` file (or the user-global file
with `--global`), and reports where each value comes from.

```bash
aide config show                              # Print effective config + each value's source
aide config get cleanup.observe_max_age       # Read one value
aide config set maintenance.compact_on_exit false   # Write a project value
aide config set memory.scoring_enabled true   # Booleans, strings, numbers
aide config unset cleanup.observe_max_age     # Remove a project override
aide config path                              # Show the config file path
```

Precedence (lowest to highest): built-in defaults → user-global
`~/.aide/config/aide.json` → project `.aide/config/aide.json` → `AIDE_*`
environment variables. Use `aide config set --global <key> <value>` to write the
user-global file, which applies to every project unless that project overrides
it. The global file is **config only**, never data or a database.

## File Exclusions

Create a `.aideignore` file in your project root to exclude files from indexing and analysis. Uses gitignore syntax:

```gitignore
# Exclude generated files
*.generated.ts
*.min.js

# Exclude vendor
vendor/

# But include important vendor files
!vendor/important.go
```

Patterns are applied in three layers, each able to override the one below it:

1. **Built-in defaults**\
   common generated files, lock files, build artifacts,
   and directories like `node_modules/`, `.git/`, `vendor/`.
2. **Your `.gitignore`**\
   every `.gitignore` in the tree plus
   `.git/info/exclude`, on by default. Anything git ignores is excluded from
   analysis too, so build output and scratch directories don't have to be
   listed twice. Turn it off with `code.respect_gitignore=false` (or
   `AIDE_CODE_RESPECT_GITIGNORE=0`) when you deliberately analyse untracked
   files.
3. **`.aideignore`**\
   project overrides, applied last. A `!` line here
   re-includes something the layers below excluded:

   ```gitignore
   # .gitignore excludes all of generated/, but this one is worth analysing
   !generated/schema.go
   ```

All three use git's own pattern parser, so semantics match `git check-ignore`:
last match wins, `!` re-includes, a trailing `/` matches directories only, `**`
spans path segments, and a leading `/` anchors to the directory holding the
file. Your global (`core.excludesfile`) and system ignore files are
deliberately **not** consulted because they differ per machine, which would make the
same repository produce different findings on different checkouts.

The live watcher uses the same exclusions. Non-ignored dotfiles and files
without a tree-sitter grammar (such as `.env`, `.pem`, `.ini`, and
`.properties`) are eligible for secrets analysis. Secrets scans skip known
binary/archive formats and files over 1 MiB in both full and incremental
analysis. Source indexing and source analysers keep their language filters;
a secrets-only change does not trigger whole-project code analysis.

Directory exclusions also reduce the number of filesystem watches. For large
repositories, exclude archived snapshots and generated trees that do not need
live analysis through `.aideignore`. Overlapping configured watch roots are
deduplicated. Editor scratch suffixes (`~`, `.swp`, and `.tmp`) are excluded
from live events.

## Troubleshooting

```bash
aide version                              # Check binary
aide status                               # Full system dashboard
AIDE_DEBUG=1 claude                       # Debug logging (or AIDE_DEBUG=1 opencode)
```
