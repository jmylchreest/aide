# Search and migration on a copy of AIDE

This comparison uses one offline AIDE checkout on Linux amd64, Go 1.27.5
and the Indicis 0.3.0 SDK and native release. The reference commit is
`316cfb8`. We measured the existing Bolt and Bleve profile, that commit's
Indicis profile, and the tuned branch. Each migration started from a fresh
copy of the same Bolt and Bleve files. These tests never migrated the original project.

## Search results

A hit means that the expected name or content appeared first. These
are deterministic rediscovery tests. They measure the requested spelling,
word coverage or filter, and cannot tell us which of several plausible
answers a developer would prefer. Short symbol probes ask for one result.
Other searches request ten. The memory labels use only eligible records
and count identical session messages once.

| Probe | Queries | Bleve | Prior Indicis | Tuned Indicis |
|---|---:|---:|---:|---:|
| Symbol name, at least six characters | 400 | 394 | 393 | 399 |
| Short symbol | 237 | 195 | 195 | 235 |
| Symbol prefix | 400 | 100 | 111 | 141 |
| Symbol infix | 400 | 189 | 217 | 219 |
| Identifier split into words | 400 | 11 | 345 | 399 |
| Findings title | 100 | 76 | 63 | 100 |
| Findings word pair | 100 | 99 | 89 | 100 |
| Survey name | 100 | 4 | 100 | 100 |
| Survey word pair | 60 | 59 | 44 | 60 |
| Survey word | 45 | 41 | 42 | 45 |
| Findings and survey filename filters | 200 | 1 | 1 | 200 |
| Memory literal | 19 | 18 | 18 | 19 |
| Memory words in any order | 5 | 4 | 2 | 5 |
| One-edit memory typo | 5 | 5 | 3 | 5 |

All three profiles also passed the 100 single-word findings probes,
200 filtered lists and 10 analyzer lists. The two Bleve title parse
failures count as misses. The filename row uses pre-fix Bleve.
Both engines now support literal substrings in the file option and
preserve exact `file:` lookups. Across all memory probes the tuned
profile returned 252 relevant hits out of 252 possible slots, up from
197 with prior Indicis and 238 with Bleve. Six literal probes had an
eligible non-session match. All six ranked one first. One out of three scattered-word
probes with a non-session match returned one first.

The original Bleve code index had 5,219 documents but none of their IDs
matched the current symbols. We rebuilt from the Bolt symbols for a fair
baseline. Rebuilding can change the order of tied fragments. On open
AIDE now checks both ends of the ID range in addition to the count.
Reconciliation checks membership for every live ID while permitting
concurrent reads of a healthy index. These checks do not prove equality
of the contents under an unchanged symbol ID.

## Query costs

Times below are milliseconds per in-process search with open stores. The source
copy, process startup and initial verification are excluded. The code
and structured comparisons used three interleaved trials, with five
timed laps per structured group. The tuned code column uses the final
run with the wider split window. The memory comparison uses three laps
over each small query set with `GOMAXPROCS=4`. Host load and filesystem caching varied.
Treat small latency differences as noise.

| Probe | Bleve p50 | Prior Indicis p50 | Tuned p50 | Tuned p95 |
|---|---:|---:|---:|---:|
| Long name | 2.70 | 0.30 | 0.30 | 2.03 |
| Short name | 2.34 | 3.41 | 1.96 | 5.11 |
| Prefix | 2.39 | 1.59 | 0.99 | 2.08 |
| Infix | 2.06 | 0.49 | 0.25 | 1.33 |
| Split identifier | 2.95 | 0.35 | 0.18 | 1.13 |
| Findings title | 0.09 | 1.70 | 2.03 | 3.86 |
| Findings filtered list | 1.44 | 5.59 | 0.50 | 0.76 |
| Survey name | 0.006 | 0.22 | 0.13 | 0.39 |
| Survey word pair | 0.04 | 1.04 | 1.41 | 1.99 |
| Survey filtered list | 1.65 | 7.52 | 0.61 | 1.18 |
| Memory literal | 7.44 | 353.42 | 55.63 | 259.57 |
| Memory words in any order | 7.15 | 1,135.75 | 59.72 | 317.63 |
| Memory typo | 2.14 | 418.69 | 248.92 | 387.86 |

Memory open time fell from 4.92 to 0.89 seconds. A separate full
verification fell from 4.34 to 0.39 seconds. The Bleve memory timings
use the rebuilt rollback index. The memory latency difference is
especially large for fuzzy matches and sparse results, which can
require both passes.

### Why these settings

- Code search uses the spelling and the definition to resolve ties
  within its candidate window. For split identifiers a 64-candidate
  minimum recovered all 3,386 eligible names in the first ten and put
  all 3,318 available definitions first. A minimum of 20 missed one.
  Raising it to 128 cost more allocations with no further gain. Other
  queries retain the 20-candidate minimum. The requested limit still
  applies to returned results.
