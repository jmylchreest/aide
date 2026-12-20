# Memory System

Memories persist across sessions and auto-inject at session start. They let your AI assistant remember your preferences, patterns, and context without you having to repeat yourself.

## How It Works

```
You: remember that I prefer vitest for testing
# Next session...
You: what testing framework should I use?
AI: Based on your preferences, you prefer vitest for testing.
```

## Keeping credentials out of stored context

AIDE scans new and edited memories and decisions locally. It replaces detected credentials and standalone copies in memory content, decision text, rationale and details with `[REDACTED-SECRET]` and scans the whole record again before saving. This also covers session capture, promoted memories and personal stores. Use a reference such as `$DB_PASSWORD` where possible.

AIDE scans fields independently so formatting in one field cannot change how it interprets another. It uses the credential capture from Titus to find copies across fields, even when the detector matches a larger expression. It looks for standalone copies of the original and decoded forms, including URL-encoded and JSON-escaped credentials and the password in an HTTP Basic header. It also checks for copies without trailing punctuation. This preserves unrelated words that contain a short password.

AIDE recognises credential names at word boundaries, including camel case (`accessToken`), underscores (`access_token`) and hyphens (`access-token`). It checks Basic, Bearer, Token and API key credentials in Authorization headers and quoted configuration fields. If masking would break a valid JSON object or array, AIDE rejects the write.

AIDE checks literal curl examples in prose, shell commands and comments without executing them. It recognises user and proxy credentials (`-u`, `--user`, `-U` and `--proxy-user`), including quoted options, combined short flags and line continuations. It also checks common Docker and Podman run and exec commands, explicit curl entrypoints, the curlimages/curl image and `kubectl exec` commands with a `--` separator. Git upstream options and container user IDs have separate meanings. Detection cannot cover every wrapper, alias, dynamically constructed command or string passed to another shell. Use references instead of pasting credentials.

AIDE rejects ambiguous credentials (including multiline assignments, unquoted YAML values with spaces or continuation lines, YAML tags and block values, and incomplete or joined shell arguments), unsafe metadata, incomplete private keys, records whose primary text would be empty after masking, and any record that fails the second scan. A matcher warning without a detection triggers one retry with a fresh matcher. Shared imports and exports reject flagged records to preserve their exact contents. The secrets analyser reports findings without changing source files. Session capture omits raw shell commands, task descriptions and verbatim user messages.

Run `aide secrets audit` to check the current project and configured personal stores. The audit reads forgotten memories and historical decision revisions, and checks deletion markers. Deleting a legacy record with a detected credential in its identifier removes it locally without sharing a deletion marker. It reports the record kind, a short SHA-256 digest of the database key or personal file path, the field and the first matching rule. It exits with a nonzero status if it finds a match or cannot finish. It leaves stored records unchanged. Restart older daemons after upgrading to enable audits and in-place edits.

Detection is heuristic. An unlabelled password may look like ordinary text. The audit does not cover separate copies in old exports, backups, search indexes or external includes.

### Redaction and rejection counts

Run `aide observe summary --kind=redaction --since=24h` to count project records sanitised before writing. This measures redactions, including those before a subsequent storage failure. It counts a record once even when multiple values change.

Run `aide observe summary --kind=rejection --since=24h` to see project counts by reason and operation. Add `--json` for scripts. Use `aide observe list --kind=rejection --category=scan_timeout` to inspect recent timeouts.

AIDE records one event for a final rejection. The categories are `secret_detected`, `scan_timeout`, `scan_failed` and `validation_failed` (decision structure or metadata). Counts follow observation retention. Scans that recover on retry and read-only audits do not count. Recording is best effort.

Set `AIDE_DEBUG=1` or create `.aide/.debug` to log operation and reason in `.aide/_logs/debug.log`. Personal-store rejections stay out of project observations and use debug output on stderr with `AIDE_DEBUG=1`.

## Memory Categories

Memories are organized by category:

- `learning`\
  Things you've learned
- `decision`\
  Choices you've made
- `session`\
  Session-specific context
- `pattern`\
  Recurring patterns
- `gotcha`\
  Things to watch out for
- `discovery`\
  New findings
- `blocker`\
  Blockers encountered
- `issue`\
  Issues found
- `abandoned`\
  Approaches that were tried and abandoned (prevents repeating failed directions)

## Memory Scoping

Tags control when and where memories are injected:

| Tag              | Scope                      | Behavior                                             |
| ---------------- | -------------------------- | ---------------------------------------------------- |
| `scope:global`   | All projects, all sessions | Injected at every session start, across all projects |
| `project:<name>` | Single project             | Injected only when working in the named project      |
| `session:<id>`   | Single session             | Groups memories from the same session                |

At session start, AIDE fetches:

1. All memories tagged `scope:global` (cross-project preferences)
2. All memories tagged `project:<current-project>` (project-specific context)
3. Recent session groups (memories sharing a `session:*` tag)

Memories without scope tags are still searchable via `memory_search` but won't be auto-injected.

## Auto-Injection

| Event              | What Gets Injected                                                             |
| ------------------ | ------------------------------------------------------------------------------ |
| Session Start      | Global memories, project memories, project decisions, recent session summaries |
| Subagent Spawn     | Global memories, project memories, project decisions                           |
| Context Compaction | State snapshot to preserve across summarization                                |

## Session Summaries

Session summaries are automatically captured when a session ends with meaningful activity (files modified, tools used, or git commits made).

## CLI Commands

```bash
aide memory add --category=learning --tags=testing "Prefers vitest"
aide memory search "authentication"
aide memory list --category=learning
aide memory delete <id>
aide memory reindex                      # Rebuild search index
aide memory export --format=markdown     # Export to markdown
```

## Skills for Memory

| Skill            | Trigger                        | Purpose                             |
| ---------------- | ------------------------------ | ----------------------------------- |
| `/aide:memorise` | `remember I prefer vitest`     | Store info for future sessions      |
| `/aide:recall`   | `what testing framework?`      | Search memories and decisions       |
| `/aide:forget`   | `forget the old auth decision` | Soft-delete or hard-delete memories |

## Memory Scoring

When memories are injected at session start, they are ranked by a computed priority score. Higher-scoring memories are injected first, ensuring the most important context is always present within the injection limits.

The score is computed from four weighted components:

| Component      | Weight | Description                                                           |
| -------------- | ------ | --------------------------------------------------------------------- |
| **Category**   | 50%    | Base importance by category (user prefs > abandoned > blockers > ...) |
| **Recency**    | 25%    | Exponential decay with 30-day half-life                               |
| **Provenance** | 15%    | Boost for user-stated or verified memories                            |
| **Access**     | 10%    | How frequently the memory is retrieved                                |

For full details, see [Memory Scoring](./memory-scoring.md).
