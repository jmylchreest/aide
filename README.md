# AIDE - AI Development Environment

[![HOL Trust Score](https://img.shields.io/endpoint?url=https%3A%2F%2Fhol.org%2Fapi%2Fregistry%2Fbadges%2Fplugin%3Fslug%3Djmylchreest%252Faide%26metric%3Dtrust%26label%3Dhol%2520trust)](https://hol.org/registry/plugins/jmylchreest%2Faide)
[![HOL Security Score](https://img.shields.io/endpoint?url=https%3A%2F%2Fhol.org%2Fapi%2Fregistry%2Fbadges%2Fplugin%3Fslug%3Djmylchreest%252Faide%26metric%3Dsecurity%26label%3Dhol%2520security)](https://hol.org/registry/plugins/jmylchreest%2Faide)

Persistent memory, code intelligence, and multi-agent orchestration for AI coding assistants. Works with **Claude Code**, **Google Antigravity**, **OpenCode**, **Pi**, and **Codex CLI**.

Pi runs the extension directly without a separate Bun installation. For the other hosts, install [Bun](https://bun.sh/) on the host's PATH. Claude Code and native Antigravity also use Node.js for hook startup.

## Install

Use the `marketplace` branch for marketplace installs. See the [upgrade guide](docs/manual/getting-started/upgrading.md) before switching an existing installation source.

**Claude Code:**

```bash
claude plugin marketplace add 'jmylchreest/aide#marketplace'
claude plugin install aide@aide
```

**Google Antigravity:**

```bash
git clone --single-branch --branch marketplace https://github.com/jmylchreest/aide.git aide-marketplace
agy plugin install ./aide-marketplace/antigravity
```

(Or standalone without a plugin: `bunx @jmylchreest/aide-plugin@latest install --platform antigravity`. See [Google Antigravity setup](docs/manual/getting-started/antigravity.md), including personal settings if you prefer disabling Antigravity's built-in Knowledge.)

**OpenCode:**

```bash
bunx @jmylchreest/aide-plugin@latest install
```

**Pi (1.12.0 or newer):**

```bash
pi install npm:@jmylchreest/aide-plugin
```

AIDE 0.4.6 adds native Pi support. Restart Pi in a trusted project and run `/mcp` inside Pi to check the AIDE server. The extension loads project decisions, memories and skills automatically. See [Pi setup](docs/manual/getting-started/pi.md) for project-local and Git installs.

**Codex CLI:**

```bash
codex plugin marketplace add jmylchreest/aide --ref marketplace
codex plugin add aide@aide
```

The promoted Codex plugin provides MCP, skills and lifecycle hooks. Review the commands in `/hooks` before trusting them. For standalone installation use `bunx @jmylchreest/aide-plugin@latest install --platform codex`. See [Codex setup](docs/manual/getting-started/codex.md) for migration and older versions.

The Go binary ships as a per-platform npm package, so it lands on disk with the install (older setups fall back to downloading it on first run). Skills become available immediately.

The OpenCode installer pins the exact version in `opencode.json`; re-run it with `@latest` to upgrade. See [OpenCode setup](docs/manual/getting-started/opencode.md) for why the pin matters.

## What You Get

| Capability          | What it does                                                                     |
| ------------------- | -------------------------------------------------------------------------------- |
| **Memory**          | Remembers preferences and context across sessions                                |
| **Decisions**       | Records architectural choices, enforces them in every session                    |
| **Blueprints**      | Seeds best-practice decisions for Go, Rust, GitHub Actions, and more             |
| **Code Index**      | Fast symbol search, call graphs, and references via tree-sitter                  |
| **Static Analysis** | Detects complexity, coupling, secrets, and code duplication                      |
| **Survey**          | Maps codebase structure: modules, entry points, tech stack, churn hotspots       |
| **Skills**          | 30 built-in workflows triggered by natural language                              |
| **Swarm**           | Parallel agents with full SDLC pipelines (design, test, implement, verify, docs) |
| **MCP tools**       | Search, record and inspect project context from your assistant                   |

## Get Started

### Existing project — understand the codebase:

```
Survey this codebase and help me understand its structure.
```

AIDE indexes symbols, discovers modules, tech stack, entry points, and git churn hotspots, then presents the big picture. [Full guide](docs/manual/getting-started/existing-project.md)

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

Blueprints cover language idioms, tooling, CI/CD, and common pitfalls. The decide skill handles project-specific architectural choices. Both persist across every future session. [Full guide](docs/manual/getting-started/new-project.md)

### Record a personal instruction

Enable Loom in your user AIDE config, then write and check a personal decision:

```bash
aide decision --layer=personal set worktree-location "Put my worktrees under ~/worktrees."
aide decision --layer=personal get worktree-location --format=json
```

Use `aide decision set` for rules the project expects other developers to follow. See the [Loom guide](docs/manual/features/loom.md) for named stores, project-specific personal preferences, and injection provenance.

### Share decisions with your team:

Export decisions and memories to git-friendly markdown, then commit them:

```bash
aide share export      # writes to .aide/shared/
git add .aide/shared && git commit -m "share: team decisions"
```

Teammates who add `AIDE_SHARE_AUTO_IMPORT=1` to `.claude/settings.json` get them imported automatically at session start. Decisions are append-only per topic (new ones supersede, history kept); memories merge by ULID (newer edits win).

**Teammates without AIDE can still use the folder.** Each `.aide/shared/decisions/*.md` and `.aide/shared/memories/*.md` is self-contained markdown with structured frontmatter — any AI assistant can ingest them as context. A short `DECISIONS.md` / `MEMORIES.md` explainer is written alongside the exports to document the format. [Full guide](docs/manual/reference/storage.md#import-conflict-resolution)

## Skills

Skills are markdown workflows triggered by keywords. Type naturally — trigger matching is fuzzy.

| Skill                | Example Prompt                          | What Happens                                           |
| -------------------- | --------------------------------------- | ------------------------------------------------------ |
| **swarm**            | `swarm 3 implement dashboard`           | Parallel agents with SDLC pipeline per story           |
| **plan-swarm**       | `plan swarm for the dashboard`          | Decomposes work into stories for swarm execution       |
| **decide**           | `help me decide on auth strategy`       | Structured decision interview, records choices         |
| **design**           | `design the auth system`                | Technical spec with interfaces and acceptance criteria |
| **survey**           | `survey this codebase`                  | Maps modules, tech stack, entry points, and churn      |
| **testing-plan** | `plan tests for auth` | Read-only cases and runnable checks |
| **test-audit** | `audit the test suite` | Find gaps and weak assertions |
| **test-journey** | `write a journey test` | Check a workflow across real boundaries |
| **test**             | `write tests for auth`                  | Test new or inherited behavior                  |
| **implement**        | `implement the feature`                 | Implement against independent expectations                          |
| **verify**           | `verify the implementation`             | Check selected cases, outcomes and gaps    |
| **docs**             | `update the documentation`              | Updates docs to match implementation                   |
| **autopilot**        | `autopilot fix all failing tests`       | Persistent — won't stop until verified complete        |
| **build-fix**        | `fix the build errors`                  | Iteratively fixes build/lint/type errors               |
| **debug**            | `debug why login fails`                 | Systematic debugging with hypothesis testing           |
| **perf**             | `optimize the API`                      | Performance profiling and optimization                 |
| **review**           | `review this PR`                        | Security-focused code review                           |
| **patterns**         | `check code health`                     | Surface code quality issues via static analysis        |
| **assess-findings**  | `assess findings`                       | Triage: read code, accept noise, keep real issues      |
| **code-search**      | `find all auth functions`               | Search symbols, find call sites                        |
| **memory**           | `what do you remember?`                 | Review and manage stored memories and decisions        |
| **memorise**         | `remember I prefer vitest`              | Stores info for future sessions                        |
| **recall**           | `do you remember the testing decision?` | Searches memories and decisions                        |
| **forget**           | `forget the old auth decision`          | Soft-delete or hard-delete memories                    |
| **git**              | `create a worktree for this feature`    | Git operations and worktree management                 |
| **worktree-resolve** | `merge worktrees`                       | Merges worktree branches with conflict resolution      |
| **context-usage**    | `how much context am I using?`          | Analyze session context and token usage                |

**Custom skills:** Create `.aide/skills/my-skill.md` with YAML frontmatter (`name`, `triggers`) and markdown body. Auto-discovered from `.aide/skills/` > `skills/` > plugin-bundled > `~/.aide/skills/`.

## Configuration

Use [`context.*` settings](docs/manual/getting-started/configuration.md#context-settings) for automatic context delivery. Run `aide config show --all` to inspect the settings and their sources. Existing settings and environment variables still work.

| Variable                         | Description                                      |
| -------------------------------- | ------------------------------------------------ |
| `AIDE_DEBUG=1`                   | Enable debug logging (logs to `.aide/_logs/`)    |
| `AIDE_FORCE_INIT=1`              | Force initialization in non-git directories      |
| `AIDE_CODE_WATCH=1`              | Enable file watching for auto-reindex            |
| `AIDE_CODE_WATCH_DELAY=30s`      | Delay before re-indexing after file changes      |
| `AIDE_INDEX_NON_VCS=1`           | Allow watcher/indexing in non-VCS dirs (default: refuse) |
| `AIDE_INDEX_WORKERS=N`           | Parallel parser workers for code indexing (default: NumCPU, capped at 32) |
| `AIDE_CONTEXT_INJECTION_ENABLED=0` | Stop adding project knowledge to sessions and subagents automatically. |
| `AIDE_CONTEXT_DISCLOSURE_MODE=progressive` | Start with a project brief and receive updates on later prompts. |
| `AIDE_CONTEXT_INJECTION_TOKEN_BUDGET=4000` | Limit injected context to an estimated 4,000 tokens. |
| `AIDE_CONTEXT_INCLUDE_CODEBASE_MAP=0` | Omit the codebase map from injected context. |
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

## AIDE Dashboard

Run the dashboard from your project directory. Select a checkout to inspect symbols, findings and survey results. Open **Sessions** to trace model requests and cache usage, or **Swarm** to follow workers through integration.

[Watch the 57-second session walkthrough](https://jmylchreest.github.io/aide/demos/#turns) · [Dashboard guide](docs/manual/features/status-dashboard.md)

```bash
aide dashboard
```

AIDE downloads the dashboard if needed and opens it in your browser. Run `aide dashboard --port 3000 --open` to open it on another port.

## Documentation

Full documentation: **[jmylchreest.github.io/aide](https://jmylchreest.github.io/aide/)**

- [Architecture](https://jmylchreest.github.io/aide/docs/reference/architecture) — Layered design, hooks, MCP read/write separation
- [MCP Tools](https://jmylchreest.github.io/aide/docs/reference/mcp-tools) — Memory, decisions, code, findings, survey, tasks and tokens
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

# Pi: use this checkout until you run the matching prod toggle
./aide-dev-toggle.sh dev --platform pi --scope user --skip-build
```

## Troubleshooting

Run `aide doctor` in the project for read-only checks and suggested next steps.
Use `aide doctor --json` for automation. [Doctor reference](docs/manual/reference/cli.md#doctor)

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
