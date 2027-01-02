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

OpenCode and Bun manage their own caches. The installer pins both entries to
the release that ran it. The plugin also pins its six platform dependencies
to that version. OpenCode V2 skips exact revisions on automatic updates.
Use the installer to upgrade the plugin and its MCP command together.

For a custom MCP launcher, use `--no-mcp` to keep its command. The installer
also checks for conflicting AIDE entries in other config layers, including
ancestor and `.opencode` files and JSONC. It reports the conflicting path
before writing. Keep one active registration in the scope you want to manage.
The installer only writes the selected `opencode.json` file.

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
- **Prompt hooks** for matched skills, decisions, memories and guidance. The first prompt carries the current records. Later prompts carry only changes and removals. V1 adds a synthetic text part. V2 adds context to the assembled model messages through `session.context` and keeps the saved prompt intact.
- **Slash commands** for skill activation (`/aide:memorise`, `/aide:recall`, etc.)
- **Tool hooks** for tool tracking, retrieval hints and output pruning
- **Session-based tracking** for observational agent lifecycle
- **MCP server** for all 32 tools

On OpenCode 2.x, failed tool calls are recorded too, and autopilot keeps the
same run going instead of re-prompting after the agent stops.

## Local development

For an isolated run with either major version, put that host first on PATH.
Use a fresh profile after changing source.

```bash
profile="$(mktemp -d)/opencode"
bun scripts/dev-toggle.ts dev --platform opencode --profile "$profile"
bun "$profile/opencode.mjs"
```

The launcher starts in a test project and uses a private HOME and XDG
directories. It clears inherited OpenCode config overrides. For in-place
testing use `--platform opencode` with `--scope user` or `--scope project`.

Run `./aide-dev-toggle.sh dev` from the source checkout to use local builds
across installed hosts. Keep `opencode.json.aide-dev.json` beside each affected
config until you run `./aide-dev-toggle.sh prod`. It records the checkout and
AIDE package pins so you can restore them even if the checkout disappears.
Switching back preserves newer published pins and custom MCP commands.
V1 loads the checkout's `src/opencode/index.ts`. V2 loads the generated
package directory. Both launch the checkout binary directly for MCP.
Restart OpenCode after switching.

Return to production before running the installer. If an older snapshot
has floating versions or the pins are missing, use
`./aide-dev-toggle.sh prod --version latest` or supply an exact published
release. The toggle restores exact pins and leaves custom commands intact.
A `mixed` status indicates different versions or launch modes. Check both
entries before choosing a release.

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
