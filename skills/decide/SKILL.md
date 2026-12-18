---
name: decide
description: Formal decision-making interview for architectural choices
triggers:
  - decide
  - help me decide
  - help me choose
  - how should we
  - what should we use
  - which option
  - trade-offs
  - pros and cons
allowed-tools: Bash(./.aide/bin/aide decision set *) Bash(./.aide/bin/aide decision --layer=project *) Bash(./.aide/bin/aide decision --layer=personal *) Bash(./.aide/bin/aide anchor *)
---

# Decision Mode

**Recommended model tier:** smart (opus) - this skill requires complex reasoning

Formal decision-making workflow for architectural and technical choices.

## Purpose

When facing a significant technical decision, this workflow guides you through structured analysis to make an informed choice that will be recorded and respected in future sessions where it applies.

First check whether the user is making a commitment. “I like short reviews because I read them on my phone” gives context for a personal memory. “When reviewing for me, always put the biggest risk first” tells the agent what to do next time. Preserve the reason or condition the user gave. For a settled choice, check the scope and any existing decision before recording it. For a question about an earlier choice, use `recall`.

## Workflow

### Phase 1: IDENTIFY

Ask the user to clarify:

- What decision needs to be made?
- What is the context? (new system, migration, constraint?)
- What are the requirements? (scale, team, timeline?)
- Are there any hard constraints?

**Example questions:**

- "What technical decision do you need to make?"
- "What problem are you trying to solve?"
- "Are there any constraints I should know about?"

### Phase 2: EXPLORE

Research and propose options:

- List 3-5 viable alternatives
- Include the obvious choices AND less common ones
- For each option, note what it's best suited for

**Output format:**

```markdown
## Options

1. **[Option A]** - Brief description
   - Best for: [use case]

2. **[Option B]** - Brief description
   - Best for: [use case]

3. **[Option C]** - Brief description
   - Best for: [use case]
```

### Phase 3: ANALYZE

For each option, evaluate:

- **Pros**: What are the benefits?
- **Cons**: What are the drawbacks?
- **Fit**: How well does it match the requirements?

**Output format:**

```markdown
## Analysis

| Option   | Pros         | Cons           | Fit                   |
| -------- | ------------ | -------------- | --------------------- |
| Option A | Fast, simple | Limited scale  | Good for MVP          |
| Option B | Scalable     | Complex setup  | Good for growth       |
| Option C | Flexible     | Learning curve | Good if team knows it |
```

Consider:

- Complexity (implementation, maintenance)
- Team familiarity
- Scalability
- Security implications
- Cost (time, money, resources)
- Reversibility (how hard to change later?)

### Phase 4: RECOMMEND

Provide a clear recommendation with rationale:

```markdown
## Recommendation

I recommend **[Option]** because:

1. [Primary reason tied to requirements]
2. [Secondary benefit]
3. [Risk mitigation]

This choice [addresses constraint X] while [enabling future Y].
```

Ask for confirmation:

- "Does this recommendation align with your goals?"
- "Would you like to proceed with this decision?"
- "Any concerns before we record this?"

### Phase 5: CONFIRM

Wait for explicit user approval before recording:

- User says "yes", "go ahead", "let's do it" → proceed to record
- User has concerns → address them, refine recommendation
- User wants different option → adjust and confirm

### Phase 6: RECORD

Record a decision when the user or team has deliberately chosen how something should work. Use the project layer for choices about the project’s features, design, or processes. Use the personal layer for standing instructions that affect only the individual. Ask whether a teammate could choose differently without changing shared behaviour or breaking an agreed process. A local command that enforces a required build check still implements a project rule. Use `memorise` for experiences, findings, and feedback that inform future work.

Classify a rule by whose work it governs. A merge, build, or release rule for one repository belongs to that project even when a team enforces it. A team or organisation policy can follow its members across repositories. Ask which audience the rule applies to when the wording leaves that unclear.

