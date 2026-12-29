# Local Indicis RC7 workspace

Use Python 3.12 or later from the AIDE repository root. Supply the local
`indicis-0.3.0-rc.7.tar.gz` testing candidate on the first run.

```sh
work=$(python3 scripts/indicis/prepare.py "$archive") &&
  GOWORK="$work" go list -m github.com/jmylchreest/indicis/go
```

Set `archive` to your local archive path. For subsequent commands, run
`work=$(python3 scripts/indicis/prepare.py)` and check that it succeeds
before passing `GOWORK="$work"` to Go. The helper only prints the absolute
workspace path on success. It never downloads anything.

The ignored `.aide/cache/indicis-0.3.0-rc.7/aide.work` includes AIDE,
AIDE Web and the bundled Go SDK. It selects all five bundled minimal native
modules because the candidate SDK still lists RC6 dependencies. The root
workspace, module files and runtime settings stay unchanged.

The archive is pinned to revision `5d3881b215349700fdfdc881f4ee072d40a4ae80`
and SHA-256 `a20fe43ab024b2fb3ab32c59cda9e2338fc29cfb56e0f4c0cdca5947c51308a3`.
Each invocation verifies the pinned checksum list, all packaged files,
the native and SDK revisions and the generated workspace. Go may maintain
`aide.work.sum`. If verification fails, stop using that cache, move the
candidate directory aside once idle and rerun with the verified archive.
The helper leaves an existing workspace untouched.

## Build AIDE with RC7

The public Go modules for RC7 were unavailable when this integration was
tested. Use the packaged SDK and matching native libraries together. From
the repository root with the archive path in `archive`, run the following.

```sh
set -e
work=$(python3 scripts/indicis/prepare.py "$archive")
mkdir -p .aide/bin
GOWORK="$work" go build -tags indicis_backend -o .aide/bin/aide-indicis ./aide/cmd/aide
GOWORK="$work" go test -tags indicis_backend ./aide/pkg/store ./aide/pkg/codeindex
```

A normal AIDE build keeps Bolt and Bleve and rejects either experimental
Indicis setting. Until matching modules are published, use the workspace
above for RC7. Running `go mod tidy` (including via `make deps`) scans
optional imports and can select an older, incompatible SDK.

## Select a checkout index

Set `code.experimental_backend` or `AIDE_CODE_EXPERIMENTAL_BACKEND` on
the process that owns the checkout index. If a daemon is running, restart
it with the chosen build and setting. Remote commands use the daemon's
selection. Changing only the client environment leaves the daemon unchanged.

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

The first run builds the selected index from source. No profile converts
another in place. To switch back, restore the previous setting and run
`"$aide" code reconcile` to catch up with changes made while that profile
was idle. Survey results use their existing store. Rerun the survey when
you want results from the refreshed code index. Memories, decisions and
findings retain their existing storage.

## Operations and recovery

The default search reader uses a 32 MiB budget. Set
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
marker or use older recovery tools on RC7 compact columns.
