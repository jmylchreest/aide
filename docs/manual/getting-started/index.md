# Getting Started

Install AIDE for your harness, start a fresh session in your project and **work as usual**. You can use your own words from the first prompt.

## Install AIDE

Choose the application you use to run your coding agent.

- [Claude Code](./claude-code.md) · Install from the plugin marketplace.
- [Google Antigravity](./antigravity.md) · Install the native plugin or configure hooks, MCP, and skills.
- [Codex CLI](./codex.md) · Install the plugin and register the hooks.
- [OpenCode](./opencode.md) · Install the plugin with the package installer.
- [Pi](./pi.md) · Install the extension, MCP server and skills as one Pi package.

## Let AIDE manage memory

**AIDE works best when you turn off your harness’s automatic memory.** If both systems remember the same fact, your agent can receive it twice or see conflicting versions after you update it.

Keep your project instructions in `AGENTS.md` or `CLAUDE.md`. You can leave existing memories in place. If you edit a configuration file, merge the setting into the existing section and keep your other settings.

### Claude Code

Run `/memory` and switch **Auto memory** off. To apply the change to just one project, set `"autoMemoryEnabled": false` in that project’s `.claude/settings.local.json`. See [Claude Code’s memory settings](https://code.claude.com/docs/en/memory#enable-or-disable-auto-memory).

### Google Antigravity

Disabling native memory is a personal configuration choice. AIDE never modifies your Antigravity memory or Knowledge settings automatically:

- **Antigravity IDE:** Open **Settings** (`Cmd+,` / `Ctrl+,`), go to **Agent Settings** (or **History**), and turn **Knowledge** off so background Knowledge Items are not generated or injected alongside AIDE’s memories and decisions. Existing items under `~/.gemini/antigravity/knowledge/` remain intact.
- **Antigravity CLI (`agy`) & Antigravity App:** Conversations do not mine cross-chat memories in the background. Keep standing repository rules in `AGENTS.md` or `GEMINI.md` as usual, and use AIDE’s `memory`, `memorise`, `recall`, `forget`, and `decide` skills for cross-session memory and decisions.

### Codex CLI

If [Codex memories](https://developers.openai.com/codex/memories/) are already off, you’re done. Otherwise, set `memories` to `false` under the existing `[features]` heading in `~/.codex/config.toml`. Leave AIDE’s hooks enabled.

```toml
[features]
memories = false
```

### OpenCode

If your version supports the experimental `home_memory` flag, turn off home memory in `~/.config/opencode/opencode.json`. Skip this setting if your version doesn’t recognise it.

```json
{
  "experimental": {
    "home_memory": false
  }
}
```

If you installed a separate memory plugin, remove its entry from the `plugin` list in your [OpenCode configuration](https://opencode.ai/docs/config/). Keep the AIDE plugin enabled. The [configuration schema](https://opencode.ai/config.json) lists the available flags.

## Your first task

Pick a real change. If you have a bug to fix, describe what went wrong and what you expected. For example, you could ask your agent to investigate before editing.

> Yesterday’s orders are missing from the CSV export. Trace how the date filter works and show me where an order could get dropped.

As you work, a few requests are worth knowing.

| When you want to… | Try asking your agent to… |
| --- | --- |
| Keep future changes consistent | [Record a decision](../features/decisions.md) and explain why you chose it. |
| Save a useful discovery for next time | [Remember](../features/memory.md) how to reproduce the bug. |
| Check a patch before merging | [Review the change](../skills/built-in.md#review) against the project’s decisions. |
| Make sense of existing warnings | [Assess findings](../skills/built-in.md#assess-findings) and explain which ones need attention. |

## Bring your preferences with you

Use [AIDE Loom](../features/loom.md) if you often repeat the same instructions across projects. Once you’ve [enabled Loom](../features/loom.md#try-a-personal-preference), you can ask your agent to save a personal preference.

> I like short reviews, especially when I’m reading on my phone.

That’s a personal memory. If you want a standing instruction, say what the agent should do.

> When reviewing code for me, always lead with the biggest risk.

You can also [add team guidance](../features/loom.md#configure-sources) from files you already maintain.

## Share project decisions

Want teammates to pick up the same project rules after pulling your changes? [Share the decision log through Git](../features/decisions.md#sharing-via-git). Lefthook can export decisions before each commit, and one project setting enables automatic import at the start of a new session.

## Explore further

See [example prompts](../intro.md#decisions-and-memories) for the same export task, [explore an existing codebase](./existing-project.md) or [set up a new project](./new-project.md).

For a custom setup, see [Configuration](./configuration.md), [From Source](./from-source.md) and [Platform Comparison](../reference/platform-comparison.md).
