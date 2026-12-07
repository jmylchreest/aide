---
name: memorise
description: Capture factual learnings and route durable preferences or rules to the appropriate decision store
triggers:
  - remember this
  - remember that
  - dont forget
  - memorise
  - note that
  - note this
  - save this
  - store this
  - for future
  - keep in mind
allowed-tools: Bash(./.aide/bin/aide memory add *) Bash(./.aide/bin/aide decision --layer=personal *) Bash(./.aide/bin/aide decision --layer=project *) Bash(./.aide/bin/aide anchor *)
---

# Memorise

**Recommended model tier:** balanced (sonnet) - this skill performs straightforward operations

Capture factual learnings, gotchas, and session summaries in the project memory store. Route durable preferences and shared project rules through the decision commands.

## How to Store

Use the `./.aide/bin/aide memory add` CLI command via Bash:

```bash
./.aide/bin/aide memory add --category=<category> --tags=<comma,separated,tags> "<content>"
```

**Binary location:** The aide binary is at `.aide/bin/aide`. If it's on your `$PATH`, you can use `aide` directly.

## Categories

- `learning` - Something discovered about the codebase or tools
- `decision` - A historical note about a decision. Use the decision commands for an active rule.
- `session` - Summary of a work session
- `pattern` - A reusable approach or pattern identified
- `gotcha` - A pitfall or issue to avoid in future
- `abandoned` - An approach that was tried and abandoned (see [Abandoned Approaches](#abandoned-approaches) below)

## When to Use

- End of a significant task or session
- After discovering something important about the codebase
- When a decision is made that should persist
- After solving a tricky problem (capture the solution)
- When user shares a preference or important information

## Examples

### Durable personal preference

“Remember to put my worktrees under `~/worktrees`” applies across the user's projects:

```bash
./.aide/bin/aide decision --layer=personal set worktree-location "Put my worktrees under ~/worktrees."
```

“For AIDE only, put my worktrees under `~/worktrees/aide`” adds a project tag:

```bash
./.aide/bin/aide decision --layer=personal set aide-worktree-location "Put my AIDE worktrees under ~/worktrees/aide." --tags=project:aide
```

Use a shared project decision for obligations such as “for this repo, everyone runs `make check` before merging”.

### Technical learning (project-specific, verified)

```bash
./.aide/bin/aide memory add --category=learning --tags=testing,vitest,project:myapp,session:abc12345,source:discovered,verified:true "Vitest requires .js extensions for ESM imports even for .ts files. Configure moduleResolution: NodeNext in tsconfig."
```

### Session summary

```bash
./.aide/bin/aide memory add --category=session --tags=auth,api,project:myapp,session:abc12345,source:discovered "Implemented JWT auth with 15min access tokens, 7day refresh tokens in httpOnly cookies. Files: src/auth/jwt.ts, src/middleware/auth.ts, src/routes/auth.ts"
```

### Gotcha (global - applies everywhere)

```bash
./.aide/bin/aide memory add --category=gotcha --tags=hooks,claude-code,scope:global,source:discovered,verified:true "Hooks must not write to stderr - Claude Code interprets any stderr as error. Debug logging must go to files only."
```

### Unverified external claim

```bash
./.aide/bin/aide memory add --category=learning --tags=api,stripe,project:myapp,source:user,verified:false "Stripe webhook signatures use HMAC-SHA256 with the whsec_ prefix."
```

## Instructions

When the user invokes `/aide:memorise <something>`:

1. Parse what they want to remember
2. **Verify factual claims before storing** (see [Verification Before Storage](#verification-before-storage-anti-poison) below)
3. Identify whether the request gives a durable instruction or records a fact or event.
   - A user preference goes to `decision --layer=personal set`. Use the default personal store unless the user selects a named store with `--personal-store=ID`. Add `project:<name>` for an explicit boundary such as “for this project” or “for AIDE only”. Leave it off for general wording even during a session in that repo. Resolve “this project” with `aide anchor --json` and use `identity.projectName`. Ask when the audience or named project is ambiguous. Verify with `decision --layer=personal get TOPIC --format=json`.
   - A requirement shared by developers goes to `decision --layer=project set`. Use it for build standards, operating policies, and product choices.
   - Project learnings, gotchas, and session summaries go to `memory add`. Apply the appropriate category, project and session tags, and verified provenance. Verify the command returned a memory ID.
4. Report the recorded content and destination. For personal and project decision examples and tag replacement semantics, see the `decide` skill.

Keep content concise - aim for 1-3 sentences unless it's a complex session summary.

## Verification Before Storage (Anti-Poison)

Memories persist across sessions and influence future behaviour. Storing incorrect information is **worse than storing nothing** — it creates compounding errors. Before storing any memory, verify its claims.

### What to Verify

| Claim Type                | Verification Method                                   | Example                                        |
| ------------------------- | ----------------------------------------------------- | ---------------------------------------------- |
| **File exists**           | Use Glob or Read to confirm                           | "Config is in src/config.ts"                   |
| **Function/class exists** | Use Grep or code search                               | "Use `parseToken()` from auth.ts"              |
| **Function signature**    | Read the file, check the actual signature             | "parseToken takes a string and returns Claims" |
| **API behaviour**         | Check the implementation or tests                     | "The /users endpoint requires auth"            |
| **Dependency/version**    | Check package.json, go.mod, etc.                      | "Project uses Vitest v2"                       |
| **Build/test command**    | Confirm the script exists in package.json or Makefile | "Run `npm run test:e2e` for integration tests" |

### What Does NOT Need Verification

- **User preferences** — The user is the authority ("I prefer tabs over spaces")
- **Session summaries** — Recap of what just happened in the current session
- **Opinions/decisions** — Architectural choices made by the user ("We chose Postgres")
- **External facts** — Things not checkable against the codebase ("React 19 uses...")

### Verification Workflow

```
Is it a codebase claim (file, function, path, command, behaviour)?
├── No → Store directly with source:user or source:stated
└── Yes → Can you verify it right now?
          ├── Yes → Verify it
          │         ├── Correct → Store with verified:true
          │         └── Wrong → Inform user, do NOT store. Offer corrected version.
          └── No (e.g., external service, runtime behaviour)
                    → Store with verified:false, note unverified
```

### Verification Rules

1. **NEVER store a codebase claim without checking** — If the user says "the auth middleware is in src/middleware/auth.ts", confirm the file exists before memorising.
2. **If verification fails, do NOT store** — Tell the user what you found instead and offer to store the corrected version.
3. **If you cannot verify** (e.g., claim about runtime behaviour, external API), store it but tag with `verified:false`.
4. **Err on the side of not storing** — A missing memory is recoverable; a wrong memory causes future errors.

### Example: Verified vs Rejected

**User says:** "Remember that the database schema is defined in db/schema.sql"

**Verification steps:**

1. Check: does `db/schema.sql` exist? → Use Glob to search
2. If yes → Store with `verified:true`
3. If no → "I checked and `db/schema.sql` doesn't exist. I found `database/migrations/` instead. Would you like me to store that instead?"

## Provenance Tags

Always include provenance tags to track the origin and verification status of memories:

| Tag                 | Meaning                                  | When to Use                                      |
| ------------------- | ---------------------------------------- | ------------------------------------------------ |
| `source:user`       | User explicitly stated this              | User preferences, direct instructions            |
| `source:discovered` | Agent discovered this by examining code  | File paths, function signatures, patterns found  |
| `source:inferred`   | Agent inferred this from context         | Behaviour deduced from code, not directly stated |
| `verified:true`     | Codebase claim was checked and confirmed | After successful verification                    |
| `verified:false`    | Claim could not be verified against code | External facts, runtime behaviour                |

### Provenance Rules

- Every memory MUST have exactly one `source:` tag
- Codebase claims MUST have a `verified:` tag
- User preferences and opinions do NOT need `verified:` tags (user is authoritative)

## Failure Handling

If `./.aide/bin/aide memory add` fails:

1. **Check error message** - common issues:
   - Database not accessible: ensure aide MCP server is running
   - Invalid category: use one of `learning`, `decision`, `session`, `pattern`, `gotcha`
   - Empty content: content must be non-empty

2. **Retry with fixes** if the issue is correctable

3. **Report failure** if unable to store:
   ```
   Failed to store memory: <error details>
   Please check aide MCP server status.
   ```

## Verification

A successful memory add returns:

```
Added memory: <ULID>
```

You can verify by searching for the memory:

```bash
./.aide/bin/aide memory search "<key term from content>" --limit=1
```

## Scope Tags

Use scope tags to control when memories are injected:

| Tag              | When to Use                           | Injection                |
| ---------------- | ------------------------------------- | ------------------------ |
| `scope:global`   | Learnings relevant to any session using this store | Every eligible session using this store |
| `project:<name>` | Project-specific learnings            | Sessions in that project |
| `session:<id>`   | Context for this work session         | Recent session injection |

### Tagging Rules

- **Personal preferences** use the personal decision layer. A memory’s `scope:global` tag controls injection and leaves the record in its project store.
- **Project learnings** (API patterns, testing approach): Add `project:<name>,session:<id>`
- **Session summaries**: Add `project:<name>,session:<id>` with `category=session`

Get the project name from the git remote or directory name. Session ID is available as `$AIDE_SESSION_ID` (set by aide hooks) or `$CLAUDE_SESSION_ID` (Claude Code native).

## Abandoned Approaches

When an approach is tried and abandoned during implementation, debugging, or design, record it as an `abandoned` memory. This prevents future sessions from repeating the same failed approach.

### When to Record

- You try an implementation approach and it fails or is rejected
- You explore a design direction and discover it won't work
- The user explicitly abandons a direction (e.g., "let's not do it that way")
- A dependency or library is evaluated and rejected

### Content Template

Use this structured format:

```
ABANDONED: <what was tried>
REASON: <why it was abandoned>
ALTERNATIVE: <what was done instead, or "none yet">
CONTEXT: <any useful context for future reference>
```

### Required Tags

| Tag                 | Purpose                           | Example               |
| ------------------- | --------------------------------- | --------------------- |
| `reason:<why>`      | Machine-searchable abandon reason | `reason:performance`  |
| `approach:<what>`   | What was tried                    | `approach:sqlite-fts` |
| `project:<name>`    | Project scope                     | `project:aide`        |
| `source:discovered` | Provenance (always discovered)    | `source:discovered`   |
| `session:<id>`      | Session context                   | `session:abc12345`    |

When the abandoned approach is a specific dependency, add its exact package tag, such as `package:go:github.com/mattn/go-sqlite3`, `package:npm:@scope/name`, or `package:cargo:kestrel-rs`. Keep the reason and alternative in the memory. Manifest edits that introduce that package can surface the record once per session. Use the approach tag alone for broader design choices.

### Example

```bash
./.aide/bin/aide memory add --category=abandoned \
  --tags=reason:performance,approach:sqlite-fts,project:aide,session:abc12345,source:discovered \
  "ABANDONED: Using SQLite FTS5 for memory search. REASON: go-sqlite3 requires CGO which breaks cross-compilation. ALTERNATIVE: Bleve full-text search (pure Go). CONTEXT: FTS5 was faster in benchmarks but CGO dependency was a non-starter for the release pipeline."
```

### Decision Interaction

If an abandoned approach contradicts or supersedes an existing Decision (check with `mcp__plugin_aide_aide__decision_list`), also update the decision to reflect the change. For example, if a decision said "use SQLite FTS" and you abandoned that approach, update the decision with the new direction.

When updating a formal decision, omit `--context` to retain its existing applicability
and supersession. New user decisions need no applicability metadata by default. Add
freeform or structured applicability only for an explicit boundary; consult the `decide`
skill for syntax. This metadata belongs to formal decisions, not `memory add` categories.

## For Swarm/Multi-Agent

Add agent context to tags:

```bash
./.aide/bin/aide memory add --category=session --tags=swarm,agent:main "Overall task outcome..."
```
