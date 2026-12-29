# Google Antigravity

AIDE integrates with Google Antigravity across the **Antigravity CLI (`agy`)**, **Antigravity App**, and **Antigravity IDE / extensions**.

## Recommended: Native Antigravity Plugin

After the first marketplace promotion, install the tested Antigravity directory from the release catalog. Before promotion use the standalone route below.

```bash
git clone --branch marketplace --single-branch https://github.com/jmylchreest/aide.git aide-marketplace
agy plugin install ./aide-marketplace/antigravity
```

Verify the installed plugin:

```bash
agy plugin list
```

Antigravity reads AIDE's `.antigravity-plugin/plugin.json` manifest along with the root `mcp_config.json`, `hooks.json`, and `skills/` directory as one unit:

- **MCP server**\
  Launches `bin/aide-wrapper.ts mcp` via Bun. Wrapper logs and any fallback binary downloads are written under Antigravity's persistent `PLUGIN_DATA` directory (product-specific: `~/.gemini/antigravity-cli/plugin_data/aide/` for the CLI, `~/.gemini/antigravity/plugin_data/aide/` for the App) rather than modifying the read-only plugin install folder. All 29 read-only AIDE MCP tools advertise `readOnlyHint: true` (and `destructiveHint: false`), allowing Antigravity's Auto mode to run searches, outlines, symbol reads, and memory/decision queries without confirmation prompts.
- **Lifecycle hooks**\
  Registered directly from the plugin's `hooks.json` across `SessionStart`, `PreInvocation`, `PostInvocation`, `PreToolUse`, `PostToolUse`, and `Stop`.
- **Skills**\
  All 30 built-in skills (`skills/*/SKILL.md`) are discovered natively for progressive disclosure and slash/skill invocation, while AIDE's `PreInvocation` hook independently fuzzy-matches natural-language triggers.

## Standalone Install (without `agy plugin install`)

If you prefer managing global or workspace configuration files directly through the npm package instead of an installed plugin:

```bash
bunx @jmylchreest/aide-plugin@latest install --platform antigravity
```

In user scope (default), this configures:

- `~/.gemini/config/mcp_config.json` (`aide` stdio MCP server)
- `~/.gemini/config/hooks.json` (`aide` named hook bundle)
- `~/.gemini/config/skills/` (skill copies tracked in `.aide-skills.json` so user-authored skills are never overwritten or removed)

For a workspace installation on current Antigravity CLI, add `--project`. The installer writes `.agents/mcp_config.json`, `.agents/hooks.json` and `.agents/skills/` in the current project.

```bash
bunx @jmylchreest/aide-plugin@latest install --platform antigravity --project
```

