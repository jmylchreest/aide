# Codex CLI

## Recommended: Codex Plugin

Requires Codex ≥ 0.144.

```bash
codex plugin marketplace add jmylchreest/aide
codex plugin add aide@aide
bunx @jmylchreest/aide-plugin@latest install --platform codex   # hooks only
```

Codex uses aide's native `.codex-plugin/plugin.json` manifest. The plugin provides:

- **MCP server**\
  all aide tools, registered from the plugin manifest
- **Skills**\
  discovered from the plugin, namespaced `aide:<name>`

The final step generates `~/.codex/hooks.json` and enables the `[features].hooks` flag. Codex does not support plugin-shipped hooks, so lifecycle hooks (context injection, skill matching, tool tracking, persistence) must be registered directly. The installer detects a plugin-managed setup and manages only hooks. It also cleans up any redundant MCP entry or skill copies left by a previous standalone install.

Update the plugin with:

```bash
codex plugin marketplace upgrade
```

The MCP runtime comes from the latest published npm package, which can differ
from the marketplace version if release publication failed. See
[Upgrades and running versions](./upgrading.md) for diagnosis and restarting
multiple sessions that share a project.

## Invoking Skills

Codex never creates per-skill slash commands (`/aide:test` will not work). Instead:

- Type `$` in the composer to mention a skill explicitly (e.g. `$assess-findings`)
- Type `/skills` to open the skill picker
- Describe the task in plain language. Codex selects a matching skill implicitly, and aide's `skill-injector` hook independently injects matching skill content

## Standalone Install (no plugin)

For Codex versions without plugin support:

```bash
bunx @jmylchreest/aide-plugin@latest install --platform codex
```

This configures everything directly: the MCP server in `~/.codex/config.toml`, lifecycle hooks in `~/.codex/hooks.json`, and skill copies in `~/.agents/skills/`. Skill copies are tracked in a manifest so re-installs update them and uninstall removes only aide's. Use `--project` for project-level config.

Re-running the installer also repairs stale entries whose commands no longer resolve (for example, after removing a global `aide-plugin` install).

## Check Status

```bash
bunx @jmylchreest/aide-plugin@latest status --platform codex
```

## Local Development Builds

From an aide checkout with dependencies installed (`bun install`), use the same
toggle as OpenCode and Claude Code:

```bash
./aide-dev-toggle.sh status
./aide-dev-toggle.sh dev
./aide-dev-toggle.sh prod
./aide-dev-toggle.sh       # toggle when installed platforms agree
```

Dev mode builds the local Go binary and switches configured Codex installations
to `bin/aide` and local TypeScript hooks. It disables the marketplace plugin's
MCP entry while preserving the plugin and its installed skills. Skill discovery
remains managed by the installer. Re-run `dev` after changing Go code; hooks run
directly from source.

When both user and project installations exist, user configuration owns the dev
hooks. The project keeps its MCP selection and unrelated hooks, but removes its
aide hook registrations so Codex does not run the same source hook twice.
Project-only installations keep project hooks. `status` reports overlapping
user/project aide registrations; the toggle does not hide repeated events in
the telemetry or suppress legitimate repeated calls at runtime.

Prod mode restores the saved MCP entry, aide hooks and plugin MCP enablement.
Older snapshots can also restore skill copies changed by an earlier toggle.
Unrelated MCP servers, hooks, and config settings are preserved, including
changes made while dev mode was active. User-owned skills are left alone.
Restoration can bring back an originally overlapping hook setup; `status`
reports it so the installation scopes can be corrected deliberately. Separate
user/project installer invocations remain scoped to their requested location.
For older installs already pointing at this checkout without a saved production
setup, local MCP and hook commands switch to the published npm package.

The toggle checks both `~/.codex` (or `CODEX_HOME`) and the checkout's `.codex`
directory, skipping installations without aide. Restoration data lives in
`aide-dev-toggle/` under each affected config directory; keep it until switching
back to prod. Restart Codex after switching. Any existing aide daemon must also
exit before a new session can start it with the selected build.

If you deleted the development checkout, run `./aide-dev-toggle.sh prod`
from a fresh checkout to restore your saved settings, or run it with `dev`
to use the new checkout. If the original checkout still exists, switch to
production there first. The toggle leaves an independently installed
`.aide/bin/aide` in place.

The same toggle also selects the dashboard build. Dev mode builds aide-web's
frontend and Go server, then records the local binary in
`~/.aide/dashboard-dev.path`. `aide dashboard` uses that selection; prod removes
it and returns to the published dashboard beside the running aide binary.
Downloads and upgrades never overwrite the selected local build. Restart the
dashboard after switching; the header and `aide-web version` identify its build.
With an older system aide that predates this selector, launch through the newly
built `./bin/aide dashboard` in the checkout.

## Sandboxed Shells and the aide Daemon

aide's daemon is the MCP server process itself: the first `aide mcp` in a project owns the stores and listens on `.aide/aide.sock`; every other aide process (CLI commands, hooks, later MCP servers) attaches to it over that socket.

Codex spawns MCP servers **outside** its sandbox, so the aide MCP tools always work. But shell commands and hooks run **inside** the sandbox, which denies socket `connect()` (`EPERM`) under the default `workspace-write` policy. The result: the MCP side of aide is fully live while any `aide` CLI invocation in the same session cannot reach it.

- `aide status` reports `Server: unreachable` when the socket exists but the shell sandbox blocks `connect()`
- CLI commands that need the daemon (and hooks such as tool-call observation) fail fast with an error explaining the sandbox denial, instead of stalling on the daemon's store locks until the hook budget expires

To let sandboxed commands reach the daemon, enable network access for the workspace-write sandbox in `~/.codex/config.toml`:

```toml
sandbox_mode = "workspace-write"

[sandbox_workspace_write]
network_access = true
```

Or as a one-off:

```bash
codex -c sandbox_mode="workspace-write" -c sandbox_workspace_write.network_access=true
```

Note this lifts the sandbox's *entire* network restriction for shell commands (outbound internet included, and `CODEX_SANDBOX_NETWORK_DISABLED` is no longer set). Codex offers no narrower "unix sockets only" carve-out. If you prefer to keep the network sealed, aide degrades gracefully: MCP tools keep working, and only sandboxed CLI/hook invocations are skipped.

## Uninstall

```bash
bunx @jmylchreest/aide-plugin@latest uninstall --platform codex
codex plugin remove aide@aide
```

## Limitations vs Claude Code

- aide registers `SubagentStart`, `PreCompact`, and `PostCompact` for context attribution. Refresh existing hook configuration after upgrading; rebuilding alone does not add these registrations.
- aide's generated configuration currently folds cleanup into `Stop`; it does not yet register Codex's `SubagentStop` or `SessionEnd` events.
- HUD is file-based only (no native status line)
- Sandboxed shell commands and hooks cannot reach the aide daemon unless `network_access = true` is set (see [Sandboxed Shells and the aide Daemon](#sandboxed-shells-and-the-aide-daemon))
