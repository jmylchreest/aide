# Architecture

AIDE’s shared core handles project context, tool checks and task tracking. An adapter translates events from each harness into calls to that core.

## System Overview

```
+------------------------------------------------------------------+
|  Coding agent and harness                                        |
+------------------------------------------------------------------+
          |                              |
  +----------------+            +----------------+
  | Command hooks  |            | Plugin API     |
  | Claude / Codex |            | OpenCode       |
  | Antigravity    |            | (src/opencode/)|
  | (src/hooks/,   |            +----------------+
  |  src/cli/)     |
  +----------------+
          |                              |
  +--------------------------------------------------+
  |  Shared Core (src/core/)                         |
  |  session-init, skill-matcher, tool-tracking,     |
  |  tool-enforcement, persistence-logic,            |
  |  session-summary, mcp-sync, write-guard,         |
  |  comment-checker, ...                            |
  +--------------------------------------------------+
          |
  +--------------------------------------------------+
  |  aide binary (Go)                                |
  |  MCP server, BBolt storage, Bleve search,        |
  |  tree-sitter code indexing, static analysis,     |
  |  file watcher, gRPC multiplexing                 |
  +--------------------------------------------------+
```

## Key Principles

### MCP Reads, Hooks Write

AIDE follows a clear separation of concerns:

| Component     | Purpose                                     | Examples                                                    |
| ------------- | ------------------------------------------- | ----------------------------------------------------------- |
| **MCP Tools** | Read state, search, inter-agent messaging   | `memory_search`, `code_search`, `state_get`, `message_send` |
| **Hooks**     | Write state, detect keywords, enforce rules | Session start, keyword detection, tool enforcement          |

This prevents conflicts because the LLM reads via MCP while hooks update state in response to lifecycle events.

### Shared Core

The shared core (`src/core/`) contains all platform-agnostic logic:

- **Session init**\
  Memory injection, decision loading, state setup
- **Skill matcher**\
  Fuzzy trigger matching against user prompts
- **Tool tracking**\
  Monitors which tools are used per session
- **Tool enforcement**\
  Restricts tools based on agent role (swarm mode)
- **Write guard**\
  Prevents `Write` tool from overwriting existing files
- **Comment checker**\
  Detects excessive AI-generated comments
- **Session summary**\
  Captures end-of-session summaries automatically
- **MCP sync**\
  Cross-assistant MCP server configuration synchronization

### Platform Adapters

The command hook adapter (`src/hooks/`) receives events such as `PreToolUse` and `Stop`. The plugin adapter (`src/opencode/`) handles events in the harness process. Both call the shared core. See [Hooks](hooks.md) for the events each harness supplies.

## Cross-Assistant MCP Sync

At session start, AIDE reads server definitions from its own configuration and the supported harness configurations. It merges the definitions and writes them to the active harness. Supported files include `~/.claude.json` and `.mcp.json`, `~/.gemini/config/mcp_config.json`, `.codex/config.toml`, `opencode.json` and AIDE’s `.aide/config/mcp.json`.

A journal (`.aide/config/mcp-sync.journal.json`) tracks intentional deletions so removed servers aren't re-imported on the next sync.

MCP sync is disabled by default so starting a session does not read or rewrite other assistants' MCP configuration files or sync journals. Set `AIDE_MCP_SYNC=1` (or `true`, `on`, `yes`) in the environment before launching the assistant to opt in. Unset values and falsy values such as `AIDE_MCP_SYNC=0` leave sync disabled. When disabled, both the session-start hook and the OpenCode engine skip the sync step entirely; existing server definitions, canonical configuration and sync journals are left untouched. AIDE's own MCP registration and tool access work independently of sync.

## The aide Binary

The Go binary (`aide`) provides the heavy-lifting backend:

| Component       | Technology          | Purpose                                         |
| --------------- | ------------------- | ----------------------------------------------- |
| MCP Server      | JSON-RPC over stdio | Exposes 32 tools to the AI                      |
| Storage         | BBolt (embedded)    | Key-value store for all data                    |
| Search          | Bleve (embedded)    | Full-text search with fuzzy matching            |
| Code Indexing   | tree-sitter         | Fast symbol extraction across languages         |
| Static Analysis | Custom analysers    | Complexity, coupling, secrets, clones, security |
| Survey          | BoltDB + Bleve      | Codebase structure, entry points, churn         |
| File Watcher    | fsnotify            | Auto re-index and re-analyse on changes         |
| gRPC            | Multiplexed daemon  | Shared process for multiple sessions            |

The binary is automatically downloaded when the plugin is installed. It self-upgrades via `aide upgrade`.
