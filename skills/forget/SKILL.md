---
name: forget
description: Soft-delete memories by adding/removing the forget tag, or hard-delete outdated memories
triggers:
  - forget this
  - forget that
  - forget memory
  - remove memory
  - delete memory
  - outdated memory
  - wrong memory
  - incorrect memory
  - supersede memory
  - obsolete memory
  - no longer true
  - no longer relevant
  - not true anymore
  - that was wrong
  - disregard
allowed-tools: Bash(./.aide/bin/aide memory *)
---

# Forget

**Recommended model tier:** balanced (sonnet) - this skill performs straightforward operations

Manage outdated, incorrect, or obsolete memories by soft-deleting (tagging with `forget`) or hard-deleting them.

Check that the user wants an existing record retired or corrected. “I forgot” asks for help recalling something. “Don’t save this” concerns the current message. Neither authorises changes to existing records.

## Find the records

Search the current project and read the full content, ID and tags of each candidate.

```bash
./.aide/bin/aide memory search "<keywords>" --full --limit=50
```

Match the purpose of the record to the user's request. For example, a memory created to exercise the memory CLI qualifies as a test fixture. A testing guideline or a command log mentioning the fixture has a different purpose. Flag mixed-content session summaries because tagging one affects the whole summary.

## Confirm the scope

An explicit instruction covering IDs or records already shown confirms those records. For additional or ambiguous candidates, show the ID, relevant content and tags together and ask which to include. A request to forget authorizes reversible retirement. Permanent deletion requires an explicit request covering the selected records.

## Apply and verify

Before tagging each memory, you must match its ID and content to the confirmed selection. After each tag edit, you must capture the returned ID because the CLI can assign a new one.

```bash
./.aide/bin/aide memory tag <MEMORY_ID> --add=forget
```

Verify that the record drops out of normal results and remains recoverable with the forget tag. Match the full content and returned ID. Bound queries by category or search term on large stores. Report successes and any unresolved records individually if a batch fails. After an error, re-read the record before retrying. If the record is still active and tagging keeps failing, report the error and leave the record recoverable.

To restore a forgotten memory, use its current ID.

```bash
./.aide/bin/aide memory tag <CURRENT_ID> --remove=forget
```

For explicitly requested permanent deletion, use `./.aide/bin/aide memory delete <MEMORY_ID>`. When the user supplies a correction, retire the obsolete memory first and store the verified correction as a separate active memory with its scope and provenance.
