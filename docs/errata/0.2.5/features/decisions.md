# Decisions

Decisions are a specialized memory type for architectural choices that need to be enforced. They are append-only: when a new decision is set for an existing topic, it supersedes the old one. The history is preserved, but only the latest decision is injected into context.

See [Scoring and ranking](./scoring-and-ranking.md#decision-precedence) for how AIDE selects decision revisions and orders them for injection.


Record project build standards, product choices, and operational rules in the project's AIDE store with `aide decision set`. Use `aide decision --layer=personal set` for preferences that other developers are free to handle differently, such as your worktree location or the tone of your notes. Add `--tags=project:NAME` only when the preference is explicitly limited to that project. See [Loom personal stores and decisions](./loom.md#personal-stores-and-decisions) for named stores and read-back examples.

## Usage

```bash
aide decision set "auth-strategy" "JWT with refresh tokens" --rationale="Stateless, mobile-friendly"
aide decision get "auth-strategy"     # Latest decision
aide decision list                    # All decisions
aide decision history "auth-strategy" # Full history
```

## How Decisions Differ from Memories

- **Decisions** are topic-keyed (e.g., `auth-strategy`) with versioned history
- **Memories** are general-purpose with category and tag-based organization
- All current project decisions are injected at session start and subagent spawn
- Decisions have structured fields: topic, decision, rationale, details, references

## Optional applicability

User-created decisions need no applicability metadata. Missing, null or blank
applicability adds no restriction and displays no label, preserving the usual format:

```text
Set decision: analysis-privacy-capabilities = Independently disable analysis capabilities and data uses.
```

All decisions remain available in session and subagent context. Agents respect limits
in the decision's wording and any explicit applicability. AIDE validates and stores
applicability; it does not automatically match it against files or hide decisions.

Use a freeform string when a boundary is easiest to explain in words:

```bash
aide decision set customer-web-rendering "Use server-side rendering." \
  --context='{"applicability":"Only the customer-facing web app; exclude the admin app."}'
```

Or use a structured selector for a language, framework, tool, component, concern or
repository-relative path pattern:

```bash
aide decision set billing-errors "Wrap errors with operation context." \
  --context='{"applicability":{"kind":"context","any_of":[{"language":"go","paths":["services/billing/**"]}]}}'
```

Each `any_of` entry is an alternative. Fields within an entry apply together; every
listed tool is required, while any listed path can qualify. Paths use forward slashes
relative to the repository root, including in Windows projects. Patterns such as
`apps/admin/**` are guidance interpreted by the agent, not deterministic file matching.
Use `{"kind":"project"}` to explicitly declare project-wide applicability.

Injected decisions use the familiar topic and text format, adding a label only when
applicability is explicit:

```markdown
- **analysis-privacy-capabilities**: Independently disable analysis capabilities and data uses.
- [Only the customer-facing web app; exclude the admin app.] **customer-web-rendering**: Use server-side rendering.
- [go + paths: services/billing/**] **billing-errors**: Wrap errors with operation context.
```

Omitting `--context` when editing a decision preserves its existing applicability and
supersession. Supplying `--context` replaces both together; `--context='{}'` clears
both back to the unrestricted default. The decision API accepts the same optional
`context` object. Sharing, inheritance and adoption preserve it.

A narrower decision does not automatically override a broader one. To record an
exception to a different topic, include `supersedes` alongside explicit, nonblank
applicability. The general decision still applies outside the exception:

```bash
aide decision set admin-rendering "Use client-side rendering." \
  --context='{"applicability":{"kind":"context","any_of":[{"paths":["apps/admin/**"]}]},"supersedes":["web-rendering"]}'
```

## Sharing via Git

### Share decisions with your team

Keep the decision log in the same repository as the code. When you commit a change, Lefthook exports your project decisions and stages the new revisions. When a teammate pulls that commit and starts a new AIDE session, the agent can use the same decisions.

For example, a change to a CSV export can travel with the reason your team chose UTC. Someone reviewing the pull request can read both the implementation and the decision without installing AIDE.

### Enable automatic import

Add the following to `.aide/config/aide.json` in the repository. If the file already has a `share` section, add `auto_import` there. Commit this file so everyone gets the same setting across harnesses.

```json
{
  "share": {
    "auto_import": true
  }
}
```

AIDE checks `.aide/shared/` at session start. Git brings the files into the checkout, and AIDE imports them into each developer’s local store. The default policy shares decisions. Sharing memories requires a separate opt-in.

### Export before each commit with Lefthook

This is the workflow used in the AIDE repository. AIDE’s own [Lefthook configuration](https://github.com/jmylchreest/aide/blob/v0.2.5/lefthook.yml) calls a [Bun script](https://github.com/jmylchreest/aide/blob/v0.2.5/scripts/export-decisions.ts). For a project using a POSIX shell, you can put the job directly in `lefthook.yml` at the repository root. If you already have a pre-commit hook, append the job to its `jobs` list.

```yaml
pre-commit:
  jobs:
    - name: export-decisions
      run: |
        if [ ! -d .aide/memory ]; then exit 0; fi
        if [ -x .aide/bin/aide ]; then
          aide_bin=.aide/bin/aide
        elif command -v aide >/dev/null 2>&1; then
          aide_bin=aide
        else
          echo "Skipping decision export because AIDE is unavailable"
          exit 0
        fi
        "$aide_bin" share export --decisions || exit 1
        git add .aide/shared/decisions/ \
          .aide/shared/tombstones/ .aide/shared/manifest.json
```

The job skips clones without a local AIDE store or binary. An export failure stops the commit. The job stages decision files, deletion records and the manifest, leaving the memory directory alone.

Commit `lefthook.yml` alongside the project configuration. Each contributor who wants to publish decisions installs [Lefthook](https://github.com/evilmartians/lefthook) and runs this once per clone.

```sh
lefthook install
```

Teammates who only consume the log can rely on automatic import without installing Lefthook.

### Review the first export

The first export can include earlier project decisions. Keep individual preferences in [Loom](./loom.md) and check the project log for private details before sharing it. For example, record a decision, run the hook manually and inspect what it staged.

```sh
aide decision set export-dates "Use UTC for CSV exports." --rationale="Everyone should see the same rows regardless of time zone."
lefthook run pre-commit
git diff --cached -- .aide/shared/
```

Commit the reviewed changes with your code. Each decision revision gets its own Markdown file under `.aide/shared/decisions/<topic>-<hash>/`. These small files are the **decision shards**. A new revision adds a file and preserves the previous one. Repeating an unchanged export leaves the log unchanged. Keep `.aide/memory/` local.

### Check a teammate’s changes

After pulling, start a fresh session and ask your agent why the project uses UTC. To check the stored revisions yourself, run `aide decision history export-dates`.

If you want to inspect the incoming changes before starting a session, or import them into an existing checkout immediately, use the CLI.

```sh
aide share import --decisions --dry-run
aide share import --decisions
aide decision history export-dates
```

The [storage guide](../reference/storage.md#import-conflict-resolution) explains how AIDE handles concurrent changes. For sharing across repositories, see [subscriptions](#subscribing-to-other-teams).

## Inheriting from Parent Projects

When a project sits inside another project — a submodule in a superrepo, a
nested repository — sessions inherit the ancestors' decisions automatically.
Nothing to configure: at session start aide resolves the chain of containing
projects (see `aide anchor`) and overlays each ancestor's decisions onto the
context, labeled `inherited from parent <name>`.

Shadowing is by topic, nearest wins: decide a topic locally and every
ancestor's version of that topic is ignored for your sessions (theirs stay
intact upstream). Nothing is copied between stores — provenance is
synthesized at read time — and `decision get` stays store-local.

To record a decision *at* the estate level instead, route the write upward:

```bash
aide --store parent decision set logging "slog, structured"  # nearest container
aide --store top decision set go-version "1.26"              # the estate root
```

## Subscribing to Other Teams

Teams that don't share a filesystem subscribe to each other's decisions over
plain git. Name your sources in `.aide/config/aide.json`:

```json
{ "subscriptions": [
    { "name": "platform-team", "url": "git@host:platform/context.git", "branch": "main" },
    { "name": "team-context",  "url": "git@host:team/context.git", "publish": true },
    { "name": "proto-repo",    "path": "../protos" }
] }
```

Peer decisions appear in session context as a read-only layer labeled
`from peer <name>`, at the lowest precedence (local > ancestors > peers).
They are never re-exported — you only publish what you authored or
explicitly adopted:

```bash
aide decision adopt api-style --from=platform-team
```

copies the peer's current decision into your store as a new local decision
with adoption provenance. Adopt reads the local subscription cache, never
the network — run `aide sync` (or start a session) first if the peer was
never fetched — and when several peers publish the same topic, `--from` is
required to disambiguate. A subscription with `"publish": true` is two-way:
your own decisions are pushed back out for others to subscribe to.

No scheduler is needed: session **start** refreshes any subscription cache
older than an hour and session **end** publishes — decisions are made
inside sessions, so the session lifecycle is the sync loop. `aide sync`
remains the manual lever. Only decisions cross project boundaries; memories
and state never do. `AIDE_CASCADE_DISABLED=1` turns off both the ancestor
cascade and the peer layer. See the
[CLI reference](/docs/reference/cli#sync--subscriptions) for details.

## Blueprints

For language-specific best practices, use [Blueprints](/docs/features/blueprints) to seed decisions in bulk:

```bash
aide blueprint import go                   # 18 Go best-practice decisions
aide blueprint import go go-github-actions # + CI/CD decisions
aide blueprint import --detect             # auto-detect from project markers
```

Blueprint-imported decisions work exactly like manually recorded ones — they are injected into every session and can be overridden with `aide decision set`.

## Skill

Use `/aide:decide` for formal decision-making interviews that record architectural choices with full rationale.
