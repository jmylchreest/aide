# AIDE - AI Development Environment

[![HOL Trust Score](https://img.shields.io/endpoint?url=https%3A%2F%2Fhol.org%2Fapi%2Fregistry%2Fbadges%2Fplugin%3Fslug%3Djmylchreest%252Faide%26metric%3Dtrust%26label%3Dhol%2520trust)](https://hol.org/registry/plugins/jmylchreest%2Faide)
[![HOL Security Score](https://img.shields.io/endpoint?url=https%3A%2F%2Fhol.org%2Fapi%2Fregistry%2Fbadges%2Fplugin%3Fslug%3Djmylchreest%252Faide%26metric%3Dsecurity%26label%3Dhol%2520security)](https://hol.org/registry/plugins/jmylchreest%2Faide)

Persistent memory, code intelligence, and multi-agent orchestration for AI coding assistants. Works with **Claude Code**, **OpenCode**, and **Codex CLI**.

**Prerequisite:** [Bun](https://bun.sh/) — the only runtime dependency. The Go binary downloads automatically.

## Install

**Claude Code:**

```bash
claude plugin marketplace add jmylchreest/aide
claude plugin install aide@aide
```

**OpenCode:**

```bash
bunx @jmylchreest/aide-plugin@latest install
```

**Codex CLI:**

```bash
codex plugin marketplace add jmylchreest/aide
codex plugin add aide@aide
bunx @jmylchreest/aide-plugin@latest install --platform codex   # hooks only — Codex has no plugin hook support
```

The Codex plugin provides the MCP server and skills (invoke with `$<name>` or `/skills`); the install step adds lifecycle hooks. On older Codex versions without plugin support, the install step alone configures everything.

The Go binary ships as a per-platform npm package, so it lands on disk with the install (older setups fall back to downloading it on first run). Skills become available immediately.

Install pins the exact version in `opencode.json`; re-run it with `@latest` to upgrade. See [OpenCode setup](docs/docs/getting-started/opencode.md) for why the pin matters.

## What You Get

| Capability          | What it does                                                                     |
| ------------------- | -------------------------------------------------------------------------------- |
| **Memory**          | Remembers preferences and context across sessions                                |
| **Decisions**       | Records architectural choices, enforces them in every session                    |
| **Blueprints**      | Seeds best-practice decisions for Go, Rust, GitHub Actions, and more             |
| **Code Index**      | Fast symbol search, call graphs, and references via tree-sitter                  |
| **Static Analysis** | Detects complexity, coupling, secrets, and code duplication                      |
| **Survey**          | Maps codebase structure: modules, entry points, tech stack, churn hotspots       |
| **Skills**          | 23 built-in workflows triggered by natural language                              |
| **Swarm**           | Parallel agents with full SDLC pipelines (design, test, implement, verify, docs) |
| **34 MCP Tools**    | Full programmatic access to all capabilities above                               |

## Get Started

### Existing project — understand the codebase:

```
Survey this codebase and help me understand its structure.
```

AIDE indexes symbols, discovers modules, tech stack, entry points, and git churn hotspots, then presents the big picture. [Full guide](docs/docs/getting-started/existing-project.md)

### New project — set up guardrails:

Bootstrap with curated best practices, then customise:

```bash
aide blueprint import go go-github-actions    # seeds decisions from blueprints
aide blueprint import --detect               # or auto-detect from project markers
```

Then refine with the decide skill for project-specific choices:

```
Help me decide on the auth strategy and database schema for this project.
```

Blueprints cover language idioms, tooling, CI/CD, and common pitfalls. The decide skill handles project-specific architectural choices. Both persist across every future session. [Full guide](docs/docs/getting-started/new-project.md)

### Record a personal preference

Enable Loom in your user AIDE config, then write and check a personal decision:

```bash
aide decision --layer=personal set worktree-location "Put my worktrees under ~/worktrees."
aide decision --layer=personal get worktree-location --format=json
```

Use `aide decision set` for rules the project expects other developers to follow. See the [Loom guide](docs/docs/features/loom.md) for named stores, project-specific personal preferences, and injection provenance.

### Share decisions with your team:

Export decisions and memories to git-friendly markdown, then commit them:

```bash
aide share export      # writes to .aide/shared/
git add .aide/shared && git commit -m "share: team decisions"
```

Teammates who add `AIDE_SHARE_AUTO_IMPORT=1` to `.claude/settings.json` get them imported automatically at session start. Decisions are append-only per topic (new ones supersede, history kept); memories merge by ULID (newer edits win).

**Teammates without AIDE can still use the folder.** Each `.aide/shared/decisions/*.md` and `.aide/shared/memories/*.md` is self-contained markdown with structured frontmatter — any AI assistant can ingest them as context. A short `DECISIONS.md` / `MEMORIES.md` explainer is written alongside the exports to document the format. [Full guide](docs/docs/reference/storage.md#import-conflict-resolution)

## Skills

Skills are markdown workflows triggered by keywords. Type naturally — trigger matching is fuzzy.

| Skill                | Example Prompt                          | What Happens                                           |
| -------------------- | --------------------------------------- | ------------------------------------------------------ |
| **swarm**            | `swarm 3 implement dashboard`           | Parallel agents with SDLC pipeline per story           |
| **plan-swarm**       | `plan swarm for the dashboard`          | Decomposes work into stories for swarm execution       |
| **decide**           | `help me decide on auth strategy`       | Structured decision interview, records choices         |
| **design**           | `design the auth system`                | Technical spec with interfaces and acceptance criteria |
| **survey**           | `survey this codebase`                  | Maps modules, tech stack, entry points, and churn      |
| **test**             | `write tests for auth`                  | Test suite with coverage verification                  |
| **implement**        | `implement the feature`                 | TDD — make failing tests pass                          |
| **verify**           | `verify the implementation`             | Full QA: tests, lint, types, build, debug artifacts    |
| **docs**             | `update the documentation`              | Updates docs to match implementation                   |
| **autopilot**        | `autopilot fix all failing tests`       | Persistent — won't stop until verified complete        |
| **build-fix**        | `fix the build errors`                  | Iteratively fixes build/lint/type errors               |
| **debug**            | `debug why login fails`                 | Systematic debugging with hypothesis testing           |
| **perf**             | `optimize the API`                      | Performance profiling and optimization                 |
| **review**           | `review this PR`                        | Security-focused code review                           |
| **patterns**         | `check code health`                     | Surface code quality issues via static analysis        |
| **assess-findings**  | `assess findings`                       | Triage: read code, accept noise, keep real issues      |
| **code-search**      | `find all auth functions`               | Search symbols, find call sites                        |
| **memorise**         | `remember I prefer vitest`              | Stores info for future sessions                        |
| **recall**           | `do you remember the testing decision?` | Searches memories and decisions                        |
| **forget**           | `forget the old auth decision`          | Soft-delete or hard-delete memories                    |
| **git**              | `create a worktree for this feature`    | Git operations and worktree management                 |
| **worktree-resolve** | `merge worktrees`                       | Merges worktree branches with conflict resolution      |
| **context-usage**    | `how much context am I using?`          | Analyze session context and token usage                |

**Custom skills:** Create `.aide/skills/my-skill.md` with YAML frontmatter (`name`, `triggers`) and markdown body. Auto-discovered from `.aide/skills/` > `skills/` > plugin-bundled > `~/.aide/skills/`.

## Configuration

| Variable                         | Description                                      |
| -------------------------------- | ------------------------------------------------ |
| `AIDE_DEBUG=1`                   | Enable debug logging (logs to `.aide/_logs/`)    |
| `AIDE_FORCE_INIT=1`              | Force initialization in non-git directories      |
| `AIDE_CODE_WATCH=1`              | Enable file watching for auto-reindex            |
| `AIDE_CODE_WATCH_DELAY=30s`      | Delay before re-indexing after file changes      |
| `AIDE_INDEX_NON_VCS=1`           | Allow watcher/indexing in non-VCS dirs (default: refuse) |
| `AIDE_INDEX_WORKERS=N`           | Parallel parser workers for code indexing (default: NumCPU, capped at 32) |
| `AIDE_MEMORY_INJECT=0`           | Disable memory injection                         |
| `AIDE_MEMORY_SCORING_DISABLED=1` | Disable memory scoring (use chronological order) |
| `AIDE_MEMORY_DECAY_DISABLED=1`   | Disable recency decay in memory scoring          |
| `AIDE_SHARE_AUTO_IMPORT=1`       | Auto-import shared decisions/memories on start   |

## CLI Reference

```bash
aide doctor                               # Diagnose setup and project issues
aide status                               # System dashboard
aide code index                           # Index codebase symbols
aide code search "getUser"                # Search symbols
aide survey run                           # Map codebase structure
aide findings run all                     # Run all static analysers
aide findings stats                       # Health overview
aide findings list --severity=critical    # View critical findings
aide version                              # Check binary version
```

## aide-web

Optional web dashboard for monitoring aide daemon instances — status, memories, decisions, findings, code search, and more.

**Download:** [Latest release](https://github.com/jmylchreest/aide/releases/latest)

| Platform | Binary |
| -------- | ------ |
| Linux x64 | [aide-web-linux-amd64](https://github.com/jmylchreest/aide/releases/latest/download/aide-web-linux-amd64) |
| Linux arm64 | [aide-web-linux-arm64](https://github.com/jmylchreest/aide/releases/latest/download/aide-web-linux-arm64) |
| macOS x64 | [aide-web-darwin-amd64](https://github.com/jmylchreest/aide/releases/latest/download/aide-web-darwin-amd64) |
| macOS arm64 | [aide-web-darwin-arm64](https://github.com/jmylchreest/aide/releases/latest/download/aide-web-darwin-arm64) |
| Windows x64 | [aide-web-windows-amd64.exe](https://github.com/jmylchreest/aide/releases/latest/download/aide-web-windows-amd64.exe) |
| Windows arm64 | [aide-web-windows-arm64.exe](https://github.com/jmylchreest/aide/releases/latest/download/aide-web-windows-arm64.exe) |

```bash
aide-web --port 8080 --open
```

## Documentation

Full documentation: **[jmylchreest.github.io/aide](https://jmylchreest.github.io/aide/)**

- [Architecture](https://jmylchreest.github.io/aide/docs/reference/architecture) — Layered design, hooks, MCP read/write separation
- [MCP Tools](https://jmylchreest.github.io/aide/docs/reference/mcp-tools) — All 34 tools: memory, decisions, code, findings, survey, tasks, tokens
- [CLI Reference](https://jmylchreest.github.io/aide/docs/reference/cli) — Full command reference
- [Swarm Mode](https://jmylchreest.github.io/aide/docs/modes/swarm) — SDLC pipeline, worktrees, agent coordination
- [Skills](https://jmylchreest.github.io/aide/docs/skills) — Built-in and custom skill reference
- [Storage](https://jmylchreest.github.io/aide/docs/reference/storage) — File layout, sharing via git

## Advanced Installation

### Claude Code — Marketplace for Teams

Register the marketplace in `~/.claude/settings.json` (or `.claude/settings.json` for project-level) so team members are prompted to install:

```json
{
  "extraKnownMarketplaces": {
    "aide": {
      "source": {
        "source": "github",
        "repo": "jmylchreest/aide"
      }
    }
  }
}
```

### Claude Code — Permissions

Add to `~/.claude/settings.json`:

```json
{
  "permissions": {
    "allow": [
      "Bash(aide *)",
      "Bash(**/aide *)",
      "Bash(git worktree *)",
      "mcp__plugin_aide_aide__*"
    ]
  }
}
```

### From Source

```bash
git clone https://github.com/jmylchreest/aide && cd aide

# Build (requires Go 1.27.5+ and Bun)
cd aide && go build -o ../bin/aide ./cmd/aide && cd ..
bun install && bun run build

# Claude Code
claude --plugin-dir /path/to/aide

# OpenCode
(cd packages/opencode-plugin && bun run copy-src)
bun src/cli/index.ts install opencode --project --plugin-path .
```

## Troubleshooting

Run `aide doctor` in the project for read-only checks and suggested next steps.
Use `aide doctor --json` for automation. [Doctor reference](docs/docs/reference/cli.md#doctor)

```bash
aide version                              # Check binary
aide status                               # Full system dashboard
AIDE_DEBUG=1 claude                       # Debug logging (or AIDE_DEBUG=1 opencode)
```

**Reinstall:**

```bash
# Claude Code
claude plugin uninstall aide && claude plugin install aide@aide

# OpenCode
bunx @jmylchreest/aide-plugin@latest uninstall && bunx @jmylchreest/aide-plugin@latest install
```

## Adding Support for New Assistants

See the [adapters documentation](adapters/README.md). AIDE's adapter architecture maps any tool's lifecycle events to shared core functions — skills and MCP tools work out of the box.

## License

MIT