- Weighted reciprocal rank fusion of literal and subsequence rankings
  at 3 to 1 reduced short-name hits from 235 to 194 and split-name
  hits from 399 to 393. It improved infix top-ten hits from 359 to 364
  but took 3.69 to 4.98 ms at the median. Keep one engine for code.
  The other domains rank within one collection so AIDE can enforce
  filters and exclusions before counting results.
- Code keeps its 32 MiB reader budget. A separate cache of decoded
  symbol pages uses an estimated 1/32 of the configured budget up to
  1 MiB and is disabled in lazy mode. Publication invalidates it even
  if only line numbers changed. Fully resident code was faster on this
  small tree but its cost grows with the collection.
- Findings and survey keep 8 MiB per reader. Full residency helped
  multi-word searches but slowed single-word findings queries from
  0.11 to 0.65 ms and survey names from 0.13 to 0.71 ms. Performing
  the filters before reading record payloads cut list latency. Title
  and name preferences cost time on multi-word queries.
- Memory uses a 16 MiB budgeted reader. The decoded ranges measured
  about 13.3 MB. Verifying 4,096 keys at a time amortizes range reads
  and still checks every ID and fingerprint. Larger caches alone did
  little for text search. Try all literal terms first, then search the
  remaining records for partial and fuzzy hits. One-edit whole tokens
  outrank more distant prefix completions. This preserves recall when
  exclusions and duplicate sessions remove top results.
- Memory queries still trail Bleve. A plain selective query on the
  weighted literal and token fields examined all 34,121 rows despite
  published postings. The paged planner reported `field_analyser`.
  See [Indicis #246](https://github.com/jmylchreest/indicis/issues/246).
  Removing the token field would lose typo recovery.

## Migration and disk

Two alternating runs per build used `aide storage migrate --apply`
on fresh copies. Time covers converting the existing records, checking
them and retiring eligible files. It excludes copying the project.
No source parsing or new survey was needed.

| Metric | Prior Indicis | Tuned Indicis |
|---|---:|---:|
| Elapsed seconds | 18.55, 17.51 | 14.47, 7.19 |
| CPU seconds | 7.59, 8.02 | 3.92, 3.90 |
| Peak RSS in MiB | 405, 413 | 404, 382 |

The following are logical file bytes. Both Indicis builds produced the
same totals. They include profile files, guards and the protected Bolt
snapshot for findings. They exclude inactive databases, unrelated
checkout data and synchronization conflicts. Allocated blocks fell
from 439,128,064 to 256,180,224 bytes. Reflinks can share those blocks.

| Domain | Original Bolt and Bleve | Migrated |
|---|---:|---:|
| Memory, including the unchanged 233,472,000-byte Bolt primary | 360,009,407 | 252,591,077 |
| Code | 91,546,711 | 7,084,834 |
| Survey | 17,392,620 | 661,564 |
| Findings, including 17,305,600 retained bytes after migration | 18,004,750 | 18,110,722 |
| Total | 486,953,488 | 278,448,197 |

Memory search alone uses 19,118,940 bytes. Packed code includes
4,782,404 bytes of primary data, 36,632 bytes of locators and checksum,
and 2,265,718 bytes of search data. The active findings collection
uses 805,014 bytes. No new Indicis format or reindex is required for
these query changes.

In a full rollback the rebuilt Bleve memory index fell from
1,699,859,737 to 128,618,432 bytes. Elapsed time fell from 128.97
to 21.09 seconds and peak RSS from 1,567 to 171 MiB in those runs.
Storing the fingerprints with their documents avoids rewriting all
internal values for each batch. Existing legacy fingerprints remain
readable. Rebuilding can reorder ties. A comparison of 104 searches
across the two Bleve formats preserved all 253,782 returned IDs and
scores within 1e-10.

### Record checks

We compared primary records on the original copy, after migration
and after rollback. The audit matched 34,121 memories, 51 decision
revisions, six tombstones, 396 dispositions, 978 archived findings,
500 checkout findings including 62 acceptances, 645 survey rows,
775 files, 5,219 symbols and 68,412 references. We compared code
records by typed fields, treating absent and empty lists of symbol IDs
as equivalent. Eight sibling or conflict databases remained unchanged.

A separate copy exercised insert, update, delete, review, acceptance,
decision history, per-file code replacement, reference changes and
survey metadata. We verified the resulting state on the same owner,
after reopening and after rollback. The initial checkout had no manual
reviews, so the update test added one before verifying it.

## Reproduce the search probes

Use the [release workspace](README.md) and an offline, main-checkout
project copy that has `.git/aide-checkout-id` and the matching
`.aide/memory/checkouts/` entry. Use independent copies for each
profile. The tests copy the requested stores into private test
directories before opening them. They skip unless explicitly enabled.

```sh
export AIDE_BENCH_SNAPSHOT=/path/to/offline/copy
GOMAXPROCS=4 GOWORK="$work" go test -count=1 -tags indicis_backend \
  -run '^Test(CodeSearch|Structured|Memory)Snapshot$' -v ./aide/pkg/store
```

Keep logs private. The tests report aggregate results. AIDE can still
log paths and identifiers when opening a damaged index. The labels for
memory use AIDE terminology and skip targets absent from the corpus.
Use the same eligible query set for a comparison.
