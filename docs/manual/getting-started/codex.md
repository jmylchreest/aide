# Codex CLI

## Install from the release catalog

The promoted catalog bundles the Codex MCP server, skills and hooks together.
Use this route with a Codex version that supports plugin hooks. We exercised
0.180.0. Use the `marketplace` branch rather than the repository's default branch so Codex gets the tested hook bundle.

```bash
codex plugin marketplace add jmylchreest/aide --ref marketplace
codex plugin add aide@aide
codex plugin list --json
```

Restart Codex and review the commands and sources in `/hooks`. Approve only
the commands you trust. Registration and trust are separate. AIDE leaves
your trust choices alone. Both MCP and hooks invoke one exact npm version.
The bundled session-start handler requests an 8,000-token ceiling. A lower
project budget can reduce the context that AIDE sends.

If the name `aide` is already registered, check its source first. Updating an
existing marketplace keeps its source. Record your custom settings before
removing old loose hooks or standalone MCP entries. Review both user and
project scope, including inline TOML hooks. Keep one active registration
per handler. The installer refuses conflicting standalone settings when it
detects a bundled installation. Older installations without bundled hooks
can keep using the standalone route.

Refresh the marketplace using `codex plugin marketplace upgrade`. Review
changed commands and restart all sessions sharing the project. See
[Upgrades and running versions](./upgrading.md).

### Move to the 0.4.5 catalog

First check that the [release catalog](https://github.com/jmylchreest/aide/tree/marketplace)
shows the expected version. Back up `config.toml` and `hooks.json` in your Codex
home and the project's `.codex` directory. Exit other Codex sessions and restore
production settings if you were testing a development checkout.

1. Run `codex plugin marketplace list`, `codex plugin list --json` and
   `codex mcp list`. Check which source owns the installed plugin and AIDE
   server. If the marketplace already tracks `marketplace` and you have no
   loose AIDE registrations, refresh it and skip to step 4.
2. For each standalone installation, run
   `bunx --bun --package @jmylchreest/aide-plugin@0.4.5 aide-plugin uninstall --platform codex`.
   Append `--project` in the project directory for project settings. This
   removes managed entries in the selected scope. Review inline TOML hooks,
   custom commands, manual pins and overrides separately. If you explicitly
   disabled the plugin's AIDE MCP server while using standalone MCP, re-enable
   it when switching to the bundled server.
3. If the old `aide` marketplace points at a different branch or local
   checkout, remove the old plugin with `codex plugin remove aide@aide`
   and remove that source with `codex plugin marketplace remove aide`.
   Check that no other installed plugins use that source first. Run the
   release catalog installation commands above.
4. Start a fresh session. Review the source and pinned version of the 19 AIDE
   commands in `/hooks`. Approve those you trust. Check that each appears
   once, and that `codex mcp list` shows one active AIDE server. Check the
   project root and client and daemon versions with `instance_info`.

To keep a standalone installation, leave the bundled plugin disabled and run
`bunx --bun --package @jmylchreest/aide-plugin@0.4.5 aide-plugin install --platform codex`
in the original scope. Review updated commands as in step 4. If you need to
roll back, restore the backed-up settings and the corresponding plugin version
together, then restart all hosts sharing the project.

### Fix `invalid transport` in `mcp_servers.aide`

If `codex plugin marketplace list` works outside the repository but fails inside it, inspect the project's `.codex/config.toml`. Codex merges TOML settings before loading plugins. A project `[mcp_servers.aide.env]` table can extend a user-level `[mcp_servers.aide]` with a `command`, but it cannot inherit a transport from the marketplace plugin or pass environment variables to an HTTP server.

Back up the project file. If the orphaned table only sets `AIDE_CODE_WATCH = "1"` and `AIDE_CODE_WATCH_DELAY = "30s"`, remove that table and its two entries. Those values are the defaults. Preserve any other tables. For custom values, move them to the appropriate [AIDE configuration](./configuration.md) or the launching environment first. Do not add a second MCP server to work around the error.

Run `codex plugin marketplace list` again from the project. Confirm `codex mcp list` shows one AIDE server. After changing installation sources, review the new hooks in `/hooks`.

### Repair a legacy installation

Exit 126 can occur when an unversioned `bunx` command selects a local
workspace script whose executable bit is unset. Making the file executable
can leave it pointing at a different build. To inspect the registrations
from this checkout, use `bun scripts/dev-toggle.ts doctor --platform codex`.

For an older plugin that supplies MCP and has **no bundled hooks**, run the
updated installer for the selected release. A developer testing the fix in
this checkout can run `bun src/cli/index.ts install --platform codex` after
confirming the checkout's version is available on npm. This writes user
settings. Use `--project` for project scope. The installer replaces managed
bare commands, fills missing handlers and removes a redundant managed MCP
registration. It leaves custom launchers and direct user pins alone.
A legacy marketplace manifest can still select `@latest` for MCP. Move to
the promoted catalog to keep the plugin, hooks and MCP pinned together.

If the plugin already bundles hooks, first review the standalone installation
and remove its managed entries with `uninstall --platform codex` in that
scope. Keep your own custom hooks and review trust after restarting Codex.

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

For a bundled installation, test a fresh profile. This keeps your marketplace
and hook trust settings separate.

```bash
profile="$(mktemp -d)/codex"
bun scripts/dev-toggle.ts dev --platform codex --profile "$profile"
bun "$profile/codex.mjs"
```

The profile includes a test project, binary, hooks and skills. Review
`/hooks` in the test session. Exit that session to return to the normal
installation. To switch an existing standalone configuration in place, use
the following commands from the owning checkout.

```bash
bun scripts/dev-toggle.ts doctor --platform codex
bun scripts/dev-toggle.ts dev --platform codex --scope user
bun scripts/dev-toggle.ts prod --platform codex --scope user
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
setup, select a verified target explicitly using `prod --platform codex --version latest` or a stable version such as `--version 0.4.4`. Direct user pins and custom commands require manual review.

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

The all-platform toggle also selects the dashboard build in user scope. Dev mode builds aide-web's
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
- Sandboxed shell commands and hooks cannot reach the aide daemon unless `network_access = true` is set (see [Sandboxed Shells and the aide Daemon](#sandboxed-shells-and-the-aide-daemon))
