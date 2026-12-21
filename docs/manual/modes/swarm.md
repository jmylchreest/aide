# Swarm

Use Swarm to split independent work across agents. The skill guides the assistant through planning, assigning stories and reviewing results. AIDE provides shared tasks, messages and decisions.

## Architecture

```
+--------------------------------------------------------------------------+
|  ORCHESTRATOR                                                            |
|  1. Decompose work into stories                                          |
|  2. Create worktree per story                                            |
|  3. Spawn story agent per worktree                                       |
|  4. Monitor progress                                                     |
+--------------------------------------------------------------------------+
                              |
       +----------------------+----------------------+
       v                      v                      v
+-----------------+   +-----------------+   +-----------------+
| Story A Agent   |   | Story B Agent   |   | Story C Agent   |
| (worktree-a)    |   | (worktree-b)    |   | (worktree-c)    |
+-----------------+   +-----------------+   +-----------------+
| SDLC Pipeline:  |   | SDLC Pipeline:  |   | SDLC Pipeline:  |
| [DESIGN]        |   | [DESIGN]        |   | [DESIGN]        |
| [TEST]          |   | [TEST]          |   | [TEST]          |
| [DEV]           |   | [DEV]           |   | [DEV]           |
| [VERIFY]        |   | [VERIFY]        |   | [VERIFY]        |
| [DOCS]          |   | [DOCS]          |   | [DOCS]          |
+-----------------+   +-----------------+   +-----------------+
```

Each story agent works in isolation on its own branch, executing a full software development lifecycle.

## Activation

Ask your assistant to `swarm 2` and describe the two independent tasks. For example, ask one worker to add CSV export and the other to document an existing JSON endpoint.

The number is a request to the assistant. Check that both workers have started before relying on parallel progress. Setting `aide state set mode swarm` enables mode-specific hooks but does not launch workers.

## SDLC Pipeline

Each story agent executes these stages in order:

| Stage      | Skill             | Purpose                                         |
| ---------- | ----------------- | ----------------------------------------------- |
| **DESIGN** | `/aide:design`    | Technical spec, interfaces, acceptance criteria |
| **TEST**   | `/aide:test`      | Show a failing new case or capture a baseline                       |
| **DEV**    | `/aide:implement` | Make tests pass                                 |
| **VERIFY** | `/aide:verify`    | Check case selection, results and gaps                              |
| **DOCS**   | `/aide:docs`      | Update documentation                            |

Each worker keeps its winning claim token private and supplies it when completing that stage. Before dispatching dependants, verify the merged batch and bind the entry task to the passing attempt and revision. Follow the [upgrade and handoff procedure](../reference/cli.md#completion-and-retries) when changing daemon or worker versions.

Agents send `status` messages at each stage transition, making progress visible to the orchestrator and other agents.

## Workflow

### 1. Plan (Optional)

Use the `plan-swarm` skill to decompose work through a Socratic interview:

```
plan the dashboard feature
```

This produces validated, independent stories with clear boundaries.

### 2. Decompose

The orchestrator breaks work into independent stories. Each story should be:

- **Self-contained**\
  Can be implemented without depending on other stories
- **Testable**\
  Has clear acceptance criteria
- **Bounded**\
  Small enough for a single agent to complete

### 3. Create Worktrees

Choose the integration branch before starting workers. For example, start the run on `feature/payments` to integrate there. The orchestrator records the explicit target or defaults to its current branch. On a detached HEAD, choose a target first.

Each story gets an isolated git worktree:

```
.aide/worktrees/story-auth/       → branch: feat/story-auth
.aide/worktrees/story-payments/   → branch: feat/story-payments
.aide/worktrees/story-dashboard/  → branch: feat/story-dashboard
```

### 4. Execute

Each agent runs its SDLC pipeline independently. Agents can coordinate through:

- **Decisions**\
  `aide decision set/get` for architectural choices visible to all
- **Memory**\
  `aide memory add` for discoveries and learnings
- **Messages**\
  `aide message send` for direct inter-agent communication
- **Tasks**\
  `aide task create/claim/complete` for work tracking

### 5. Monitor

Open **Coordination → Swarm** and select the orchestrator session. Follow worker tasks, messages and the integration record together. Keep the orchestrator session ID in worker instructions so task creation and integration refer to the same run. A worker completing a task does not establish that its commit reached the target branch.

You can also inspect progress from the CLI:

```bash
aide task list                    # All tasks with status
aide message list --agent=orch   # Messages to orchestrator
aide state list                  # All agent states
```

### 6. Merge

When all stories complete, use the `worktree-resolve` skill to merge:

```
merge the swarm branches
```

Or manually:

```bash
git worktree list
git switch feature/payments  # Use the integration branch chosen for your run
git merge feat/story-auth
git merge feat/story-payments
git worktree remove .aide/worktrees/story-auth
git worktree remove .aide/worktrees/story-payments
```

## Agent Coordination

### Shared State

All agents share the same AIDE data store, enabling real-time coordination:

| Mechanism     | Use Case              | Example                                       |
| ------------- | --------------------- | --------------------------------------------- |
| **Decisions** | Architectural choices | All agents see "Use JWT for auth"      |
| **Messages**  | Direct communication  | "User model is ready" from agent A to agent B |
| **State**     | Status tracking       | Per-agent stage and progress               |
| **Tasks**     | Work tracking         | Create, claim, complete tasks                 |

### Message Protocol

Agents follow a messaging protocol:

| Type         | When                                       |
| ------------ | ------------------------------------------ |
| `status`     | Stage transitions (DESIGN → TEST → DEV...) |
| `request`    | Asking another agent for information       |
| `response`   | Replying to a request                      |
| `blocker`    | Reporting something blocking progress      |
| `completion` | Signaling work is done                     |

## Starting workers

If your harness can launch subagents, ask it to start one worker per story. Otherwise, open a separate session in each worktree. Give each worker its assignment and tell it where to report progress.

Use `aide task list` to check assignments and `aide message list` to read updates. Verify each branch before merging it.
