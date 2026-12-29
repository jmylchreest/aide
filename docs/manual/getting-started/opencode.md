# OpenCode

## Supported Versions

One package supports both OpenCode plugin APIs:

| OpenCode | Plugin API | Status |
| --- | --- | --- |
| 2.x (`@opencode/cli`) | `Plugin.define` domains | Supported (tested on 2.4.3) |
| 1.18.29 and later (`opencode-ai`) | V1 `server` hooks | Supported (tested on 1.18.35, 1.19.6) |
| older than 1.18.29 | V1 | Upgrade OpenCode to use this plugin release |

The install command writes the same config for both; OpenCode 2.x reads it as is.
`status` shows which version you have and which API it uses.

## From npm

```bash
bunx @jmylchreest/aide-plugin@latest install
```

This modifies your `opencode.json` to register the aide plugin and MCP server. Skills become available as `/aide:*` slash commands.

The install writes an **exact version pin** into both entries:

```json
{
  "plugin": ["@jmylchreest/aide-plugin@0.1.13"],
  "mcp": {
    "aide": {
      "type": "local",
      "command": ["bunx", "-y", "@jmylchreest/aide-plugin@0.1.13", "mcp"],
      "enabled": true
    }
  }
}
```

The pin is deliberate, and it is what makes upgrades work. OpenCode caches a
plugin install in a directory keyed by the spec string and reuses it if it
exists, so an unpinned entry is installed once and then never updated again,
however many releases go by. `bunx <name>` behaves the same way for the MCP
server. Changing the pin changes the cache key, which is what triggers a real
reinstall; it also keeps the plugin, the MCP server and the bundled Go binary
(shipped as a per-platform npm package) on one matching version.

## Upgrade

```bash
bunx @jmylchreest/aide-plugin@latest install
```

Re-running install with `@latest` fetches the newest package and re-pins both
entries to it. OpenCode installs the new version on its next start.

## Check Status

```bash
bunx @jmylchreest/aide-plugin@latest status
```

Reports the pinned version and flags a config that is unpinned or behind.

## Reinstall

```bash
bunx @jmylchreest/aide-plugin@latest uninstall && bunx @jmylchreest/aide-plugin@latest install
```

## How It Works

OpenCode sends the existing conversation with each model request. AIDE keeps its system instructions stable between compactions so a prefix cache can reuse earlier work.

- **System prompt** with stable startup instructions, recent session history and the code map
- **Prompt hooks** for matched skills, decisions, memories and guidance. The first prompt carries the current records. Later prompts carry only changes and removals. V1 adds a synthetic text part. V2 appends instructions to the submitted text, so they can appear in the saved prompt.
- **Slash commands** for skill activation (`/aide:memorise`, `/aide:recall`, etc.)
- **Tool hooks** for tool tracking, retrieval hints and output pruning
- **Session-based tracking** for observational agent lifecycle
- **MCP server** for all 32 tools

On OpenCode 2.x, failed tool calls are recorded too, and autopilot keeps the
same run going instead of re-prompting after the agent stops.

## Local development

Run `./aide-dev-toggle.sh dev` from the source checkout to use local builds
across installed hosts. Keep `opencode.json.aide-dev.json` beside each affected
config until you run `./aide-dev-toggle.sh prod`. It records the checkout and
AIDE package pins so you can restore them even if the checkout disappears.
Switching back preserves newer published pins and custom MCP commands.
Restart OpenCode after switching.

When moving between worktrees, run `./aide-dev-toggle.sh status` to find the
checkout that owns the saved settings. Run `./aide-dev-toggle.sh prod` there,
then `./aide-dev-toggle.sh dev` in the new worktree. If another checkout still
owns dev mode, the toggle prints both commands and leaves the settings alone.

## Debugging

Set `AIDE_DEBUG=1` (or `touch .aide/.debug` in the project) and every OpenCode
hook aide handles writes a line to `.aide/_logs/debug.log`, tagged
`opencode-v1` or `opencode-v2`. OpenCode 2.x gives plugins no log API, so this
file is where aide's OpenCode 2.x messages go.

See the [Platform Comparison](/docs/reference/platform-comparison) for detailed differences between Claude Code and OpenCode support.
