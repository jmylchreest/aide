# Static Analysis

AIDE includes 5 built-in static analysers that detect code quality and security issues without external tools.

## Analysers

| Analyser     | Detects                                                                  | Severities        |
| ------------ | ------------------------------------------------------------------------ | ----------------- |
| `complexity` | High cyclomatic complexity functions                                     | warning, critical |
| `coupling`   | High fan-in/fan-out, import cycles                                       | warning, critical |
| `secrets`    | Hardcoded API keys, tokens, passwords                                    | critical, warning |
| `clones`     | Duplicated code blocks (copy-paste detection)                            | warning, info     |
| `security`   | SQL injection, XSS, command injection, path traversal, weak crypto, SSRF | warning, critical |

### Security Analyser

The security analyser uses regex-based pattern matching with rules from [language packs](./grammar.md). Rules ship for 10 languages (Go, Python, JavaScript, TypeScript, Java, C, C#, PHP, Ruby, Rust) covering categories like `injection`, `exec`, `traversal`, `crypto`, `ssrf`, `deserialize`, and `config`. Comments are automatically skipped to reduce false positives.

## Running Analysis

```bash
aide findings run all                     # Run all analysers
aide findings run complexity              # Run specific analyser
aide findings run security                # Run security analyser
aide findings run all src/                # Scope to directory
```

When filtering results, both `--analyser=` and `--analyzer=` are accepted.

## Querying Findings

```bash
aide findings stats                      # Overview: counts by analyser and severity
aide findings list --severity=critical   # All critical findings
aide findings list --file=src/auth       # Findings in specific files
aide findings search "AWS"               # Search findings by keyword
```

## Accepting (Dismissing) Findings

Findings that are noise or irrelevant can be accepted (dismissed). Accepted findings are hidden from `list`, `search`, and `stats` output by default.

```bash
aide findings accept <id1> <id2>              # Accept specific findings by ID
aide findings accept --analyzer=clones        # Accept all clone findings
aide findings accept --severity=info          # Accept all info-severity findings
aide findings accept --file=cmd/              # Accept findings in a path
aide findings accept --all                    # Accept everything

aide findings list --include-accepted         # Show accepted findings too
aide findings stats --include-accepted        # Include accepted in counts
```

## Code review findings

Record a confirmed issue when a review uncovers something the analysers missed.
For example, a client may lack a deadline required by the project's decisions.

```bash
aide findings report --file=src/client.rs --line=42 --title="Missing request deadline" \
  --evidence="The client waits indefinitely when the mock stalls." \
  --decision=client-timeout --severity=warning
aide findings list --analyzer=review
```

In aide-web, select **Review** under **All sources**. Select a finding to see
its evidence and ID in the detail panel. The category identifies the reporting interface
(MCP or CLI). A decision topic is an optional reference supplied by the reviewer.
Keep sensitive data out of evidence.

Reports belong to the current checkout. Repeating the same report through the
same interface returns its existing ID. Running the analysers leaves reviews
intact, even after a file moves. After verifying a fix, run `aide findings resolve ID` to remove that
review. It may be reported again if the bug returns. Accepting a finding keeps
it on record and hides it by default. Clearing all findings also clears reviews.

## MCP Tools

| Tool              | Purpose                                                         |
| ----------------- | --------------------------------------------------------------- |
| `findings_search` | Full-text search across findings                                |
| `findings_list`   | List findings filtered by analyser, severity, file, or category |
| `findings_stats`  | Codebase health overview with counts by analyser and severity   |
| `findings_report` | Record an evidence-backed review issue |
| `findings_resolve` | Remove a verified fixed review by ID |
| `findings_accept` | Accept (dismiss) findings by ID or filter                       |

## Auto-Run

When the file watcher is running (via `aide mcp`), the `complexity`, `secrets`, and `security` analysers are automatically re-run on changed files alongside code re-indexing.

## Typical Workflow

1. Use `/aide:patterns` to surface code health issues
2. Use `/aide:assess-findings` to triage. The AI reads actual code for each finding, accepts noise, and reports what remains actionable
