# aide-loom

Loom brings together decisions, memories, and guidance from explicitly configured local files. The standalone command and AIDE use the same Go provider. The name refers to weaving multiple threads of context into one.

Build with `make -C aide build-loom`, then run `./bin/aide-loom list`, `status`, or `prompt`. With no arguments, the command reads one JSON request from stdin and writes its JSON response to stdout.

See the [Loom user guide](../../../docs/docs/features/loom.md) for configuration, standard source policies, the wire contract, and aide-web provenance. The [scoring and ranking guide](../../../docs/docs/features/scoring-and-ranking.md) describes AIDE’s native ranking and how Loom uses it.
