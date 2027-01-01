# aide + OpenCode Integration

First-class aide integration for [OpenCode](https://opencode.ai) — provides memory injection, skill matching, tool tracking, session management, and MCP tools.

## Quick Start

```bash
bunx @jmylchreest/aide-plugin install
```

That's it. This registers the aide plugin and MCP server in your global OpenCode config (`~/.config/opencode/opencode.json`), so it applies to all projects.

**Note:** On first use (or after updates), the aide binary (62 MB) downloads automatically in the background. This takes 20-30 seconds, then tools become available. Fully automatic - no manual steps needed.

### Other Commands

```bash
bunx @jmylchreest/aide-plugin status      # Check installation status
bunx @jmylchreest/aide-plugin uninstall    # Remove from OpenCode config
```

### Options

| Flag        | Description                                              |
| ----------- | -------------------------------------------------------- |
| `--project` | Apply to project-level `opencode.json` instead of global |
| `--no-mcp`  | Register the plugin only, skip MCP server setup          |

## Alternative Installation Methods

### Manual Config

If you prefer to configure manually, add to your `opencode.json` (either `~/.config/opencode/opencode.json` for global or `./opencode.json` for project-level):

```json
{
  "$schema": "https://opencode.ai/config.json",
  "plugin": ["@jmylchreest/aide-plugin"],
  "mcp": {
    "aide": {
      "type": "local",
      "command": ["bunx", "-y", "@jmylchreest/aide-plugin", "mcp"],
      "environment": {
        "AIDE_CODE_WATCH": "1",
        "AIDE_CODE_WATCH_DELAY": "30s",
        "AIDE_FORCE_INIT": "1"
      },
      "enabled": true
    }
  }
}
```

### Local Plugin (Development)

For developing on aide itself, clone the repo and use the plugin directly:

```bash
git clone https://github.com/jmylchreest/aide
cd aide && cd aide && go build -o ../bin/aide ./cmd/aide && cd ..
npm install && npm run build
```

Then either symlink:

```bash
ln -s /path/to/aide/dist/opencode .opencode/plugins/aide
```

Or use the generator script, which creates an `opencode.json` and `.opencode/plugins/aide.ts` wired to your local clone:

```bash
npx tsx adapters/opencode/generate.ts --plugin-path /path/to/aide
```

OpenCode 2.x loads a plugin **directory** (with a `package.json`), not a `.ts` file. For local
development on 2.x, build the package tree and point `plugins` at it:

```bash
(cd packages/opencode-plugin && bun run copy-src)
# opencode.json: "plugins": ["/path/to/aide/packages/opencode-plugin"]
```

To check a change against real OpenCode builds (offline, fake model, isolated homes):

```bash
scripts/opencode-probe/e2e.sh v1=$(which opencode) v2=/path/to/@opencode/cli/bin/opencode
```

## OpenCode Versions

| OpenCode | Plugin API | Status |
| --- | --- | --- |
| 2.x (`@opencode/cli`) | `Plugin.define` → `setup` | Supported (tested on 2.4.3) |
| ≥ 1.18.29 (`opencode-ai`) | V1 hooks → `server` | Supported (tested on 1.18.35, 1.19.6) |
| < 1.18.29 | V1 | Not supported |

The package's default export is `{ id, setup, server }`. Both hosts share one engine
(`src/core/engine/`). `src/opencode/core/adapter.ts` supplies OpenCode's tool and
platform conventions; `v1.ts` and `v2.ts` translate host events.

## What Works

| Feature            | Status | Notes                                                                    |
| ------------------ | ------ | ------------------------------------------------------------------------ |
| Feature            | V1 | V2 | Notes                                                                 |
| ------------------ | -- | -- | --------------------------------------------------------------------- |
| Memory injection   | ✅ | ✅ | Global + project memories in the system prompt (every model step)     |
| Skill matching     | ✅ | ✅ | Fuzzy matching on user prompts (V1: user text parts; V2: prompt hook) |
| Tool tracking      | ✅ | ✅ | Canonical names (`Bash`, `Read`, ...) and file paths                  |
| Tool failures      | ❌ | ✅ | V1 never calls `tool.execute.after` for a failed tool                 |
| Session summaries  | ✅ | ✅ | Git + partial-memory summaries when the agent stops                   |
| Context compaction | ✅ | ✅ | State snapshot + context injection                                    |
| Session cleanup    | ✅ | ✅ | `aide session end` (V1: session deleted; V2: deleted or location shutdown) |
| Model usage        | ✅ | ✅ | Per-step tokens (V1: step-finish parts; V2: `session.step.ended`)     |
| MCP tools          | ✅ | ✅ | `memory_search`, `code_search`, `decision_get`, etc. via aide MCP     |
| Decisions          | ✅ | ✅ | Injected in welcome context from `aide session init`                  |

## Known Limitations

V1 provides the session ID to `shell.env`; Aide exposes it as `AIDE_SESSION_ID`.
The V2 model's `shell` tool sets `OPENCODE_SESSION_ID` itself. V2.4's
`shell.create.before` hook provides no session ID. Aide leaves `AIDE_SESSION_ID`
unset, and V2 interactive shells may have neither ID.

Aide applies swarm role restrictions to the agent that requested the tool.
It uses V2's permission callback and the host's agent identity. On V1 hosts
that do not call `permission.ask`, `tool.execute.before` enforces restrictions
for model tool calls using the agent from `chat.params`.

### 1. Stop Blocking (Persistence / Autopilot Mode) on V1

**Impact**: V1 autopilot can briefly appear idle between continuations.

Claude Code's Stop hook can return `{ decision: "block" }` to prevent the agent from stopping (preventive).

- **V2**: `session.hook("experimental.idle")` runs just before the session goes idle; aide queues a
  continuation with `session.synthetic(...)`, which keeps the **same execution** going.
  Aide skips the continuation while the session's own shells or subagents are still running.
- **V1**: there is no equivalent; `session.idle` fires _after_ the agent stopped. aide re-prompts
  with `session.prompt()` (reactive). The agent may briefly appear idle before continuing.

Both use the same `checkPersistence()` logic and iteration cap as Claude Code.

### 2. No Subagent Hooks

**Impact**: Medium — swarm mode (parallel agents) is not available.

Claude Code provides `SubagentStart` and `SubagentStop` hooks that aide uses for worktree management and parallel agent coordination. OpenCode does not have subagent lifecycle hooks (V2 only lists running subagents in `experimental.idle`'s `background`).

**Workarounds**:

- **Multi-instance orchestration**: Spawn multiple OpenCode instances (each on a different port) and coordinate via aide's messaging system. See "Multi-Instance Orchestration" below.
- **tmux-based orchestration**: Tools like [Oh My OpenCode](https://github.com/code-yeongyu/oh-my-opencode) spawn subagent instances in tmux panes connected via `opencode attach`.
- **SDK-based orchestration**: Use `@opencode-ai/sdk` to programmatically create and manage multiple sessions.

### 3. No Transcript Access

**Impact**: Low — session summaries are less detailed.

Claude Code provides `transcript_path` in Stop hook data, allowing aide to parse the full conversation JSONL for detailed summaries. OpenCode does not expose transcripts to plugins.

The plugin builds summaries from tool completions recorded for the session. A session without usable evidence produces no summary.

### 4. No Usage Tracking

**Impact**: Low — informational only.

Claude Code exposes OAuth-based API usage statistics (5-hour and weekly limits). OpenCode does not provide equivalent usage data to plugins.

**Workaround**: None. Usage tracking is omitted from the OpenCode integration.

### 5. Skill ID Namespacing (V1 vs V2)

OpenCode places skills in a flat global ID space and enforces `^[a-z0-9]+(-[a-z0-9]+)*$` on skill names. On OpenCode V2, AIDE registers its skills with hyphenated `aide-<skill>` IDs (such as `aide-review`) via `skill.transform` so generic names like `review` do not collide with or get silently shadowed by user or third-party skills. An explicit user override with the same `aide-<skill>` ID still wins.

On OpenCode V1, AIDE falls back to `skills.paths`, which loads `SKILL.md` directly from disk using the directory name as the ID. If you use V1 alongside third-party skills that share generic names (such as `review` or `test`), later-registered sources replace earlier ones. Use the `aide:<skill>` slash commands to invoke AIDE's copy explicitly.

### 6. Skill Injection Timing on V1

**Impact**: Low — potential for duplicate processing.

V1's `message.part.updated` event may fire multiple times for the same message as parts are streamed, and text parts carry no role. The plugin deduplicates by part ID and skips parts of assistant messages (tracked from `message.updated`). V2 delivers each user prompt once through `session.hook("prompt")`.

## Multi-Instance Orchestration

For workloads that benefit from parallel agents (what aide's swarm mode does in Claude Code), you can orchestrate multiple OpenCode instances:

### Approach A: SDK-Based (Recommended)

```typescript
import { createOpencode } from "@opencode-ai/sdk";

// Spawn worker instances on different ports
const workers = await Promise.all([
  createOpencode({ port: 4100 }),
  createOpencode({ port: 4101 }),
  createOpencode({ port: 4102 }),
]);

// Assign tasks
const tasks = [
  { instance: workers[0], prompt: "Implement the auth module" },
  { instance: workers[1], prompt: "Write unit tests for auth" },
  { instance: workers[2], prompt: "Update documentation for auth" },
];

for (const task of tasks) {
  const session = await task.instance.client.session.create({
    body: { title: task.prompt },
  });
  await task.instance.client.session.prompt({
    path: { id: session.id },
    body: {
      parts: [{ type: "text", text: task.prompt }],
      model: { providerID: "anthropic", modelID: "claude-sonnet-4-5-20250929" },
    },
  });
}

// Monitor via SSE events
for (const worker of workers) {
  const events = await worker.client.event.subscribe();
  // Handle session.idle to know when each worker finishes
}
```

### Approach B: tmux + CLI

```bash
# Start main OpenCode server
opencode serve --port 4096 &

# Spawn workers in tmux panes
tmux split-window "opencode run --attach http://localhost:4096 'Implement auth module'"
tmux split-window "opencode run --attach http://localhost:4096 'Write auth tests'"
```

### Approach C: Oh My OpenCode

[Oh My OpenCode](https://github.com/code-yeongyu/oh-my-opencode) provides a ready-made orchestration layer:

```json
{
  "tmux": { "enabled": true, "layout": "tiled" },
  "agents": {
    "lead": { "mode": "primary" },
    "worker-1": { "mode": "subagent" },
    "worker-2": { "mode": "subagent" }
  }
}
```

All approaches share aide's memory and state through the aide binary and MCP server, enabling cross-instance coordination.

## Architecture

```
┌─────────────────────────────────────────┐
│              OpenCode TUI               │
├─────────────────────────────────────────┤
│         @jmylchreest/aide-plugin           │
│  ┌──────────┐ ┌──────────┐ ┌─────────┐ │
│  │  event    │ │  tool.*  │ │ system  │ │
│  │ handler   │ │ handlers │ │transform│ │
│  └────┬─────┘ └────┬─────┘ └────┬────┘ │
├───────┼────────────┼────────────┼───────┤
│       │    src/core/ (shared)   │       │
│  ┌────┴─────────────────────────┴────┐  │
│  │ session-init │ skill-matcher      │  │
│  │ tool-tracking│ persistence-logic  │  │
│  │ cleanup      │ session-summary    │  │
│  │ pre-compact  │ aide-client        │  │
│  └───────────────┬───────────────────┘  │
├──────────────────┼──────────────────────┤
│            aide binary (CLI)            │
│  ┌───────────────┼───────────────────┐  │
│  │ state │ memory │ session │ mcp    │  │
│  └───────────────────────────────────┘  │
└─────────────────────────────────────────┘
```

## Troubleshooting

### MCP Tools Not Available Immediately

**This is normal!** On first use (or after plugin updates), the aide binary (62 MB) downloads automatically in the background. This takes 20-30 seconds, after which tools become available.

**Why this is good:**

- ✅ Automatic updates - `@latest` in your config means you always get the newest version
- ✅ No manual binary installation - completely hands-off
- ✅ Cached after first download - subsequent startups are instant

**Verify download progress:** Check OpenCode logs at `~/.local/share/opencode/log/` for:

```
[aide] Downloading... X/62.1 MB
[aide] ✓ Binary installed successfully
aide MCP server starting
```

### If Tools Never Appear

Check if Bun is installed:

```bash
bun --version  # Should show v1.x.x
```

The published package requires Bun (uses `#!/usr/bin/env bun` shebang). Install from https://bun.sh if needed.`

## Environment Variables

| Variable             | Default | Description                                     |
| -------------------- | ------- | ----------------------------------------------- |
| `AIDE_DEBUG`         | unset   | Set to `1` for debug logging to `.aide/_logs/`  |
| `AIDE_FORCE_INIT`    | unset   | Set to `1` to initialize in non-git directories |
| `AIDE_CONTEXT_INJECTION_ENABLED` | `1` | Set to `0` to stop adding project knowledge to sessions and subagents automatically. |
| `AIDE_CONTEXT_DISCLOSURE_MODE` | `complete` | Set to `progressive` to receive a project brief and later updates. |
| `AIDE_CONTEXT_INJECTION_TOKEN_BUDGET` | `8000` | Set the estimated token budget for injected context. Zero disables AIDE’s limit. |
| `AIDE_CONTEXT_INCLUDE_CODEBASE_MAP` | `1` | Set to `0` to omit the codebase map. |

Set these variables in the shell that launches OpenCode. The [context settings](../../docs/manual/getting-started/configuration.md#context-settings) also support project and global configuration files and older environment variable names.
