# aide-loom

Loom brings together decisions, memories, and guidance from explicitly configured local files. The standalone command and AIDE use the same Go provider. The name refers to weaving multiple threads of context into one.

Build with `make -C aide build-loom`, then run `./bin/aide-loom list`, `status`, or `prompt`. With no arguments, the command reads one JSON request from stdin and writes its JSON response to stdout.

Use `aide decision --layer=personal set` for a personal decision or `aide memory --layer=personal add` for a personal memory. Both write to a managed store. Use `aide-loom list` for the structured source inventory, or `aide decision --layer=personal get TOPIC --format=json` to inspect a specific revision's store and tags.

See the [Loom user guide](../../../docs/manual/features/loom.md) for configuration, standard source policies, the wire contract, and aide-web provenance. The [scoring and ranking guide](../../../docs/manual/features/scoring-and-ranking.md) describes AIDE’s native ranking and how Loom uses it.
