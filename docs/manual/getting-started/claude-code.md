# Claude Code

## Install a release

Install [Bun](https://bun.com/docs/installation) and Node.js on the path used by
Claude Code. The AIDE plugin supplies the MCP server, hooks and skills together.
A separate npm installation is unnecessary.

After the first successful release promotion, use the `marketplace` branch.
[Claude Code supports a branch or tag after `#`](https://code.claude.com/docs/en/plugins/install).
Quote the source so the shell passes the whole argument.

```bash
claude plugin marketplace add 'jmylchreest/aide#marketplace'
claude plugin install aide@aide
claude plugin list --json
```

Before that branch is available, select an existing release tag with published
GitHub assets, for example `'jmylchreest/aide#v0.4.4'`. A tag stays on its
selected release. Older releases use their own installation logic.

If you already have a marketplace called `aide`, check its source with
`claude plugin marketplace list` before changing it. Updating a marketplace
refreshes its registered source. It does not switch a default-branch or tagged
installation to the release branch.

## First launch

Open Claude Code in a project you trust. When the matching executable is missing,
the release wrapper downloads the platform binary and `checksums.txt` from the
same GitHub release. It checks the SHA-256 digest before running the downloaded
binary and checks its version before replacing an existing file.

Hooks can also need access to the npm registry on first use. They install runtime
dependencies from the frozen Bun lockfile with lifecycle scripts disabled.
Claude Code supplies [a writable plugin data directory](https://code.claude.com/docs/en/plugins/manifest-reference)
through `CLAUDE_PLUGIN_DATA`. AIDE stores downloaded binaries by release and target,
and hook dependencies by release. Start the plugin and trigger a hook while
connected before relying on the cache offline.

Check that `claude mcp list` shows one AIDE server. In a session, ask Claude to
call AIDE's `instance_info` tool. Check its executable, version and project root.
For a client connection, also check the daemon version.

## Upgrade

```bash
claude plugin marketplace update aide
claude plugin update aide@aide
```

Restart all AIDE sessions sharing that project to pick up the same daemon version.
See [Upgrades and running versions](./upgrading.md) for diagnosing a mismatch.

## Test a checkout

Use a separate profile to test hooks, skills and MCP together. From the checkout,
run `bun install --frozen-lockfile` and make sure the [source build prerequisites](./from-source.md)
are available. The following POSIX shell example creates a profile in a new
directory outside the checkout. The parent directory must exist.

```bash
profile="$(mktemp -d)/aide"
bun scripts/dev-toggle.ts dev --platform claude --profile "$profile"
bun "$profile/claude.mjs" plugin details aide
bun "$profile/claude.mjs"
```

The toggle builds the executable and copies it with the plugin source. Use
`--skip-build` only when the checkout already has the binary you want to test.
The profile contains a snapshot. Stage a fresh directory after changing the source.

The [session-only plugin](https://code.claude.com/docs/en/plugins/create) should
appear as `aide@inline`. Verify that `instance_info` reports the executable under
the profile's `market/claude/bin` and the profile's test project. A new profile
may require sign-in and a trust decision for the test folder. Exit the session
to resume your normal installation. No production toggle or marketplace cache
edits are required.

## Share the marketplace with a team

After release promotion is available, add the following to the project's
`.claude/settings.json` so collaborators can discover the same source.

```json
{
  "extraKnownMarketplaces": {
    "aide": {
      "source": {
        "source": "github",
        "repo": "jmylchreest/aide",
        "ref": "marketplace"
      }
    }
  }
}
```

## Permissions

Review permission prompts for the operations your project needs. The following
optional example allows the listed shell commands and every AIDE MCP tool in
the scope where you apply it.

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
