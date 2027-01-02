# Pi

Use Pi 1.12.0 or newer with its built-in MCP support. Install AIDE once as a Pi package; there is no hooks file to generate or separate MCP setup step.

## Install

Prefer npm. It installs the native AIDE binary for your platform alongside the extension. AIDE 0.4.5 and earlier do not include Pi support. Until the first Pi-enabled release, use the Git option below.

```bash
pi install npm:@jmylchreest/aide-plugin
```

For a single project, use `pi install -l npm:@jmylchreest/aide-plugin` instead. Pi records the package in `.pi/settings.json`. Review project resources before granting trust: extensions run with your account's permissions.

To follow the repository instead of npm, install from Git **instead**, not alongside the npm package:

```bash
pi install git:github.com/jmylchreest/aide
```

The repository's `package.json` is the Git package manifest. A source checkout uses its local `bin/aide` build if present. Otherwise the extension fetches the release matching the manifest version and verifies the checksum and binary version before caching it under `~/.cache/aide/pi/`. The first run needs network access in that case. A Git checkout ahead of the latest release may require a local build for new binary features.

## Verify

Start a fresh Pi session in a trusted Git repository or an existing AIDE project. The extension skips untrusted projects and directories without a project marker. Run `/mcp` **inside Pi** and look for `aide`. The shell command `pi mcp list` does not load extensions. An existing `aide` entry in `mcp.json` takes precedence over the extension registration.

Try `/skill:debug investigate a failing test`, or describe the problem in your own words. Pi loads the bundled skills, and AIDE matches relevant workflows on ordinary prompts. The OpenCode-only `context-usage` skill is excluded. AIDE tools use deferred exposure: Pi can discover them with `tool_search` instead of putting every tool definition into each request.

## Session behaviour

AIDE supplies project context and decision updates, checks writes, tracks tools and assistant usage, and restores guidance after compaction. Autopilot can request another turn before Pi settles. Reloading extensions drains pending observations without ending the AIDE session. Separate Pi sessions can share the project store; AIDE does not launch or track third-party Pi subagents.

Pi stores injected guidance as hidden custom messages in the session. Hidden means omitted from the normal chat display, not secret. Review session files before sharing them.

## Update or remove

Run `pi update --extensions` and restart Pi. Versions, tags and commits explicitly pinned at install time stay pinned. Use `pi list` to check the configured source. Remove it with `pi remove npm:@jmylchreest/aide-plugin` or `pi remove git:github.com/jmylchreest/aide`, adding `-l` for project installs. Removing the extension leaves project memory intact.