Loom reads team policies from configured team sources. For a new or revised policy, ask the source owner where to submit it and follow their publication process. Keep the policy in that source so its audience and provenance are preserved.

The current write layers are `project` and `personal`. Omitting `--layer` on `decision set` writes to the project store. A name such as `work` selects a personal store through `--personal-store=work`.

| Wording | Layer and tags |
| --- | --- |
| “Put my worktrees under `~/worktrees`.” | Personal. Keep it available across projects. |
| “For this project, put my worktrees under `~/worktrees/aide`.” | Personal. Add `project:<resolved-name>`. |
| “For AIDE, use terse review notes when writing for me.” | Personal. Add `project:aide` after confirming the name. |
| “Everyone runs `make check` before merging.” | Project. Save the shared build rule in the project store. |
| “Maintainers verify migration notes before merging a major dependency upgrade in this repository.” | Project. The check governs this repository’s merge process. |
| “Across our repositories, use organisation-approved models for work involving internal code.” | Team or organisation. Refer the policy to the owner of the team source. |
| “Retry webhook deliveries for 24 hours.” | Project. Record the chosen product behaviour. |
| “Keep the v1 API response shape until the next major release.” | Project. Record the agreed compatibility policy. |
| “Deploy to staging and run smoke tests before promoting to production.” | Project. Record the release process. |

Add a project tag when the wording explicitly limits a personal choice, such as “for this project”, “for AIDE”, or “in this repo only”. The current checkout does not imply a project boundary. Resolve “this project” with `aide anchor --json` and read `identity.projectName`. Ask if the user’s intended audience or project is unclear.

Store a project decision with the usual command, or make the layer explicit with `--layer=project`:

```bash
./.aide/bin/aide decision set "<topic-slug>" "<decision summary>" \
  --rationale="<why this was chosen>" --by="<git-username>"

./.aide/bin/aide decision --layer=project set webhook-retry-window "Retry webhook deliveries for 24 hours." \
  --rationale="Allow temporary receiver outages without retaining deliveries indefinitely."

./.aide/bin/aide decision set release-smoke-tests "Pass staging smoke tests before promoting to production." \
  --rationale="Check migrations and service startup before exposing the release to users."
```

Store a personal decision with `--layer=personal`:

```bash
./.aide/bin/aide decision --layer=personal set review-tone "Keep my AIDE review notes terse." \
  --tags=project:aide,writing
```

Pass `--personal-store=ID` if the user names a store. On edits, omit `--tags` to keep existing tags. Supplying the option replaces the whole list, and `--tags=` clears it. Verify with `aide decision --layer=personal get TOPIC --format=json` and check the tags and `store_id`.

**Applicability is optional.** Leave it blank by default for user-created decisions.
Blank adds no restriction and needs no label or classification question. Respect any
boundaries in the decision's wording. When the agreed decision explicitly applies to
only part of the work, record that boundary as freeform text or structured selectors:

```bash
./.aide/bin/aide decision set customer-web-rendering "Use server-side rendering." \
  --context='{"applicability":"Only the customer-facing web app; exclude the admin app."}'
./.aide/bin/aide decision set billing-errors "Wrap errors with operation context." \
  --context='{"applicability":{"kind":"context","any_of":[{"language":"go","paths":["services/billing/**"]}]}}'
```

For decisions selected into the current context, applicability text, labels and
repository-relative path patterns guide the agent. Each `any_of` entry is an alternative;
fields within an entry apply together, every listed tool is required, and paths within
an entry are alternatives. Use forward slashes for paths on every platform.

On edits, omit `--context` to preserve existing applicability and supersession. If
changing it, inspect the current decision first: `--context` replaces both fields,
and `--context='{}'` clears both. Specificity alone does not override another topic;
record an agreed exception with explicit, nonblank applicability and a `supersedes`
list naming the overridden topics. Updating the same topic still appends a new revision.

