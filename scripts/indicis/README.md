# AIDE storage with Indicis 0.3.0

AIDE keeps the current Bolt and Bleve layout until you request migration.
A tagged build supports both layouts. Use the same Indicis-enabled binary
for the CLI and the daemon. Back up the entire project store while its
owners are stopped. Store snapshots and inactive indexes can contain
sensitive text even after you edit or delete records.

## Build the tested version

The release checkout must contain commit
`b5e69a5f50598b620c0f85c568cdcafa38bcdb12`. Use the 0.3.0 qualification
artifacts for that revision. The helper verifies the release manifest,
checks the native archives using the upstream installer, and creates a
private Go workspace. Both the SDK and all five minimal native modules
come from this release. The workspace overrides the older dependency
labels in the SDK. AIDE's regular module files stay unchanged.

From the AIDE repository root on Linux, point `indicis` at the release
checkout. Set `artifacts` to the directory containing `native-release.json`,
the compressed libraries and `ranked/` if it differs from this example.

```sh
set -e
umask 077
mkdir -p "$HOME/.cache/codex" .aide/bin
export TMPDIR="$(mktemp -d "$HOME/.cache/codex/aide-indicis.XXXXXXXX")"
artifacts="$indicis/target/qualification/030/rebuilt"
work=$(bash scripts/indicis/prepare-release.sh "$indicis" "$artifacts")
GOWORK="$work" go build -tags indicis_backend -o .aide/bin/aide-indicis-0.3.0 ./aide/cmd/aide
GOWORK="$work" go test -race -tags indicis_backend ./aide/...
```

Remove the private temporary directory after the build and tests finish.
The binary embeds the native library. The older `prepare.py` helper
reproduces the RC7 workspace for historical comparisons only.

## Migrate a project

Run the tagged binary as `aide` in the checkout you want to migrate.
Status and plans do not open databases or register new checkouts.
Stop the project daemon and other store owners before applying changes.
Allow enough space for both layouts and the staging directory.

```sh
aide storage status --json
aide storage migrate --plan
aide storage migrate --apply
aide storage status
```

Omit `--apply` for a preview. Add `--domain findings`, `memory`, `survey`
or `code` to limit an operation. The default is `all`. An explicit migration
checks each domain in order. A failure reports the completed domains.
Correct the error and repeat the command. Each completed domain is
verified again. The reported byte count covers the selected path and
excludes separate Bolt files, inactive profiles and offline snapshots.

## What moves

The project directory is `.aide/memory/`. Each checkout has its own
`checkouts/<id>/` beneath it. A versioned `<domain>.storage.json` in the
owning directory records the selected backend and schema.

| Domain | Live records after migration | Search |
| --- | --- | --- |
| Project memory | `memory.db` in Bolt, including decisions, history, tombstones and shared acceptance history | `search.indicis-v1/` |
| Checkout findings | The full JSON records, manual reviews and accepted flags live in Indicis | `findings/search.indicis-v1/` holds both records and search |
| Checkout survey | `survey/survey.db` in Bolt | `survey/search.indicis-v1/` |
| Checkout code | `code-indicis-packed-v2/index.db/` and its locators in Indicis | `code-indicis-packed-v2/search.indicis-v2/` |

Memory and survey indexes are replaceable. AIDE checks IDs, projected
content and counts against Bolt. A compatibility build can use Bleve
for those two domains. The active findings collection is authoritative.
AIDE verifies the exact JSON bytes against Bolt after closing and
reopening the candidate. It retires the old Bolt file to a private
`findings/.aide-retired-*/findings.db` snapshot. A directory at
`findings/findings.db` blocks old binaries from creating a second writer.
There is no live Bolt mirror of the migrated findings. The separate
project acceptance history lets rescans reapply a user's decision to
matching evidence in the same checkout. Retiring a checkout archives its
latest evidence in the shared database before removing the checkout.

The 0.3.0 SDK limits a single binary payload to 1 MiB per record. A
finding that exceeds the supported format stops migration before the
switch. AIDE keeps analyzer replacements in a single commit. A failed
write with an uncertain outcome requires reopening the store before
retrying. Search ranking and advanced query syntax vary by engine.

## Automatic migration and rollback

Automatic migration is off by default. To enable it, run
`aide config set storage.auto_migrate true` or set
`AIDE_STORAGE_AUTO_MIGRATE=1` in the owner's environment. Restart the
owner. Each eligible domain migrates when first opened. Other checkouts
are handled on their own first use. Turning the setting off stops future
automatic migrations. Explicit selections persist across restarts.

```sh
aide storage rollback --plan
aide storage rollback --apply
```

Roll back before downgrading the binary. AIDE exports current findings to
a fresh Bolt file, verifies every row, and rebuilds Bleve. Code rollback
transfers current rows to the previous Bolt profile. The other domains
rebuild search from their current Bolt records. Explicit rollback keeps
that selection even if automatic migration remains enabled.
Use `storage migrate --apply` to select Indicis again.

AIDE stops on unknown schemas and missing primary data. Preserve the
entire directory, including hidden files, if a switch is interrupted.
On the next open the findings owner uses the saved selection to finish
retirement or restore the interrupted source. A missing active Indicis
collection requires recovery from a current backup. The pre-migration
snapshot does not include later writes. Avoid deleting guards, profiles,
or inactive stores by hand.

## Isolated code experiments

Unset `AIDE_CODE_EXPERIMENTAL_BACKEND` and
`AIDE_CODE_EXPERIMENTAL_COMPACT_REFS` before migration. The following
overrides remain available for isolated code benchmarks.

| Setting | Code records | Symbol search | Checkout directory |
| --- | --- | --- | --- |
| unset or `bleve` | Bolt | Bleve | `code/` |
| `bolt-indicis` | Bolt | Indicis | `code-bolt-indicis-v1/` |
| `indicis` | Indicis packed pages | Indicis | `code-indicis-packed-v2/` |

Each directory holds its own `index.db` and either `search.bleve/` or
`search.indicis-v2/`. The packed `index.db` is a directory with adjacent
key locators. With `code.experimental_compact_refs` enabled the two Bolt
profiles use `code-compact-v1/` and `code-compact-v1-bolt-indicis-v1/`.
Disable that option before selecting packed storage.

For a standalone checkout, set `aide` to the absolute path of the tagged
binary, change to the checkout root and run the following.

```sh
export AIDE_CODE_EXPERIMENTAL_BACKEND=indicis
"$aide" code index
"$aide" code stats
"$aide" survey run
```

A temporary override selects a separate tree. Run `code reconcile`
after switching back to refresh a profile that was idle.

## Operations and recovery

The default code search reader uses a 32 MiB budget. Set
`AIDE_INDICIS_RESIDENCY=active` for a 96 MiB budget or specify a budget
in MiB with `AIDE_INDICIS_BUDGET_MB`. The reader budget does not cap
process RSS, parser memory or writer buffers. Set `AIDE_INDICIS_TRACE=1`
to log publication timings. Packed reverse lookups by row ID and reference
queries can scan many file pages on large trees.

AIDE checks the search generation and manifest on reopen. With Bolt, a
missing or mismatched search index is rebuilt from Bolt. With packed
storage, an interrupted publication or mismatched pair can prevent the
store from opening. Stop the owner, move the affected checkout's entire
`code-indicis-packed-v2/` directory aside and rerun `code index` with the
same profile. Keep both halves together. Do not remove the incomplete
marker or use older recovery tools on compact columns.
