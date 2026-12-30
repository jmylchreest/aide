# Indicis 0.3.2 on the AIDE memory workload

On 30 December 2026 we repeated the [snapshot assessment](aide-snapshot.md)
on Linux amd64 with Go 1.27.5 and `GOMAXPROCS=4`. Both Indicis versions
returned 252 of 252 eligible memory hits and ranked an eligible result
first on all 29 queries. Bleve returned 238 and ranked 27 first. The
new planner substantially improved selective synthetic queries. Most
real memory queries still scanned the whole collection.

## Project copy

We checked file hashes before and after copying the active checkout
and project stores. Each migration started from its own copy. We ran
all three snapshot tests on each profile, then repeated the memory test
sequentially. The table uses the second run, with three laps per group.
Times are p50 / p95 in milliseconds with the store open. The two smaller
groups have just 15 timed observations each. Treat the tails as estimates.

| Query | Bleve | 0.3.0 | 0.3.2 |
|---|---:|---:|---:|
| Literal (19) | 5.94 / 22.06 | 61.89 / 285.12 | 54.47 / 262.83 |
| Scattered words (5) | 6.13 / 15.22 | 63.20 / 362.93 | 75.25 / 397.72 |
| Typo (5) | 2.77 / 12.85 | 291.50 / 503.26 | 257.17 / 418.61 |

In the full run both Indicis builds had identical measured accuracy
across all 20 code, memory, findings and survey groups. For example,
399 of 400 split identifiers ranked first. The tests measure rediscovery
and coverage. They cannot establish relevance for arbitrary questions.

A separate diagnostic run used both readers on copies of the **same
0.3.0 store**. We replaced the native search call in `indicisDomain.pages`
with `SearchWithDiagnostics` in a temporary Go overlay. The counters
include both passes, pagination and all three laps. They count native
calls, so a single user query can contribute multiple samples.

| Planner outcome | 0.3.0 | 0.3.2 |
|---|---:|---:|
| Field analyser fallback | 84 | 69 |
| Explicit syntax fallback | 30 | 30 |
| Postings admitted all 34,394 rows | 0 | 9 |
| Postings narrowed the scan to 1,703 rows | 0 | 6 |

AIDE sets fuzzy matching for eligible words even on the pass requiring
full literal coverage. Many terms lack the three disjoint triples needed
to safely handle two edits. AIDE also sends explicit alternatives for
multiple words. Both situations can disable candidate pruning. Keeping
the exact and partial passes preserves the measured recall. We requested
[pruning from mandatory literal filters](https://github.com/jmylchreest/indicis/issues/253)
as a separate improvement.

## Synthetic control

We ran the [same benchmark source](https://github.com/jmylchreest/indicis/blob/v0.3.2/go/paged_fields_bench_test.go)
in each tagged Go SDK with its matching native module, CGO disabled,
100 warm iterations and 34,121 generated rows. Each case checked ordered
results against exhaustive search before and after timing. Both the
8 and 32 MiB budgets passed. Here are the 8 MiB p50 / p95 times in ms.
The old reader examined all rows in every case.

| Probe | 0.3.0 | 0.3.2 | Rows examined in 0.3.2 |
|---|---:|---:|---:|
| Hit | 25.32 / 29.96 | 0.47 / 0.55 | 58 |
| Miss | 25.34 / 29.55 | 0.21 / 0.37 | 0 |
| Typo | 40.61 / 51.34 | 0.50 / 0.72 | 58 |
| Shared prefix hit | 31.37 / 46.02 | 0.44 / 0.72 | 54 |
| Shared prefix miss | 32.54 / 43.45 | 0.54 / 0.90 | 54 |

## Migration and recovery

The CLI reported identical bytes for both versions across memory search
(19,181,560), findings (805,014), survey (661,223) and code (7,084,754).
These figures exclude the authoritative Bolt memory store and backups.
One migration per version took 7.70 s with 411 MiB peak RSS on 0.3.0 and
5.29 s with 407 MiB on 0.3.2. Cache state and run order can affect those
numbers. A separate migrated copy accepted a new memory. Fresh CLI
processes retrieved it by ID and search before and after rolling all
four domains back. Rollback took 16.56 s and peaked at 172 MiB.