Use one active installation per workspace. Antigravity can load both user and project hooks. The [CLI settings reference](https://antigravity.google/docs/settings/?app=cli) explains how the first running MCP server keeps a duplicate name. Use `--no-mcp` if you already manage the server separately. Check your client supports workspace MCP before using a project install.

The standalone installer pins managed hooks and MCP to its own package version. Rerun the installer to upgrade both. For a specific published release, replace `@latest` with an exact version such as `@0.4.4`. Direct user pins and custom launchers remain yours to update. When an enabled native AIDE plugin is present in the selected scope, installation removes redundant managed standalone entries in that scope only. Restart Antigravity after switching versions and confirm the running server with `instance_info`.

## Personal Memory & Knowledge Configuration

AIDE does **not** automatically alter your personal Antigravity settings or disable native memory features. Whether to turn off Antigravity's built-in Knowledge indexing so AIDE is your sole cross-session memory system is a personal configuration choice:

- **Why many users disable native Knowledge when using AIDE:** When two memory systems record the same convention or fact independently, future sessions can receive duplicate context or stale instructions after you supersede a decision in AIDE.
- **Standalone Antigravity IDE:** Open **Settings** (`Cmd+,` on macOS / `Ctrl+,` on Linux and Windows), navigate to **Agent Settings** (or **History**), and switch **Knowledge** off. Turning Knowledge off stops background generation and injection of Knowledge Items while leaving existing files under `~/.gemini/antigravity/knowledge/` intact.
- **Antigravity CLI (`agy`) & Antigravity App:** Conversations are stateless across separate chat threads by default unless persisted into rules (`AGENTS.md` / `GEMINI.md` via `/learn`) or managed through memory skills. Keep your standing repository instructions in `AGENTS.md` or `GEMINI.md` as usual; AIDE's `memory`, `memorise`, `recall`, `forget`, and `decide` skills handle cross-session learnings, personal Loom preferences, and architectural decisions.

## Check Status & Uninstall

```bash
bunx @jmylchreest/aide-plugin@latest status --platform antigravity
```

To remove a standalone installation:

```bash
bunx @jmylchreest/aide-plugin@latest uninstall --platform antigravity
```

If installed as a native plugin:

```bash
agy plugin uninstall aide
```

## Local Development Builds

From an `aide` source checkout (`bun install`), `./aide-dev-toggle.sh` manages standalone Antigravity alongside OpenCode and Codex:

```bash
./aide-dev-toggle.sh status
./aide-dev-toggle.sh dev
./aide-dev-toggle.sh prod
```

For standalone installations, `dev` saves managed registrations under `aide-dev-toggle/` and uses this checkout’s binary and hook dispatcher. `prod` restores the saved registrations. A legacy unversioned snapshot needs an explicit release, for example `./aide-dev-toggle.sh prod --version 0.4.4`.

Antigravity [owns the installed plugin directory](https://antigravity.google/docs/build-plugins/). The toggle leaves native installations untouched. To test a local native build, choose a fresh directory outside the checkout. For example, in a POSIX shell run

```bash
profile="$(mktemp -d)/home"
./aide-dev-toggle.sh dev --platform antigravity --profile "$profile"
bun "$profile/antigravity.mjs" plugin list --json
```

The staging command validates and installs a separate plugin with local MCP and hook paths and a copy of the checkout’s skills. It refuses an existing home directory. Use the same temporary home when launching `agy` in a clean, disposable workspace. Keep the checkout available while testing. Close the test session before discarding the temporary profile.

## Lifecycle Coverage vs AIDE's Ideal Model

Rather than duplicating per-hook Bun startups on Antigravity's synchronous hook path, AIDE registers one batched handler per Antigravity lifecycle event and maps each boundary to what AIDE ideally wants across a session:

| What AIDE Ideally Wants | Antigravity Coverage | Notes & Remaining Gaps |
| --- | --- | --- |
| **Session bootstrap, anchor, MCP sync & initial memory/decision injection** | **Full (`SessionStart`)** | Resolves project anchor, syncs `~/.gemini/config/mcp_config.json`, runs bounded transcript usage catch-up, and injects welcome context via `injectSteps`. |
| **Per-prompt skill matching & Loom personal context refresh** | **Full (`PreInvocation` at `invocationNum === 0`)** | Matches `lastUserInput` against skill triggers with context-window deduplication, refreshes Loom guidance, and runs transcript usage catch-up. |
| **Pre-tool role enforcement & hard policy blocks** | **Full (`PreToolUse`)** | Returns strict `{"decision": "deny", "reason": "..."}` when an agent role policy forbids a write/exec tool. |
| **Pre- & post-tool soft advisories** (`write-guard`, `context-guard`, `search-enrichment`, `dependency-advisory`, `comment-checker`) | **Bridged (`PreToolUse`/`PostToolUse` queue → `PostInvocation`)** | Antigravity's `PreToolUse` and `PostToolUse` schemas do not carry `injectSteps`. Advisories are queued per conversation and flushed via `injectSteps` on `PostInvocation` right as the tool batch completes (with `PreInvocation` as fallback). |
| **Tool call observation, partial memories & output pruning** | **Partial (`PostToolUse`)** | `PostToolUse` fires on both success and failure (carrying `error`), capturing tool counts, write byte sizes, failures, and partial memories. Because Antigravity omits raw `tool_response` text from `PostToolUse` stdin, shell/search output byte counts and `context-pruning` output rewrites are not active. |
| **Subagent priming & lifecycle tracking** | **Partial (`PreToolUse` `overwrite` on `invoke_subagent`)** | Antigravity exposes no `SubagentStart`/`SubagentStop` hook events. AIDE intercepts `invoke_subagent` in `PreToolUse` and prepends `<aide-subagent-context>` (project decisions and memories) via argument `overwrite`. Child actor IDs and parent linkage are not supplied in hook stdin, so mid-flight `agent-signals` halt/pause and separate child transcript queues are unavailable. |
| **Compaction preservation & context-window reset** | **Bridged (`PostToolUse` partials + `Stop` + `PreInvocation` `initialNumSteps`)** | Antigravity exposes no `PreCompact`/`PostCompact` events. Partial memories are persisted continuously on `PostToolUse` and summarized on per-turn `Stop`. On `PreInvocation`, a drop in `initialNumSteps` detects mid-session compaction, advances the context-window epoch, and re-injects the resume checkpoint. |
| **Autopilot continuation, reflection, usage accounting & session end** | **Full turn-end (`Stop`); no process-exit `SessionEnd`** | `Stop` drives Autopilot continuation (`{"decision": "continue", "reason": "..."}` guarded by `continuationActive`), records `PLANNER_RESPONSE` token usage from `transcript.jsonl`, stores session summaries, and runs `aide reflect`. Like other harnesses without a dedicated exit event, stale session state is cleaned on the next `SessionStart`. |
