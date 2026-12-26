# Storage Layout

AIDE data is stored in `.aide/` at the project root, with one exception: session anchor caches live outside the project (`$XDG_RUNTIME_DIR/aide/anchors/` on Linux, `~/.aide/anchors/` elsewhere) so hooks can resolve a session's root without walking. Entries are removed when the session ends; a TTL sweep cleans up after crashed sessions. A `.aide/.gitignore` is automatically created on first session to separate machine-local data from shareable content.

## Database upgrades

The observation timestamp index upgrades the main `memory.db` schema from v1
to v2 automatically when the new binary opens it. Existing observations are
indexed in the same transaction as the schema update. The index lets recent,
limited observation queries stop without decoding the entire event history.

Older binaries refuse to open a database with a newer schema. Before upgrading,
stop the project's daemon and MCP servers and back up `.aide/memory/` if you
need a rollback option. To roll back, stop the new processes and restore that
backup before starting the older binary; changes made after the backup will
not be present. Replacing the executable alone does not downgrade the database.

## Checkout analysis

When a daemon serves linked worktrees, it keeps generated analysis under `.aide/memory/checkouts/<checkout-id>/`. Each checkout has separate code, findings and survey stores. Shared project memory stays with the project. Use the dashboard checkout selector to inspect the branch you are editing.

## Directory Structure

```
.aide/
├── memory/
│   ├── memory.db              # Primary database (BBolt)
│   ├── search.bleve/          # Full-text search index
│   ├── code/
│   │   ├── index.db           # Code symbol database
│   │   └── search.bleve/      # Code symbol search index
│   ├── findings/
│   │   ├── findings.db        # Static analysis findings
│   │   └── search.bleve/      # Findings search index
│   └── survey/
│       ├── survey.db          # Codebase survey entries
│       └── search.bleve/      # Survey search index
├── state/                     # Runtime state (session info, anchor.json, worktrees)
├── bin/                       # Downloaded aide binary
├── worktrees/                 # Git worktree directories (swarm mode)
├── _logs/                     # Debug logs (when AIDE_DEBUG=1)
├── config/
│   ├── aide.json              # Project-level configuration
│   ├── mcp.json               # Canonical MCP server config
│   └── mcp-sync.journal.json  # MCP sync deletion journal
├── blueprints/                # Local blueprint overrides (JSON)
├── cache/
│   └── remotes/<name>/        # Subscription checkouts (git clones of peer context repos; machine-local, rebuilt by sync)
├── shared/                    # Exported decisions and memories
│   ├── decisions/             # One directory per topic, one file per revision
│   └── memories/              # One file per exported memory
├── skills/                    # Project-specific custom skills
└── .gitignore                 # Auto-generated
```

## Git Tracking Rules

### Gitignored (machine-local runtime data)

These are binary databases, runtime state, and machine-specific files that shouldn't be committed:

| Path                           | Purpose                                                     |
| ------------------------------ | ----------------------------------------------------------- |
| `memory/`                      | BBolt database + Bleve search index (binary, non-mergeable) |
| `state/`                       | Runtime state (session info, worktree tracking)             |
| `bin/`                         | Downloaded aide binary                                      |
| `worktrees/`                   | Git worktree directories for swarm mode                     |
| `cache/`                       | Subscription checkouts, git clones of peer context repos   |
| `_logs/`                       | Debug logs (when `AIDE_DEBUG=1`)                            |
| `config/mcp.json`              | Canonical MCP server config (machine-specific sync state)   |
| `config/mcp-sync.journal.json` | Tracks intentional MCP server removals                      |

### Shared via git

Commit the generated files in `.aide/shared/` together so other checkouts can import the same log.

| Path under `.aide/shared/` | Purpose |
| --- | --- |
| `decisions/<topic>-<hash>/<timestamp>.md` | One immutable decision revision |
| `memories/<id>.md` | One memory, when sharing memories is enabled |
| `tombstones/` | Deletion records for other checkouts |
| `manifest.json` | Export metadata used to check freshness |

### Tracked by default (committing optional)

| Path               | Purpose                                                |
| ------------------ | ------------------------------------------------------ |
| `config/aide.json` | Project-level AIDE configuration                       |
| `blueprints/`      | Local blueprint overrides (override or extend shipped)  |
| `skills/`          | Project-specific custom skills                         |

## Sharing Knowledge via Git

