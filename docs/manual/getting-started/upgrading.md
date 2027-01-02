# Upgrades and running versions

Start by identifying which host owns your installation. A marketplace can install
hooks and skills, npm can supply the executable, and an older process can still
own the project's stores. Check both the installed release and the running
processes before changing anything.

- [Choose the upgrade command](#upgrade-the-distribution-you-use).
- [Test a candidate in isolation](#rehearse-plugin-upgrades-without-publishing).
- [Identify the running version](#find-the-version-actually-serving-requests).
- [Reconnect all sessions](#multiple-sessions-in-one-project).

## AIDE 0.4.6: Pi and OpenCode

[Pi](./pi.md) 1.12.0 or newer can load AIDE from npm. If you tested the Git package, run `pi remove git:github.com/jmylchreest/aide` before `pi install npm:@jmylchreest/aide-plugin`. For a pinned Git source use the exact source shown by `pi list`. Add `-l` to both commands for a project installation. If you used the development toggle, run `./aide-dev-toggle.sh prod --platform pi` from the owning checkout first. Restart Pi and check `/mcp`.

OpenCode V2 now restores AIDE context after successful compaction without replaying a previous checkpoint while another compaction is pending. Rerun the [OpenCode installer](./opencode.md) in the original scope to update its pinned version.

## AIDE HUD and statusline retired

The AIDE HUD renderer, wrapper script (`scripts/aide-hud.ts`), and `hud` configuration block have been retired. Session startup no longer installs or refreshes `~/.claude/bin/aide-hud.ts` or `~/.claude/bin/aide-hud.path`, and automatically removes those files when they carry an AIDE-managed marker. User-written files at `~/.claude/bin/aide-hud.ts` without an AIDE marker are left untouched.

Session state, tool statistics, usage accounting, and partial memory capture continue to work independently of the HUD. Use `aide status` or the web dashboard to inspect live project state.

If you previously configured AIDE's status line, remove the `statusLine` entry pointing to `aide-hud.ts` from `~/.claude/settings.json` (Claude Code) or `~/.gemini/antigravity-cli/settings.json` (Antigravity CLI) so the assistant does not invoke a deleted script. Custom `statusLine` commands pointing at other scripts are not touched and continue to work.

## Cross-assistant MCP sync is now opt-in

Starting an AIDE session no longer runs cross-assistant MCP sync by default in either the session-start hook or the OpenCode engine. AIDE's own MCP server registration and tools continue to work without it.

Previously synced server entries in assistant configuration files, `~/.aide/config/mcp.json`, `.aide/config/mcp.json` and `mcp-sync.journal.json` files are left untouched on upgrade. Remove any entries you no longer want directly in the assistant configuration files. To re-enable automatic sync, set `AIDE_MCP_SYNC=1` in the shell that launches your assistant.

## Moving from 0.4.1 to 0.4.2

AIDE 0.4.2 adds native Google Antigravity plugin, hook adapter, and MCP integration, annotates read-only MCP tools with `ReadOnlyHint: true`, switches bundled skills and subagent context to bare canonical MCP tool names, removes remaining `| head` pipes from `build-fix` and `semgrep` skills, and prevents short single-word skill triggers such as `slow` from fuzzy-matching unrelated words such as `show`.

Update the plugin and CLI binary together, then restart your assistant and any running project daemon. Antigravity users can follow the [Antigravity setup guide](antigravity.md).

## Moving from 0.4.0 to 0.4.1

AIDE now recognises the GitHub Actions permission `id-token: write` in workflows and blueprint decisions. If a commit failed while exporting the GitHub Actions blueprint, update the CLI and retry the commit with the export hook enabled. Restart the project daemon to use the same scanner for `aide secrets audit`.

## Moving from 0.3.0 to 0.4.0

### Finish active claims before upgrading

AIDE workers now need the private token from a successful claim to complete that task. Earlier claims have no token. Pause dispatch and finish active claims with the current workers before replacing any component.

1. Stop the workers and project daemon. Include clients that open the store directly.
2. Upgrade the plugin, CLI, daemon and workers together. Restart the daemon and reconnect assistant sessions.
3. Run `aide doctor` and check `aide task list --json` before resuming dispatch. If a claim predates tokens, reconcile its effects with the coordinator and create a replacement task for any remaining work.

For ordinary tasks, set `id` to the task ID and `agent` to the worker name. Capture the token privately and keep it in the same shell until completion.

```bash
token=$(aide task claim "$id" --agent="$agent" --token-only) || exit 1
# After the assigned work succeeds, set result to the completion summary.
AIDE_CLAIM_TOKEN="$token" aide task complete "$id" --result="$result" || exit 1
unset token
```

For [released dependent tasks](../reference/cli.md#verified-dependent-tasks), include the verification and checkout fields in the claim. MCP workers pass `claim_token` from `task_claim` to `task_complete`. See [completion and retries](../reference/cli.md#completion-and-retries) for timeout recovery and downgrade precautions.

### Check existing records and choose testing guidance

Run `aide secrets audit` to check existing records for suspected credentials. The audit leaves stored content unchanged. Review any flagged records before sharing them.

The new `testing-plan`, `test-audit` and `test-journey` skills are available on demand. To adopt the shared testing guidance in your own project, run `aide blueprint import testing-core`. Choose [specialist testing blueprints](../features/blueprints.md#testing) separately.

## Moving from 0.2.5 to 0.3.0

Update the plugin and its executable together, then restart the assistant and any older project daemon. Reopen the dashboard so it can use the new session and worktree data. Older sessions may lack request IDs, prices or tool links.

Run `aide doctor` in the checkout to inspect the active setup. Use `aide doctor --list` to see checks and supported repairs. Review a finding before running a targeted fix such as `aide doctor --check binary --fix`. See [Doctor](../reference/cli.md#doctor).

AIDE no longer injects model-tier recommendations. Select the model and effort in your assistant. Eco mode has been removed because it did not change how the assistant ran.

## Upgrade the distribution you use

For the first upgrade to 0.4.5, follow the
[release instructions](https://github.com/jmylchreest/aide/releases/tag/v0.4.5).
The [Codex catalog migration](./codex.md#move-to-the-045-catalog) covers
older plugins that relied on standalone hooks.

Use the same installation source and scope as the original install. After an
upgrade, restart the host and check AIDE's `instance_info` tool. A successful
package install only establishes which files are on disk.

| Installation | How to upgrade |
| --- | --- |
| [Claude Code](./claude-code.md) | Run `claude plugin marketplace update aide`, then `claude plugin update aide@aide`. The marketplace provides the hooks, skills and MCP wrapper. |
| [Codex marketplace](./codex.md) | Refresh the registered marketplace and update its plugin. If you cloned a local catalog, fast-forward that clone first. Review the active sources and trust decisions in `/hooks`. |
| [Pi](./pi.md) | Run `pi update --extensions` and restart Pi. Exact versions, tags and commits remain pinned. |
| OpenCode [V1 or V2](./opencode.md) | Run `bunx @jmylchreest/aide-plugin@latest install --platform opencode`. Use the installed host version to check which configuration it loads. |
| [Antigravity](./antigravity.md) native plugin | Update the native plugin from its original source. Check `agy plugin list` and the [Antigravity guide](./antigravity.md). |
| Codex or Antigravity standalone | Run `bunx @jmylchreest/aide-plugin@latest install --platform codex` or substitute `antigravity`. Append `--project` for a project installation. |
| Standalone executable | Run `aide upgrade` for that executable only. Development builds and files under `node_modules` support `aide upgrade --check`. Rebuild the checkout or use the owning installer to replace them. |

### Marketplace and standalone installs

After the first successful release promotion, use the `marketplace` branch
of [jmylchreest/aide](https://github.com/jmylchreest/aide) for the release
catalog. To inspect or test a local copy, use the following commands.

```bash
git clone --branch marketplace --single-branch https://github.com/jmylchreest/aide.git aide-marketplace
git -C aide-marketplace log -1 --oneline
```

Update a local copy with `git -C aide-marketplace pull --ff-only` before
refreshing the host. Keep the directory available while your host uses it.

The release catalog supplies Codex with bundled hooks and MCP commands pinned
to the same npm version. Confirm the plugin is enabled, inspect `/hooks` and
approve the hooks you trust. Keep a single owner for each handler. A legacy
Codex marketplace install may instead use the repository manifest's
`@latest` MCP command plus separate hooks in `~/.codex/hooks.json`. Check for
duplicate registrations and preserve custom commands before migrating. Review
any standalone entries flagged by the installer before retrying.

For Claude Code and native Antigravity, the hook and MCP launchers share binary
selection. They look for a matching installed executable and can download a
missing binary from the exact GitHub release. The installer verifies the digest
in that release's `checksums.txt` before running the new binary. A missing asset,
digest mismatch or unexpected version fails the download and preserves the
previous file. Ensure the runtime dependencies and the matching binary are
cached before testing offline.

### Select a version or roll back

The npm package pins each of its six optional platform dependencies to its own
version. The installer pins managed runtime commands to the release it runs.
For a standalone or OpenCode installation, choose a published release explicitly
when you need to reproduce a previous setup. For example, to select OpenCode's
AIDE 0.4.4 release, run the following commands from the same installation scope.

```bash
bun info @jmylchreest/aide-plugin@0.4.4 version
bunx @jmylchreest/aide-plugin@0.4.4 install --platform opencode
```

Check storage compatibility and back up the project's data before a downgrade.
An older executable cannot automatically reverse data migrations. Use
`--project` for project-level settings. Stop all sessions sharing the project
before starting the selected release.

`@latest` selects npm's distribution tag. A Git tag may already exist while
npm publication is still in progress. An unversioned package name may also
select a local workspace copy. [Bun documents package execution and
caching](https://bun.com/docs/pm/bunx). A registry outage may still block a
new launch. In the Bun 1.4.4 rehearsal, a new `@latest` launch failed on HTTP
503 despite a warm cache, while already running MCP processes stayed healthy.
OpenCode's plugin loader uses a separate cache from the MCP launcher.

## Rehearse plugin upgrades without publishing

From a checkout with dependencies installed, run the isolated upgrade rehearsal.
The second command additionally uses a local Claude Code CLI and only exercises
that host.

```bash
python3 scripts/test-plugin-upgrade.py
python3 scripts/test-plugin-upgrade.py --harness claude --claude-cli
```

This developer test requires Python 3, Bun, and Go. It builds two synthetic
versions, serves npm-format packages and their runtime dependencies from a
loopback registry, and launches the legacy Codex manifest command through Bun.
It also runs OpenCode's aide installer, imports its configured plugin in a
separate npm installation, and launches its configured MCP command. Claude's
manifest launches the real wrapper and downloader, with only GitHub HTTP
transport redirected to loopback through a test preload.
All projects, caches, configuration, and stores are disposable. Nothing is
published and live installations are not upgraded.

For native loader smoke tests across all five targets, use a Linux x86-64
container engine and a binary stamped with the exact plugin release. The
initial image build fetches host tools. The test run mounts a read-only copy
of the candidate and runs with external networking disabled.

```bash
python3 scripts/test-harnesses.py --engine podman --binary /path/to/release/aide
```

Use `--engine docker` for Docker, `--host` with one of `claude`, `codex`,
`v1`, `v2` or `antigravity` for a targeted run, and `--tarball` to supply
a packed npm plugin candidate. Pass `--binary-tarball` to exercise the Linux
amd64 platform archive and compare its executable with `--binary`. Use
`--reuse-image` for local retries after the image builds. The
`Native AIDE harnesses` GitHub Actions workflow runs on relevant pull requests
and can be dispatched from a branch. Stable releases call it with the actual
release artifacts. The job exports the catalog only after development and
release checks pass on all five hosts. GitHub publishes the catalog archive
and checksums alongside the binaries. The final job fast-forwards the
`marketplace` branch after verifying publication of all seven npm packages.
The tests check loading and execution in
isolated profiles. Interactive sign-in, user approval and model conversations
remain outside their scope.

CI also runs three independent **Plugin upgrade** matrix jobs on pull requests,
pushes to main, and release workflows that call CI.

| Harness | Host path exercised in CI |
| --- | --- |
| Codex | The manifest's Bun launcher, with a fixture marketplace update. |
| OpenCode | The installer and native OpenCode 1.19.5 loader, including skills and hook binary selection. |
| Claude | Claude Code 2.1.322's native marketplace add, install, refresh and update commands, followed by the installed MCP launcher. |

Each job downloads the genuine `v0.2.1` Linux binary and verifies it against the
release's `checksums.txt`. The candidate is built from the checkout and stamped
`0.2.2`, so this regression test does not need a candidate publication. Bun and
native host versions are pinned for reproducibility. The jobs do not cancel one
another on failure and retain JSON reports and process logs as separate artifacts
for seven days. They require no model login or publishing credentials. The
existing macOS and Windows jobs separately cover binary installation and hooks.
Host setup uses npm 12.2.2 with explicit, version-specific `allowScripts` entries
for the native CLI installers. Aide's fixture packages need no install scripts.

The upgrade rehearsal checks the following transitions.

| Scenario | Expected result |
| --- | --- |
| Marketplace fixture advances before npm | The new exact launch fails. The existing 0.2.1 daemon stays available. |
| Registry advances with a warm unversioned cache | The unversioned launcher still selects 0.2.1. |
| Two pinned clients launch after publication | Both load 0.2.2 but attach to the existing 0.2.1 primary, reporting version skew. |
| Only the old primary restarts | A surviving 0.2.1 client can become primary. |
| Every session restarts | The primary and clients use 0.2.2, and stored state survives. |
| Registry returns HTTP 503 | The test records whether Bun launches its cached copy or fails the new launch; existing processes must remain healthy. |
| OpenCode publication without reinstall | Both existing pins remain at 0.2.1. |
| OpenCode installer runs at `@latest` | Plugin and MCP advance together to 0.2.2, ignoring stale inherited plugin roots and preserving user configuration. |
| OpenCode cached exact pin during HTTP 503 | The MCP command still launches 0.2.2. |
| OpenCode explicit rollback | The installer, imported plugin and restarted MCP return to 0.2.1. |
| Claude plugin arrives before its binary | The exact release is unavailable. The previous executable and running primary survive. |
| Two Claude wrappers upgrade concurrently | A single checksum request and one binary download install 0.2.2. Both clients report the older primary until restart. |
| Claude restarts with a cached binary | The new primary runs 0.2.2 without a GitHub request. |

Use `--keep` to retain logs, package archives, registry requests, and `report.json`.
Use `--old-binary /path/to/aide-0.2.1` to exercise a released binary as the baseline.
Use `--candidate-binary /path/to/aide-0.2.2` to test a genuine candidate once that
release asset is published. Supplied binaries must report the expected version;
their build identities and SHA-256 hashes are recorded in the report. Without
these options the Go binaries use current source with different version stamps.
Both fixture npm packages use the current plugin source in either case, so this
does not verify the contents of the published npm tarball.

Select one host with `--harness codex`, `--harness opencode`, or `--harness claude`.
The default is `--harness all`. Use `--report-dir /path/to/reports` to export just
the JSON reports and logs on success or failure, without retaining large caches
and package archives.

To test both installed native CLIs and retain the resulting fixtures, run the following command.

```bash
python3 scripts/test-plugin-upgrade.py --claude-cli --opencode-cli --keep
```

This uses a local fixture marketplace and an isolated `CLAUDE_CONFIG_DIR`.
The test verifies the installed version and cache path through `plugin list
--json`, then launches the installed manifest's MCP command. It does not run
an authenticated conversation or change the user's marketplace configuration.
With `--opencode-cli`, the installed OpenCode executable loads the generated
configuration in isolated XDG directories. The test verifies its loaded plugin,
registered skills, and hook executable during upgrade and rollback. MCP sync is
disabled explicitly because it otherwise accesses user settings outside those
directories; hashes guard the real MCP configuration files against changes.
OpenCode's separate authoring SDK bootstrap receives a deliberate 404 in this
mode, while all aide runtime packages are served locally.

On OpenCode 1.19.5, the rehearsal also reproduced an immediate post-publication
failure with warm npm HTTP metadata: the host exited successfully without
loading the new plugin. Retrying with `npm_config_prefer_online=true` revalidated
the registry metadata and loaded the new version. Exact pins keep component
versions aligned, but do not invalidate that separate HTTP cache. The test
records this case and requires verified recovery instead of treating exit zero
as a successful plugin load.

The Codex upgrade rehearsal replaces a **fixture manifest**. The separate
container test checks native discovery of bundled hooks. OpenCode's
default local test exercises the installer and package entry point; the CLI
mode used in CI additionally exercises its host loader. These checks do not verify interactive reloads, host configuration
precedence, or separately installed hook migration.

A project MCP override pointing at a local checkout continues to use that
checkout. A marketplace upgrade does not test the npm launch path while that
override is active. The rehearsal deliberately launches from the manifest in
its disposable project instead of reading your development override.

## Find the version actually serving requests

Call the `instance_info` MCP tool. It reports the loaded build, executable path,
PID, and `authority`. When `authority` is `client`, its `daemon` block identifies
the primary process; `version_skew` flags different client and primary versions.
The primary's version matters even when the client and executable are current.

Run `./.aide/bin/aide version` to inspect the project CLI executable. Check the
wrapper log at `_logs/wrapper.log` under the plugin data directory, or under
the loaded plugin's `.aide` directory when no persistent data path was supplied.
It records the plugin root, data directory and selected executable. Compare
these with the running process. For a configuration check from the source
checkout, run `bun scripts/dev-toggle.ts doctor --platform claude`, substituting
`codex`, `opencode` or `antigravity` as appropriate. This checks registrations
without launching the configured processes.

If npm and the marketplace disagree, check publication before clearing caches.

```bash
bun info @jmylchreest/aide-plugin@latest version
bun info @jmylchreest/aide-plugin@0.2.1 version
```

Substitute the expected release for `0.2.1`. Registry failure and an unpublished
version are different from an installed but still-running old process.

## Multiple sessions in one project

The first MCP process owns the stores and serves the project socket. Later
processes attach to it. A newer client does not evict a healthy older primary.
If that primary exits, an existing older client can win the next election.

To complete an upgrade today, stop or disconnect **all aide MCP sessions for the
project**, update their launch configurations, and reconnect them. The first
new process becomes primary. Confirm its version with `instance_info` before
treating the upgrade as complete. Stop a separate `aide serve` owner too if used.
Do not delete the socket or database files to force an upgrade.

On Unix, installing an executable can happen while processes are running: the
installer stages a complete replacement and renames it into place. Existing
processes retain their loaded code. Windows may reject replacement of an in-use
executable; the installer preserves it and reports failure so sessions can be
stopped before retrying. Hook and MCP downloads share an ownership lock, recheck
the installed version after waiting, and do not steal a live installer's lock.

## Release requirements

A stable release starts by publishing the GitHub assets and their checksums.
The npm job checks those artifacts, publishes and verifies the six platform
packages, then publishes the main plugin. It checks both the exact release and
the `latest` tag, and verifies npm payloads against the GitHub release.
Promote the `marketplace` branch only after these checks succeed. Keep the
previous catalog in place during any failed publication or verification.
A public GitHub release alone does not establish that npm installation works.

The 0.2.0 and 0.2.1 release jobs failed while publishing the first binary package
with npm `E404` on a registry `PUT`. GitHub releases had already been published,
while npm remained at 0.1.18. See the
[0.2.1 publishing job](https://github.com/jmylchreest/aide/actions/runs/43713912832/job/132814046138).
This is a publication failure, not evidence that consumers failed to download.
The maintainer confirmed that the npm token had expired and replaced the GitHub
secret. The error alone would not distinguish invalid credentials from package
access restrictions. Replacing the secret does not publish the missing versions;
the release still needs a successful publishing run.

The npm configuration audit on 2026-11-19 found a correct trusted publisher on
the main package, but none on the six binary packages. Those six configurations
were added and all seven were read back to verify the repository, workflow, and
direct publishing permission. This closes the configuration gap that prevented
token-free publication of the binary packages. The [0.2.1 recovery run](https://github.com/jmylchreest/aide/actions/runs/44517222164)
subsequently published all seven packages through OIDC, verified registry visibility
and `latest`, and completed successfully. A fresh npm installation with install
scripts disabled ran the original 0.2.1 binary successfully.

The release workflow uses npm's
[trusted publishing](https://docs.npmjs.com/trusted-publishers/) with GitHub OIDC.
It does not pass `NPM_TOKEN` to npm. Only the publishing job has `id-token: write`;
it runs on a GitHub-hosted runner and serializes publication attempts. Availability
of GitHub's OIDC identity does not prove that npm trusts this workflow; successful
publication without a token fallback verifies the integration.

Before using this workflow, configure the following trusted publisher on **each**
of `@jmylchreest/aide-plugin` and the six `@jmylchreest/aide-binary-` packages
(`linux-amd64`, `linux-arm64`, `darwin-amd64`, `darwin-arm64`, `windows-amd64`,
`windows-arm64`):

| npm setting | Value |
| --- | --- |
| Provider | GitHub Actions |
| Organization or user | `jmylchreest` |
| Repository | `aide` |
| Workflow filename | `release.yml` |
| Environment | Leave empty; the publishing job has none |
| Allowed actions | Enable direct `npm publish`; staging alone is insufficient |

New configurations must complete a successful publish within two days or they
expire. Signing provenance alone does not prove publishing access. After checking
all seven trusted publisher configurations, run an actual release through this
workflow. Once all seven packages publish successfully through OIDC, the unused
GitHub `NPM_TOKEN` secret and its npm token can be removed. Keep recovery access
available until OIDC has been verified.

For CLI setup, authenticate interactively with `npm login`, inspect with
`npm trust list <package>`, and add missing configurations with
`npm trust github <package> --repository jmylchreest/aide --file release.yml --allow-publish`.
Do not revoke existing configurations without first checking what uses them.

After setup, verify all seven versions plus the main package's `latest` tag.
To recover an existing stable GitHub release after CI artifacts expire, dispatch
the current workflow with its recovery input:

```bash
gh workflow run release.yml --ref main -f recover_npm_tag=v0.2.1
```

This verifies and reuses the original release assets without rebuilding runtime
code or replacing the tag. Dispatch from the branch containing the workflow fix
if it has not yet merged. Rerunning the original failed run uses its old workflow.
A dry run or `npm whoami` does not validate OIDC publishing access.

### npm 12 and token publishing changes

[npm 12 disables dependency install scripts, Git dependencies, and remote URL
dependencies by default](https://github.blog/changelog/2026-07-08-npm-install-time-security-and-gat-bypass2fa-deprecation/).
The aide npm packages ship prebuilt binaries through registry optional
dependencies and have no consumer `preinstall`, `install`, or `postinstall`
scripts. Source copying happens in the release build before packing. This avoids
requiring consumers to approve a binary-download install script. These npm CLI
defaults do not control Bun's cache, Claude Code's marketplace loader, or a
wrapper's runtime HTTP requests.

[npm plans to remove direct publishing with granular access tokens in January
2027](https://docs.npmjs.com/about-access-tokens/). Replacing an expired token is
therefore a temporary repair. Direct publishing through an authorized OIDC
trusted publisher remains supported and avoids manual token rotation.
Configuring trusted publishers requires interactive authentication with 2FA;
an npm login can still be followed by a separate verification challenge.

[Staged publishing](https://docs.npmjs.com/staged-publishing/) is an alternative
when human approval is wanted for every release. It requires maintainer approval
with 2FA before packages become public. npm's website supports batch approval
where available, but the operations are independent and can partially fail.
Adopting staging would require changing the release workflow to wait for the six
binary packages to become available before exposing the main package. Direct
OIDC publishing fits aide's unattended release workflow.

## Hook timeouts

Hooks use local installed code; their timeout errors are separate from npm
publishing credentials. Check `~/.codex/hooks.json` for the actual command and
time limit. Development hooks can point directly at a checkout even when the
marketplace plugin comes from a different version.

Codex uses [tool name matchers](https://developers.openai.com/codex/hooks/) to
select handlers for native patches and named tools. The existing shell hook
also recognises simple reads and symbol searches. See the
[Codex tool coverage](../reference/hooks.md#codex-native-tools).
For a decision lookup, only `pre-tool-enforcer` runs synchronously. For
standalone installs, refresh existing wildcard registrations with
`bunx @jmylchreest/aide-plugin@latest install --platform codex`, then restart
Codex. For a catalog with bundled hooks, update the plugin and review `/hooks`.
The installer preserves custom matchers and timeout overrides on these checks.

Observation-only handlers (tool tracking, tool recording, usage
catch-up, session summaries, and reflection) run in the background. Both
[Codex](https://learn.chatgpt.com/docs/hooks) and
[Claude Code](https://code.claude.com/docs/en/hooks) support `async: true` command
hooks. The Codex installer migrates existing aide observation entries without
replacing user commands or synchronous policy hooks. Older hosts that do not
support background hooks need a host upgrade.

Analytics emitted inside context-producing hooks also use a separate worker.
Previously, the skill injector synchronously recorded analytics before returning
matched skills, despite the recorder being described as fire-and-forget. OpenCode
queues observation writes, tool statistics, partial memories, idle summaries, and
reflection instead of running their CLI calls on its event loop. Context-window
state and verified-read evidence remain ordered with context transformations,
because later retrieval decisions depend on them.

The queue captures project/session routing, runs one worker at a time per
producer, and bounds pending work to 128 tasks and 8 MiB. Workers have a shared
ten-second command budget and do not inherit host output pipes. This is
best-effort telemetry, not a durable delivery queue: overload, shutdown, or a
backend failure can lose observations. Ambiguous writes are not automatically
retried. Separate host hook processes can complete in a different order; HUD
state is advisory and can lag tool execution.

Synchronous control and context hooks retain a shared subprocess budget as a
backstop. It does not explain or cure backend latency. On this machine, logs
confirmed intermittent state/observe subprocess timeouts; subsequent state
reads took 15 to 23 ms, and 16 state writes with four concurrent callers took
29 to 40 ms each without failures. A deliberately stalled-backend test verifies that background
recording can take over five seconds without delaying the host result. That
synthetic test does not identify the cause of the earlier intermittent stalls.
The new worker logs slow command durations without logging argument contents.

Enable aide debug logging to inspect `.aide/_logs/debug.log` and compare the last
completed operation with the hook's host limit. Do not solve repeated stalls by
increasing every hook timeout or by checking npm on every tool call.

## Delivery patterns in comparable tools

| Project or host | Delivery and upgrade behavior | Relevance to aide |
| --- | --- | --- |
| [Context7](https://context7.com/docs/resources/all-clients) | Offers a remote MCP endpoint and local npm launch commands across hosts. | A floating npm launcher is a normal pattern, but depends on successful publication. Its remote service does not have aide's local store ownership problem. |
| [Superpowers](https://github.com/obra/superpowers/blob/main/.opencode/INSTALL.md) | Uses host plugins and a Git-backed OpenCode package; explicitly documents stale lockfile/cache resolutions. | Restarting alone does not prove that new package files were fetched. |
| [Claude Code](https://code.claude.com/docs/en/plugins/loading) | Separates configured, installed, and loaded plugins. Updates on disk need reload or a new session. | Disk upgrades and running code must be diagnosed separately. |
| [OpenCode](https://opencode.ai/docs/plugins/) | Current releases expose explicit plugin check/update commands and distinguish cached loading from update checking. | Check host-version support before changing the existing integration. |
| [claude-mem](https://github.com/thedotmack/claude-mem/issues/3813) | Documents old/new sessions fighting over a shared worker when version mismatch triggers replacement. | A safe live upgrade needs coordinated ownership and compatible clients, not independent restart attempts. |

A coordinated live-upgrade design is described in the repository's `FUTURES.md`.
It is not implemented by `aide upgrade`.
