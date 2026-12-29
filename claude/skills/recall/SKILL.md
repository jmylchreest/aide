---
name: recall
description: Search memories and decisions to answer questions about past learnings, choices, and context
triggers:
  - what did we
  - what was
  - what is the
  - do you remember
  - did we decide
  - recall
  - have I mentioned
  - how do I like
  - from memory
  - previously
---

# Recall

Search stored memories and decisions to answer questions about past learnings, architectural choices, patterns, and project context.

## MCP Tools

### Search Memories

| Tool | Purpose |
|------|---------|
| `memory_search` | Full-text search (fuzzy, prefix, substring matching) |
| `memory_list` | List memories, optionally filtered by category |
| `memory_get` | Read a project memory by exact ID |

### Get Decisions

| Tool | Purpose |
|------|---------|
| `decision_get` | Expand a topic with `effective=true` to include inherited rules and admitted personal defaults |
| `decision_search` | Find governing topics by keyword, symbol or path |
| `decision_list` | Browse governing topics with `compact=true, effective=true` |
| `decision_history` | Get all versions of a decision |

## Personal preferences

For “How do I like my reviews?”, look for descriptive preferences in personal memories and standing instructions in personal decisions. If both exist, distinguish what the user likes from what they asked the agent to do. An empty decision list cannot rule out a saved preference.

For a standing instruction, use `aide decision --layer=personal get TOPIC --format=json` or `aide decision --layer=personal list --format=json`. Inspect `store_id` and `tags` to identify where the instruction lives and where it applies. Add `--project=NAME` to list decisions explicitly tagged for that project. For the decisions that apply in the current checkout, use `aide decision get TOPIC` to see the effective view.

For a user-specific fact, preference or observation, use `aide memory --layer=personal list --format=json`. Add `--personal-store=ID` to inspect a named store or `--project=NAME` to find explicitly project-tagged memories.

## Workflow

1. Identify whether the question concerns a rule, a past observation or both.
2. For rules, expand a known topic directly. Search for likely terms or browse the effective list when the topic is unknown. Read the full decision before relying on a preview.
3. For observations, search or list with `compact=true`, then open relevant IDs with `memory_get`. Compare dates and verify against the current code.
4. Keep rules and experience distinct. Decision scope, precedence and supersession govern even when a newer memory describes a different practice.

## Instructions

When the user asks about previous context:

1. **For architectural/design questions** (testing, auth, database, etc.):
   - Use `decision_get` with topic (e.g., "testing") and `effective=true`
   - If unsure of the topic, use `decision_search` or browse `decision_list`

2. **For learnings/patterns/gotchas:**
   - Use `memory_search` with query (e.g., "ESM imports")

3. **When answering:**
   - Cite the source (memory or decision)
   - Include the date for context
   - Note if something was updated/changed

## Examples

**User:** "What testing framework did we decide on?"
→ Use `decision_get` with topic="testing" and effective=true
→ Answer with the decision and rationale

**User:** "What was the issue with ESM imports?"
→ Use `memory_search` with query="ESM imports"
→ Answer with the learning

**User:** "What approach did we take for auth?"
→ Use both `decision_get` (topic="auth", effective=true) and `memory_search` (query="auth")
→ Combine both sources in answer

## Failure Handling

If no results found:

1. **Try alternative terms** - search with synonyms or related keywords
2. **Broaden the search** - browse `decision_list` for rules or `memory_list` for history
3. **Report clearly**: "No memories or decisions found for '<topic>'. This may not have been recorded previously."

## Notes

- This skill is READ-ONLY - searches but doesn't modify
- Decisions are structured (topic → decision + rationale)
- Memories are freeform learnings, gotchas, patterns
- Respect applicable decisions. A more recent observation can explain why a rule needs revisiting without superseding it.
