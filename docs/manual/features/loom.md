# AIDE Loom

Use Loom to bring your own preferences, memories and team guidance into a session alongside the active project’s decisions. First ask whether somebody has made a choice that should govern future work. A memory describes an experience or preference. A decision says what to do when the relevant situation arises. Then ask who is affected.

| Who needs it? | Example | Where to keep it |
| --- | --- | --- |
| Just you | I like short reviews, especially on my phone. | A personal memory in Loom |
| Just you | When reviewing for me, always lead with the biggest risk. | A personal decision in Loom |
| Your team | Check date boundaries when reviewing exports. | A team guidance file configured in Loom |
| Everyone working on this project | Use UTC for CSV exports so reports agree across time zones. | A [project decision](./decisions.md) |

For decisions that belong with the code, [share the project log through Git](./decisions.md#sharing-via-git). Your personal store stays separate.

## Try a personal preference

In `~/.aide/config/aide.json`, enable Loom. If you already have a `loom` section, set `enabled` there and keep your other settings.

```json
{
  "loom": {
    "enabled": true
  }
}
```

Save an observation in your personal store and check the wording.

```sh
aide memory --layer=personal add --category=learning "I like short reviews."
aide memory --layer=personal list --format=json
```

If you want to set a rule for future reviews, record that choice separately.

```sh
aide decision --layer=personal set review-style "Lead with the most important issue and keep the summary short."
aide decision get review-style --format=json
```

Start a fresh session and ask your agent to review a change. The preference stays in your personal store, so it can follow you between projects without becoming a rule for your teammates.

If you want the preference to apply to only one project, [add a project tag](#personal-stores-and-decisions). If the agent gets unexpected guidance, [check which sources contributed](#inspect-what-was-injected).

## Configure sources

The user config lives in `~/.aide/config/aide.json`.

```json
{
  "loom": {
    "enabled": true,
    "teams": ["maintainers"],
    "includes": [
      {
        "id": "maintainer-notes",
        "provider": "file",
        "glob": ".aide/maintainers/**/*.md",
        "kind": "guidance",
        "scope": "team",
        "scope_id": "maintainers",
        "weight_modifier": 3
      },
      {
        "id": "my-claude-rules",
        "provider": "file",
        "glob": ".claude/rules/**/*.md",
        "format": "claude-rules",
        "kind": "guidance",
        "sort": "locale-asc",
        "locale": "en-GB"
      }
    ]
  }
}
```

An include's `id` identifies the source. A decision carries its own `topic`, and a memory carries its own record ID. One include can produce many records. When two includes use the same ID, Loom ignores both until the collision is fixed and reports the conflicting entries. AIDE and unrelated sources continue to work.

A file include accepts one `path` or a recursive `glob`. Relative locations and locations beginning with `~/` resolve from the user's home. For example, `"glob": "~/agents.d/**/*.md"` includes `~/agents.d/something.md` and matches nested Markdown files. Use an explicit absolute path for a source outside your home. Loom rejects `..` components before scanning. An explicit file path can be a symlink, such as `~/AGENTS.md` pointing into a dotfiles checkout. Its target must be a readable, regular, non-executable text file. A glob can start at a symlinked directory. Within the glob, Loom follows file links whose targets stay inside the resolved glob root and skips traversal into nested symlinked directories. Use an explicit file include for a target outside the glob root. Managed stores keep their existing symlink restrictions.

Scope defaults to `personal`. A team source uses a `scope_id` listed in `loom.teams`. A project source uses the active project's canonical absolute root as its `scope_id`. The source scope controls admission. Authored scope is preserved in the standalone wire records. Set project scope when a source contains records intended for a single checkout. AIDE reads Loom settings from the user file. Edit the JSON directly. Project configuration continues to control other project settings through the normal config hierarchy.

### Personal stores and decisions

Loom automatically reads the built-in `personal` store at `~/.aide/personal/` when enabled. A managed store keeps a versioned Markdown history under its `decisions/` subdirectory. Define additional stores under `loom.stores` and choose the default write destination with `loom.default_store`.

```json
{
  "loom": {
    "enabled": true,
    "default_store": "personal",
    "stores": {
      "work": { "path": "~/notes/work-aide" },
      "oss": { "path": "~/notes/oss-aide" }
    },
    "includes": [
      {
        "id": "agent-notes",
        "provider": "file",
        "glob": "~/agents.d/**/*.md",
        "kind": "guidance"
      }
    ]
  }
}
```

A source include reads existing files. A managed store can also receive personal decision and memory writes. Each write uses one named store, and changing the default redirects future writes. An unknown store ID fails explicitly. Loom reads the latest revision per topic in each store and preserves the store ID in provenance. The built-in source ID is `personal-decisions`. Named managed stores use `personal-decisions:<id>`.

“My debugger is installed in ~/bin” is a personal memory. “When debugging locally, always use the debugger in ~/bin” is a personal decision. A teammate can use a different debugger without affecting the project. Use the project layer for shared build, product, and operational rules. A project tag narrows where a personal decision applies without changing its audience. Add it when the user says “for this project” or “for AIDE only”. Use `identity.projectName` from `aide anchor --json` for the active project. A preference stated in general terms remains available across projects. A matching project tag admits the decision before ranking.

```sh
aide decision --layer=personal set worktree-location "Put my worktrees under ~/worktrees."
aide decision --layer=personal set review-tone "Keep my AIDE review notes terse." \
  --personal-store=work --tags=project:aide,writing
aide decision --layer=personal get review-tone --personal-store=work --format=json
aide decision --layer=personal list --project=aide --format=json
aide decision get review-tone --format=json
```

The explicit personal view lets you inspect records from any project. Its optional `--project=NAME` filter selects records explicitly tagged for that project. The effective view includes general personal decisions and matching project-tagged decisions alongside project decisions. An edit that omits `--tags` preserves the latest revision's tags in the selected store. Supplying the flag replaces the list.

Use `aide decision --layer=personal import FILE` to preserve an existing AIDE Markdown revision. Retrying the same import returns the existing revision. `set-personal` and `import-personal` remain aliases. To read AIDE-formatted decisions in place, configure a file include such as `"glob": "~/notes/decisions/**/*.md"`. To migrate from the spike, move entries from `~/.aide/personal/sources.json` into `loom.includes` and give each `"provider": "file"`.

Loom detects AIDE decision and memory Markdown and reads their structured metadata. Ordinary text defaults to reference material. Set `kind` to `guidance` to opt into instruction text. The `claude-rules` reader preserves validated `paths` as conditional applicability. Skipped or unreadable files, invalid records, and unsafe file types such as executables and pipes appear in diagnostics. A usable source can still supply records when another file fails. Loom can also read existing AIDE memory Markdown through file includes.

### Write personal memories

Use a personal memory for a user-specific fact or observation. For example, “My local debugger is installed in `~/bin`” is a memory. “Use my debugger from `~/bin`” is a decision for future sessions.

```sh
aide memory --layer=personal add --category=learning --tags=source:user \
  "My local debugger is installed in ~/bin."
aide memory --layer=personal list --format=json
```

The write creates `memories/<ULID>.md` in the default managed store. Pass `--personal-store=ID` to choose a different store for writing or listing. Add `--tags=project:NAME,source:user` for a fact explicitly relevant to that project. At injection, AIDE admits general and matching project-tagged personal memories and scores them using the existing memory scorer. `memory --layer=personal list --project=NAME` selects memories explicitly tagged for that project. Ordinary project memory commands and automatic session summaries keep using the project store.

## Source adjustments

See [Scoring and ranking](./scoring-and-ranking.md) for the behavior AIDE uses today. Loom adds source metadata and the following adjustments to that model:

| Record | Source adjustment |
| --- | --- |
| Decision | Admit project, team, and personal records within their scope and applicability. Project decisions lead overlapping team and personal decisions. Within the same scope and authored precedence, use the modifier to break ordering ties. The modifier leaves authored precedence and overriding status unchanged. |
| Memory | Feed Loom memories through the existing memory scorer and injection budget. Express the base score as 0 to 100 points and add the scope bias and source modifier. Scope biases are +10 for project, +5 for team, and 0 for personal. Native global preferences keep their own bucket ahead of the blended project-memory bucket. |
| Guidance and reference | Order source blocks by scope and source modifier, with config order breaking ties. Preserve the include's file order within a block. |

`weight_modifier` defaults to `0` and is measured in additive points. A memory at 62 with zero scope bias and a modifier of +3 has an effective ranking value of 65. The modifier is clamped to **-20 through +20**. An info diagnostic records the source ID, requested value, and applied cap. For example, a configured value of 45 applies +20 and the source stays available. The base stays between 0 and 100, and the effective ranking value can extend beyond it after adjustments. The effective decision view shows the score breakdown for admitted Loom memories. Session output and the Dashboard show the breakdown for records selected for injection.

### Recency for Loom memories

Supply the original `created_at` in an AIDE memory Markdown record. Loom preserves it as the memory's creation timestamp. AIDE computes the age contribution using its clock and [memory decay setting](./memory-scoring.md#disable-recency-decay).

```markdown
---
id: 01M8WGCV7HCH2MZ3230XG0K8QG
category: learning
created_at: 2026-12-02T23:10:52Z
tags:
  - source:user
---

Prefer targeted tests before running the complete suite.
```

Keep this timestamp across imports, copies, and cache refreshes. An `updated_at` timestamp can record an edit independently of creation time. AIDE recomputes age when it ranks the records, including on a Loom cache hit. A positive Markdown `priority` replaces the computed base score, including its recency contribution. Use a zero or omitted priority for age to influence that memory. Retrieval counts belong to the store that observed the retrievals. Loom Markdown has no local retrieval history. Plain guidance uses the configured source ordering. To make a note participate in age-based memory ranking, give it AIDE memory frontmatter with its original creation time.

### File order within a source

`sort` defaults to `path-asc`, a bytewise comparison of normalized paths relative to the glob root. `locale` defaults to `process` and affects only locale-aware sorting. Use `path-desc` to reverse path order. With `locale-asc` or `locale-desc`, use `LC_ALL`, then `LC_COLLATE`, then `LANG`, or pin a locale such as `en-GB`. Loom uses Go locale collation tables with the normalized path as a tie-breaker. The `C` and `POSIX` locales use bytewise ordering. The process locale leaves `path-asc` ordering unchanged.

Filtering and budget trimming preserve the order of included files within a guidance source. Prefix names such as `00-intro.md` and `10-testing.md` give predictable path order. The collection hash includes the resulting sequence.

## Source policies for agent instructions

| Source | Suggested policy |
| --- | --- |
| `AGENTS.md` | Let a harness that loads it natively manage its directory scope. Use an explicit Loom source for shared supplemental notes or when the target harness does not load them. Avoid a checkout-wide recursive glob of nested `AGENTS.md` files, since each file may govern a different subtree. |
| `CLAUDE.md` | Let Claude Code load its own project and user instructions. Use Loom to share selected guidance with another harness or to prepare a standalone prompt. |
| `.claude/rules/**/*.md` | Claude Code discovers this directory natively. Opt in for another harness with `kind: guidance` and `format: claude-rules`. Loom preserves validated YAML `paths` as applicability in the prompt so the agent can apply the rule when working on matching files. |
| `.claude/rules.d/**/*.md` | Use an explicit include if this is your own directory convention. Give the files sortable names when their ordering matters. |

A harness adapter can report the files it already loaded. Without that information,
the same file can appear in the harness's native instructions and Loom's output.
Loom preserves its own path order. See [Claude Code rule discovery](https://code.claude.com/docs/en/memory#organize-rules-with-clauderules).

## Changes during a session

The primary AIDE MCP process watches Loom's user config, configured files and
glob directories, and managed decision and memory stores. New directories are
added to the watch set, and only files that match the configured glob are loaded.
Changes publish an updated snapshot even when no session is asking for context.
The explicit `aide-loom watch` command uses the same filesystem watcher.
One-shot Loom commands build a snapshot and exit. They use no watcher or harness
inventory. Periodic reconciliation covers missed filesystem events.

A harness can call `aide session context` without running session startup.
Pass `--if-loom-unchanged=HASH` to skip an unchanged response. To supply
already-loaded guidance, pass `--harness-context-stdin` and send a JSON
`already_injected` array of absolute paths to files the harness has loaded for
that request. Loom resolves symlinks on both sides before comparing paths. A
matching file's guidance or reference is omitted from that request, and the
shared watch set stays available to other sessions. The adapter should report
the files that are currently loaded, since the same path can have new contents.
The response lists the suppressed sources, and the shared hook client writes
them to the debug log when debug logging is enabled.

When Loom is enabled at session start, OpenCode's system-prompt hook checks for Loom changes before each model request.
It reuses the existing context when the inputs match and replaces it when an
include, decision, memory, or guidance file changes. Removing a source stops AIDE
from adding it to subsequent requests. A copy already in the conversation or
in a compaction summary can remain in that history.

Claude Code reports native instruction loads through `InstructionsLoaded`.
AIDE records the loaded path for the current session, checkout, and actor. An
edit, removal, or retargeted symlink invalidates that observation. AIDE clears
the session's evidence at clear, resume, pre-compaction, and session end.

Claude Code gets decisions and memories at session start. For file-backed
guidance and references, AIDE waits for `UserPromptSubmit`, where it can use
observations from Claude's asynchronous load hook. It adds each eligible file
once per revision until the evidence state is reset. A late event can arrive
after the first prompt, so duplication may still occur. AIDE can omit a file
from future submissions. Claude retains text already added to the conversation.
Claude's direct `AGENTS.md` loading through the Project instructions setting
does not emit this event. See [Claude's hook reference](https://code.claude.com/docs/en/hooks#instructionsloaded).

Codex receives Loom context through its session-start hook. OpenCode and Codex
currently supply no loaded-file evidence.

## Inspect what was injected

The standalone `aide-loom prompt` command prints Markdown for direct use in a prompt. AIDE uses the shared provider internally.

Use `aide decision get TOPIC --format=json` or `aide decision list --effective --format=json` to see admitted, excluded, and shadowed candidates. Use `aide session init --project=NAME --session-limit=0` for the budgeted order. On the Dashboard’s Injections page, open an event to see the configured source ID, managed store ID when present, record ID or topic, revision, scope, project tags on personal decisions and memories, emitted position, and score or precedence. One entry may have multiple origins. Events that include personal Loom content keep metadata and accounting while hiding the preview.

The standalone commands read the configured inventory for inspection and prompt assembly. This inventory can contain multiple audiences. AIDE applies active-project and team admission when it builds effective context.

```sh
make -C aide build-loom
./bin/aide-loom list | jq .
./bin/aide-loom status
./bin/aide-loom prompt
```

Status returns collection and source hashes without returning the text. List also returns per-record hashes. Ordinary responses omit empty and failed sources. Use `--diagnostics` for those sources and diagnostic details. The prompt command writes Markdown to stdout and diagnostics to stderr.

### Wire protocol

Run `aide-loom` with one JSON request on stdin and read one JSON response on stdout. Probe with `{"method":"capabilities"}` to learn the supported operation versions and optional features.

| Method | Version | Response |
| --- | --- | --- |
| `context.status` | 1 | Collection and source hashes |
| `context.list` | 1 | Ordered records, metadata, and hashes |
| `context.prompt` | 1 | A JSON object containing Markdown |
| `decision.apply` | 1, 2 | A created, existing, or rejected personal decision revision. Version 2 accepts `apply.store_id` for an explicit named destination. |
| `memory.add` | 1 | Creates a personal memory from `memory.content` and optional `memory.store_id`, `memory.category`, and `memory.tags`. Returns the ID and destination store. |

A caller can reuse its last list if the status hash matches, or send `if_none_match` with `context.list` to receive `not_modified: true` and an empty record list when unchanged. Set `diagnostics: true` to request source diagnostics in JSON. Each operation checks its own version. Automatic AIDE lookups use the embedded provider.

Loom scans the configured paths on demand, reuses private decoded snapshots when the inventory matches, and periodically revalidates file content. The optional `watch` command refreshes that cache on filesystem changes and periodically reconciles it. AIDE sees edits on its next lookup. The watch process leaves previously rendered session prompts in the harness's history. A persistent protocol service with incremental updates remains a design goal. A future project backend could name an approved provider and namespace, with approval and credentials owned by the user.