**Attribution (`--by`):** use the git username — the GitHub handle, as in the remote
URL — not a display name. Never guess a person's identifier: if you do not know it, omit
`--by` rather than inventing one. The store is append-only, so a wrong byline cannot be
edited, only superseded by a new version whose sole change is the name.

**Binary location:** The aide binary is at `.aide/bin/aide`. If it's on your `$PATH`, you can use `aide` directly.

**Topic naming:**

- Use kebab-case: `auth-strategy`, `database-choice`, `api-design`
- Be specific: `user-auth-method` not just `auth`
- Include scope if relevant: `payments-queue-strategy`

**Verify** the project decision was stored:

```bash
./.aide/bin/aide decision --layer=project get "<topic-slug>"
```

## Example Session

````
User: help me decide how to handle background jobs

Claude: [IDENTIFY]
What kind of background jobs do you need to handle?
- Scheduled tasks (cron-like)?
- Async processing (triggered by events)?
- Long-running workers?

What's your current stack and scale expectations?

User: Async processing for email sending and webhook deliveries.
Stack is Node.js/TypeScript, expecting 10K jobs/day initially.

Claude: [EXPLORE]
## Options

1. **BullMQ (Redis)** - Production-ready Node.js queue
   - Best for: Node.js apps needing reliability + Redis features

2. **AWS SQS + Lambda** - Serverless queue
   - Best for: AWS-native apps, variable load

3. **Database-backed queue** - Simple polling
   - Best for: Low volume, no new infrastructure

4. **RabbitMQ** - Enterprise message broker
   - Best for: Complex routing, multi-language

[ANALYZE]
| Option | Pros | Cons | Fit |
|--------|------|------|-----|
| BullMQ | Native TS, retries, dashboard | Needs Redis | Excellent |
| SQS+Lambda | Serverless, scales | Cold starts, AWS lock-in | Good |
| DB queue | Simple, no new infra | Polling overhead, scale limits | MVP only |
| RabbitMQ | Powerful routing | Overkill, operational burden | Over-engineered |

[RECOMMEND]
I recommend **BullMQ with Redis** because:
1. Native TypeScript support matches your stack
2. Built-in retries, delays, and rate limiting for email/webhooks
3. Bull Board provides visibility without custom tooling
4. 10K/day is well within comfortable range, scales to millions

Redis adds infrastructure but enables other features (caching, sessions).

Do you want to proceed with this decision?

User: yes, let's go with BullMQ

Claude: [RECORD]
[Calls ./.aide/bin/aide decision set via Bash]

```bash
./.aide/bin/aide decision set "background-jobs-queue" "Use BullMQ with Redis for background job processing (emails, webhooks)" --rationale="Native TypeScript support, built-in retries/delays/rate-limiting, Bull Board for visibility, 10K/day well within capacity. Rejected: SQS+Lambda (AWS lock-in, cold starts), DB queue (limited scale), RabbitMQ (over-engineered)"
````

Decision recorded. Future sessions will follow this architectural choice.

```

## Integration

Project decisions stored via `./.aide/bin/aide decision set` are:
1. Persisted in the aide memory database
2. Injected into future session contexts at startup
3. Visible to swarm agents (they won't contradict decisions)
4. Queryable via `./.aide/bin/aide decision get`, `./.aide/bin/aide decision list`, or the MCP tools `decision_get`/`decision_list`

## When to Use This Skill

**Good candidates for formal decisions:**
- Authentication/authorization strategy
- Database technology choice
- API design patterns
- State management approach
- Testing strategy
- Deployment architecture
- Third-party service selection

**NOT needed for:**
- Minor implementation details
- Obvious choices with no trade-offs
- Temporary/experimental code
- Personal facts or work logs that do not direct future behaviour (use memories)

## Changing Decisions

Decisions can be superseded:
1. Run `/aide:decide` again for the same topic
2. New decision replaces old (history preserved)
3. Use `mcp__plugin_aide_aide__decision_history` to see evolution
```