Follow the [Lefthook walkthrough](../features/decisions.md#sharing-via-git) to share project decisions with the code. Run `aide share show --json` to inspect the policy. Decisions are shared by default. Memory export and import are separate opt-ins.

### Automatic Import

Set `share.auto_import` to `true` in the tracked `.aide/config/aide.json`. After a pull, AIDE imports eligible records at the next session start. Review incoming changes in Git before starting a session. Use `aide share import --decisions --dry-run` for a preview.

### Import Conflict Resolution

- **Decisions** use the topic and original creation timestamp as their identity. Missing revisions are added once. The most recently authored revision wins, even if an older one arrived later. Use `aide decision history <topic>` to review the sequence.
- **Memories** keep their original ID. For the same ID, the newer update wins. A soft-deleted memory keeps its `forget` tag.
- **Deletions** travel as tombstones. An entry missing from one developer’s store does not by itself remove another developer’s records.

### Export Format

The default export writes Markdown files with YAML frontmatter. Record a new decision for the same topic to revise a rule. Editing an already imported shard in place will not create a new revision.

Older exports used a single file per topic or memory category. AIDE can still import that layout. The first export in the new format migrates the legacy files, so review the resulting diff before committing.

## Database Details

### BBolt (memory.db)

AIDE uses [BBolt](https://github.com/etcd-io/bbolt), an embedded key-value store. A single `memory.db` file holds:

- Memories (with categories and tags)
- Decisions (append-only per topic)
- State (global and per-agent)
- Tasks (for swarm coordination)
- Messages (inter-agent communication)

### Bleve (search.bleve/)

[Bleve](https://github.com/blevesearch/bleve) provides full-text search with:

- Standard word matching
- Fuzzy matching (Levenshtein distance 1)
- Edge n-grams for prefix matching
- N-grams for substring matching

Separate Bleve indexes exist for memories, code symbols, and findings.

### Try compact code references

The default stays in `checkouts/<id>/code/` with JSON references in Bolt
and Bleve for symbol search. No setting change or rebuild is required.
The optional compact format uses a separate `code-compact-v1/` directory
with its own `index.db` and `search.bleve`. It changes only code storage.
It needs free space for a second code database and search index. It does
not convert or shrink the original files.

Use a build that includes this option. Start at the checkout root. Stop
the AIDE MCP server or daemon for this project first. A remote client uses
the running owner's configuration, regardless of the client's environment.
Keep other writers stopped during comparison.

1. Record the original counts and a few representative searches.
2. Build the experimental pair with a temporary environment override.
   Use the same source revision, grammar packs and ignore rules. The
   following POSIX shell commands leave the project setting untouched.

```sh
aide code stats
AIDE_CODE_EXPERIMENTAL_COMPACT_REFS=1 aide code index --force
AIDE_CODE_EXPERIMENTAL_COMPACT_REFS=1 aide code reconcile
AIDE_CODE_EXPERIMENTAL_COMPACT_REFS=1 aide code stats
```

3. Check for errors and compare file, symbol and reference counts.
   Repeat `aide code search`, `aide code symbols` and `aide code refs`
   with and without the override. Compare paths, names, kinds and source
   positions. IDs and creation times can change on a rebuild. If a build
   fails, leave the option disabled. Repeat the isolated build and
   verification before enabling it.
4. To select the checked pair, run
   `aide config set code.experimental_compact_refs true` and restart the
   owner. Remove any conflicting environment override. Each checkout has
   its own copy. Prepare other checkouts before switching a shared owner.

To roll back, stop the owner, remove environment overrides, and run
`aide config set code.experimental_compact_refs false`. Run
`aide code index` and `aide code reconcile` to pick up edits made while
the original store was inactive. Restart the owner. The two stores do
not dual-write. Run `aide survey run` if the underlying source or analysis
has changed. Neither switching nor rollback requires clearing memory,
decisions, findings or the other code directory.

### Rebuilding Indexes

If search results seem stale:

```bash
aide memory reindex     # Rebuild memory search index
aide code index --force # Re-extract code for the selected checkout
aide code reconcile     # Remove stale code entries
```

### Compaction

BBolt never returns freed pages to the operating system. When records are
deleted or rewritten (observe events ageing out, findings re-scanned, the code
index rebuilt), the freed pages are reused for future writes but the `.db` file
itself does not shrink, so a busy store's file can grow several times larger
than the data it holds.

Compaction rewrites a store into a fresh, defragmented file and atomically swaps
it in, returning the slack to the OS. It runs **automatically on clean shutdown** of either
the MCP server (the process the editor integration runs) or `aide daemon`.
A store is only rewritten when its free
space is worth reclaiming (at least 1 MiB and 20% of the file), so tight files
are left untouched.

Disable the automatic pass with `maintenance.compact_on_exit=false` in
`.aide/config/aide.json`, or `AIDE_MAINTENANCE_COMPACT_ON_EXIT=0`.

To compact on demand:

```bash
aide maintenance compact
```

This reports per-store results. A store currently held open by a running aide
process (daemon or MCP server) cannot be compacted while locked. Stop that
process first, or rely on the automatic on-exit pass.
