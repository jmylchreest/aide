# From Source

For contributors to aide itself, and for anyone who wants to build and run a
local checkout.

## Prerequisites

- Go 1.27.5+ (see `go.work` and `aide/go.mod` for the workspace minimum)
- [Bun](https://bun.sh) 1.0+ for the plugin and web UI TypeScript
- Git

## Build

```bash
git clone https://github.com/jmylchreest/aide && cd aide

# Install JS dependencies. This also installs the git hooks (see below)
bun install

# Build the Go binary
make build

# Build the TypeScript
bun run build
```

`make test` runs both suites; `make test-go` and `make test-ts` run them
individually.

## Git hooks

The repo uses [lefthook](https://github.com/evilmartians/lefthook) to manage
git hooks. Pre-commit runs three jobs, ~70ms in total:

- **export-decisions**\
  exports the local decision store to `.aide/shared/`
  and stages it, so architectural decisions travel with the repo instead of
  living only in one developer's database.
- **check-shared-context**\
  refuses to publish a decision containing a
  developer-specific absolute path.
- **check-resolver-guards**\
  fails on new inline project-root resolution
  logic outside the allowlist (also run in CI).

**`bun install` installs the hooks for you** via the root `prepare` script. If
you work only on the Go side and never run `bun install`, install them
explicitly:

```bash
make hooks
```

Both paths need bun, so the hook jobs are bun scripts rather than shell. They
run natively on Windows, no Git Bash required. Note that the wider dev workflow
is not Windows-native: the Makefile and several `scripts/*.sh` helpers assume a
POSIX shell, so Windows contributors want WSL or Git Bash regardless.

Both are idempotent, and lefthook re-syncs `.git/hooks` by itself whenever
`lefthook.yml` changes. `make build` and `make test` print a warning if hooks
are missing. They never install or fail on their own, so a build never
depends on network access or silently rewrites your `.git/hooks`.

To check what would run, or to run a hook by hand:

```bash
bunx lefthook run pre-commit
```

`git commit --no-verify` bypasses the hooks for one commit.

### Why there is no automatic install on clone

Git has no client-side clone hook, by design. A repository that could execute
code on `git clone` would be a supply-chain vulnerability, so hooks are never
transferred with a clone and no committed file can install itself. Every hook
manager, lefthook and husky alike, works around this the same way: something
you run *after* cloning does the install. Here that is `bun install` or
`make hooks`.

If you want hooks bootstrapped in every repository you clone, the one genuine
clone-time mechanism is a git template directory, configured once per machine:

```bash
mkdir -p ~/.git-template/hooks
git config --global init.templateDir ~/.git-template
```

Anything in `~/.git-template/hooks/` is copied into `.git/hooks/` on every
`git clone` and `git init` thereafter. A `post-checkout` hook there that runs
`lefthook install` when it finds a `lefthook.yml` gives you true
install-on-clone. It is a personal machine setting, not something the repo can
configure on your behalf.

## Shared context

`.aide/shared/` holds decisions exported as git-friendly markdown, one
directory per topic and one write-once file per decision version. It is
committed; the BoltDB store it comes from (`.aide/memory/`) is gitignored and
machine-local.

Two consequences worth knowing:

- **CI cannot regenerate it.** Because the source of truth is a local
  database that never reaches git, there is no "re-export and diff" check.
  What CI does run is `scripts/check-shared-context.sh`, which fails the build
  if a published decision hard-codes a developer's home directory.
- **Version files are never rewritten.** Once a decision version is committed,
  a later export leaves it alone. Fixing bad published text means purging the
  topic (`aide decision delete <topic>`) and re-recording it. A deletion
  propagates as a tombstone, which unpublishes the old files everywhere.

Exports merge additively between developers: removal is driven by tombstones,
never by "absent from my local store", so two people with divergent local
stores do not clobber each other.

To pick up decisions others have committed:

```bash
aide share import
```

## Install a local build

### Test a host in isolation

Run `bun install --frozen-lockfile` from the repository root and put the
host CLI on PATH. Choose one of `claude`, `codex`, `opencode`, [Pi](./pi.md) (`pi`) or
`antigravity`. For OpenCode, put the major version being tested first on
PATH. Each profile needs a new directory with an existing parent.

```bash
host=claude
profile="$(mktemp -d)/profile"
bun scripts/dev-toggle.ts dev --platform "$host" --profile "$profile"
bun "$profile/$host.mjs"
```

The generated launcher sets a private home, config paths, and test project.
It disables AIDE cross-host MCP sync. Use a clean environment for credentials.
The launcher inherits the calling shell's credentials. Profiles have separate
settings and stores but do not sandbox host commands. Inspect `build.json`
for the checkout, dirty flag, reported build, target and executable digest.
Pass `--skip-build` to test an existing `bin/aide` or `bin/aide.exe`.
Keep the checkout available for Antigravity's local commands. Use a fresh
profile after rebuilding. Exit the test session to return to normal operation.

### Switch an existing installation

The following commands target a standalone user installation. Replace
`user` with `project` for a project installation. Omitting the scope
selects both scopes. Omitting the platform selects all supported in-place
targets and, in user scope, the dashboard. Claude Code and native
Antigravity always use separate profiles. Use an isolated profile for a
Codex plugin with bundled hooks.

```bash
bun scripts/dev-toggle.ts status
bun scripts/dev-toggle.ts doctor --platform codex
bun scripts/dev-toggle.ts dev --platform codex --scope user
bun scripts/dev-toggle.ts prod --platform codex --scope user
```

For Pi, use `--platform pi` to switch an existing npm or Git package or to try a checkout without installing a release. [Pi development mode](./pi.md#development-mode) explains how to restore the original package. Pi always restores the saved source rather than applying `--version`.

Plain `prod` restores saved settings without a registry lookup. When the
saved release is missing or ambiguous, choose a release for that managed
installation with `prod --version latest` or `prod --version X.Y.Z`.
AIDE checks the main package and the current platform package before writing
the exact version. Review custom commands separately. A dashboard or host
that belongs to a different checkout must be restored there first.

The toggle saves the original settings under `~/.aide/toggle-recovery.json`
while switching. After an interrupted write, inspect that private file and
the affected settings. Back up later changes before running `recover` with
the original platform, checkout and scope. Recovery restores the files to
their pre-switch contents. A stale lock and no journal require manual review.

After any switch restart the affected hosts and other sessions sharing the
project. Compare `instance_info` with the intended build and primary daemon.
The read-only `doctor` command reports local configuration and cached daemon
registrations. It cannot establish hook trust or prove that a daemon is live.

### OpenCode

```bash
# From the checkout root, with opencode on PATH
(cd packages/opencode-plugin && bun run copy-src)
bun src/cli/index.ts install opencode --project --plugin-path .
```

Repeat the copy step after editing source and restart OpenCode. The installer
selects the entry file for V1 or the package directory for V2 and points MCP
at the same local build. To return to a release, run:

```bash
bunx @jmylchreest/aide-plugin@latest install opencode --project
```

:::note
The `aide` Go binary comes with the plugin: npm installs ship it as a
per-platform package (`@jmylchreest/aide-binary-<platform>-<arch>`, an
optionalDependency pinned to the plugin version), and Claude Code marketplace
installs download it on first run. Building from source is only needed for
development or customization.
:::
