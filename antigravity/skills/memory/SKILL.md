---
name: memory
description: Review, search, update, or remove persistent project and personal memories and decisions managed by AIDE
triggers:
  - review memories
  - manage memories
  - show memories
  - list memories
  - what do you remember
  - memory status
allowed-tools: Bash(./.aide/bin/aide memory *) Bash(./.aide/bin/aide decision *) Bash(./.aide/bin/aide anchor *)
---

# Memory

Review, search, add, or retire persistent memories and architectural decisions stored in AIDE across sessions.

## Inspect What Is Remembered

Summarize stored context in plain language rather than dumping raw IDs or internal tags unless asked:

1. **Project memories** describe past experience. Browse `memory_list` or `memory_search` with `compact=true`, then use `memory_get` by ID. The CLI equivalent starts with `./.aide/bin/aide memory list --compact`.
2. **Architectural decisions** govern work. Browse `decision_list` with `compact=true, effective=true` or use `decision_search` for terms. Expand a known topic with `decision_get` and `effective=true`. The CLI equivalent starts with `./.aide/bin/aide decision list --compact --effective`.
3. **Personal preferences and guidance (Loom):** When checking user-level preferences across projects, run:
   ```bash
   ./.aide/bin/aide memory --layer=personal list --format=json
   ./.aide/bin/aide decision --layer=personal list --format=json
   ```

Group the summary clearly into **Project Decisions**, **Project Memories** (learnings, gotchas, abandoned approaches, recent sessions), and **Personal Preferences** when present.

## Add, Update, or Remove Records

Follow the dedicated AIDE workflow for the requested change:

- **Save a fact, learning, gotcha, or personal preference** → Follow the `memorise` skill (verify codebase claims against current files first, and include provenance tags such as `source:user` or `source:discovered` plus `verified:true`/`verified:false`).
- **Record or update a standing rule or architectural choice** → Follow the `decide` skill (`./.aide/bin/aide decision set <topic> "<decision>" --rationale="<why>"`, or `--layer=personal` for personal rules).
- **Retire or delete an outdated or wrong memory** → Follow the `forget` skill (`./.aide/bin/aide memory tag <ID> --add=forget` for reversible retirement after confirming the matching record, or `aide memory delete <ID>` only when explicitly requested).
