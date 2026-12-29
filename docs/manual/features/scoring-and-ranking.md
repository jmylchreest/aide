# Scoring and ranking

AIDE uses different ordering rules for stored memories, decisions, and text search. The same memory scorer handles records from the native store and [Loom](./loom.md#source-adjustments).

| Surface | What determines order |
| --- | --- |
| Session memory injection | AIDE checks explicit project tags and keeps untagged memories eligible. It then sorts eligible memories within each bucket by computed priority and applies the injection budget. |
| Decisions at session start | AIDE selects one revision per topic through the project, ancestor, and peer layers. Authored precedence then orders the selected decisions. |
| Recent session context | AIDE prefers the newest summary for each session when available and orders session groups by latest activity. |
| Full-text memory search | Search relevance depends on the query. The direct CLI search can expose the relevance score. |

## Memory priority and age

AIDE computes memory priority at read time using the record's stored inputs and the current time:

```text
score = 0.50 × category + 0.25 × recency + 0.15 × provenance + 0.10 × access
```

Scores range from 0 to 1. Category reflects the type of memory. Provenance is based on tags such as `source:user` and `verified:true`. Access grows logarithmically with retrieval count. A positive stored `priority` replaces the computed score. See [Memory scoring](./memory-scoring.md) for the category values and individual formulas.

**Recency affects the real session order.** It decays from the memory's creation time with a 30-day half-life. Its contribution is 0.250 at creation, 0.125 at 30 days, and 0.0625 at 60 days. An example from the AIDE store had a total score of 0.637, including 0.165 from recency. The score can change on the next read as the memory ages. Decay lowers its priority without removing the record. Use the `forget` tag to exclude a known incorrect memory from normal retrieval.

`aide memory list --scored` shows the component breakdown and sorted order. Memory scoring and recency decay are enabled by default. Disabling decay makes every memory's recency factor 1. Disabling scoring preserves chronological order from the store. See [Disable recency decay](./memory-scoring.md#disable-recency-decay) for the user and project config settings and the one-command override.

At session startup, AIDE renders decisions before memories. The CLI considers scoped global memories first when selecting memories within the [context budget](../getting-started/configuration.md#context-budget). The adapter applies the same limit to the rendered context, including decisions and guidance.

The project-memory bucket combines native and admitted Loom memories. Each bucket is ranked separately. In the blended bucket, the effective score is the base score in points plus the scope bias and configured source modifier. Equal scores preserve the input order. The scored CLI list is useful for inspecting values across a store. Session eligibility and budget determine which memories are actually included.

## Decision precedence

Decisions carry an authored integer `precedence`, set with `aide decision set --precedence=N` or supplied by a blueprint. A new topic defaults to `0`. An edit carries forward the previous revision's value when precedence is omitted.

At session startup, AIDE selects the latest revision per topic in each store, then resolves duplicate topics by origin. The active project wins over an ancestor, the nearest ancestor wins over farther ancestors, and the peer layer fills topics still available. Among those selected decisions, higher precedence comes first. A decision at precedence `100` or above enters the overriding decisions block. For example, a local decision at `0` still supplies its topic when a parent has a revision of that topic at `150`. An inherited decision on another topic at `125` can appear earlier in the session.

The agent uses applicability and explicit supersession when interpreting decisions. Age and retrieval count affect memory priority. Decision revisions use authored precedence and topic history. See [Decisions](./decisions.md) for applicability and inheritance examples.

## Search relevance

`aide memory search` ranks by how closely a memory matches the query. The direct CLI path can filter search relevance using `--min-score`. The daemon-backed CLI response currently lacks numeric relevance scores. Use `aide memory list --scored` to inspect the separate priority used for memory injection.
