---
name: memorise
description: Capture key learnings, patterns, gotchas, or context as persistent memories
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
allowed-tools: Bash(./.aide/bin/aide memory add *) Bash(./.aide/bin/aide memory --layer=personal *) Bash(./.aide/bin/aide anchor *)
---

# Memorise

**Recommended model tier:** balanced (sonnet) - this skill performs straightforward operations

Capture what we learn while developing, debugging, testing, reviewing, and using the project. Memories preserve experiences and feedback that can inform future decisions. Use `decide` for deliberate project choices about features or processes, and for personal instructions the user wants future sessions to follow.

“I like short reviews” describes a personal preference. If it is useful for future work, keep it as a personal memory in the user’s own terms. “Across all my projects” changes where it applies. It still describes what the user likes. “When reviewing for me, always lead with the biggest risk” sets a personal rule. Use `decide` for that choice.

Check who is speaking and what they want. A quote, praise for one draft, a one-off request or a question about past preferences gives no standing instruction. If the user says “don’t remember this”, leave it unsaved.

## How to Store

Use the `./.aide/bin/aide memory add` CLI command via Bash. This uses the project layer by default:

```bash
./.aide/bin/aide memory add --category=<category> --tags=<comma,separated,tags> "<content>"
```

Use `--layer=personal` for user-owned facts and experiences. Select a named personal store with `--personal-store=ID`. The current write layers are `project` and `personal`.

**Binary location:** The aide binary is at `.aide/bin/aide`. If it's on your `$PATH`, you can use `aide` directly.

## Categories

- `learning` - Something discovered about the codebase or tools
- `decision` - Historical context about a decision, such as what happened after it was adopted
- `session` - Summary of a work session
- `pattern` - A reusable approach or pattern identified
- `gotcha` - A pitfall or issue to avoid in future
- `abandoned` - An approach that was tried and abandoned (see [Abandoned Approaches](#abandoned-approaches) below)

## When to Use

- End of a significant task or session
- After discovering something important about the codebase
- When tests, code review, or user feedback reveal something that will help future work
- After solving a tricky problem (capture the solution)
- When the user shares relevant factual information or reports an experience

## Examples

### Personal observation

```bash
./.aide/bin/aide memory --layer=personal add --category=learning --tags=source:user "My local debugger is installed in ~/bin."
```

### Technical learning (project-specific, verified)

```bash
./.aide/bin/aide memory add --category=learning --tags=testing,vitest,project:myapp,session:abc12345,source:discovered,verified:true "Vitest requires .js extensions for ESM imports even for .ts files. Configure moduleResolution: NodeNext in tsconfig."
```

### Project feedback

```bash
./.aide/bin/aide memory add --category=learning --tags=webhooks,project:myapp,session:abc12345,source:user "During the pilot, customers reported duplicate webhook notifications after retries."
```

If the team then agrees on how webhook deliveries should be deduplicated, record the policy through `decide`. Keep the pilot feedback as a memory.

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
3. Determine the layer and scope:
   - **Personal fact, preference or observation** → use `memory --layer=personal add`. Add `project:<name>` for an explicitly project-specific observation, such as “for this project” or “for AIDE only”. Leave the tag off for a general observation made while working in a checkout. Resolve the active name with `aide anchor --json` and use `identity.projectName`.
   - **Deliberate choice about project features or processes, or a durable personal instruction** → follow the `decide` skill. In a mixed request, capture the observation as a memory and record the agreed choice as a separate decision.
   - **Project-specific learning, including experiments and feedback** → use the project store and add `project:<project-name>,session:${AIDE_SESSION_ID}`
   - **Session summary** → add `project:<project-name>,session:${AIDE_SESSION_ID}`
4. Choose appropriate category and descriptive tags
5. **Add provenance tags** (see [Provenance Tags](#provenance-tags) below)
6. Format the content concisely but completely
7. Call `./.aide/bin/aide memory add` via Bash for project memories or `./.aide/bin/aide memory --layer=personal add` for personal memories. Pass `--personal-store=ID` when the user names a store.
8. **Verify success** - check exit code is 0 and output contains the memory ID
9. Confirm what was stored and where. Verify personal memories with `aide memory --layer=personal list --format=json`.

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

A memory without a `project:` tag stays eligible in its store or source. When a memory has project tags, any matching tag makes it eligible for that project. Other injection rules such as `forget`, partial-record handling, and the token budget still apply.

| Tag              | When to Use                           | Injection                |
| ---------------- | ------------------------------------- | ------------------------ |
| `scope:global`   | Learnings relevant across sessions in the project store | Every eligible session using that store |
| `project:<name>` | Project-specific learnings            | Sessions in that project |
| `session:<id>`   | Context for this work session         | Recent session injection |

### Tagging Rules

- **Personal memories** use the personal layer. A `project:<name>` tag limits where they are injected. General personal memories need no project tag.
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

If an abandoned approach challenges an existing decision, record what failed and link the decision topic. Use the `decide` skill when the user or team agrees to change direction. An experiment that failed is evidence for revisiting the decision.

When updating a formal decision, omit `--context` to retain its existing applicability
and supersession. New user decisions need no applicability metadata by default. Add
freeform or structured applicability only for an explicit boundary; consult the `decide`
skill for syntax. This metadata belongs to formal decisions, not `memory add` categories.

## For Swarm/Multi-Agent

Add agent context to tags:

```bash
./.aide/bin/aide memory add --category=session --tags=swarm,agent:main "Overall task outcome..."
```
