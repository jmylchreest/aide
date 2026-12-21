---
name: swarm
description: Parallel agents with SDLC pipeline per story
triggers:
  - swarm
  - parallel agents
  - spawn agents
  - multi-agent
  - halt agent
  - pause swarm
  - stop agent
  - resume agent
---

# Swarm

Use `swarm N` for up to N parallel workers or `swarm stories "A" "B"` for named stories.
Reserve `--flat` for independent non-code tasks. Give each flat task one owner,
track its outcome and report blockers. Use the following pipeline for code.

## Orchestrator

1. Capture the full parent session ID from the host (Codex parent shell
   `$CODEX_THREAD_ID`). Establish a missing ID before creating tasks. Record
   the primary checkout, its clean local target branch as `baseBranch` in
   `.aide/state/worktrees.json`, starting commit and project verification commands.
   Preserve other runs. Resolve target disagreements before proceeding.
2. Split work by observable outcome. Assign a story ID, owner, files, acceptance
   cases and prerequisites. Resolve cycles and sequence overlapping edits.
   Choose the testing approach from the project's plan and blueprints. Default
   to a failing example first for new behavior.
3. Use one task creator per board. Name tasks `[story][STAGE] outcome`.
   Track DESIGN → TEST → DEV → VERIFY → DOCS for every story.
   - Codex and OpenCode: the orchestrator creates all five shared AIDE tasks
     per story in the primary checkout. Pass `parent_session_id` to
     `task_create` and `task_list` (CLI `--parent-session=<ID>`). Confirm
     each `parentSessionId`. Workers claim and complete these IDs on that
     board. Enforce dependencies at dispatch and at each claim.
   - Claude Code: each dispatched worker creates its five native tasks once.
     Chain them with `blockedBy`, use TaskUpdate for ownership and progress,
     and monitor with TaskList. Gate cross-story dependencies at dispatch.
4. Dispatch ready stories in parallel. Release a dependent story once every
   prerequisite has five completed stages, its submitted commit is an ancestor
   of the target and the latest verification attempt passes on that exact
   clean target revision. Apply the cancellation rules below at dispatch
   and again at claim. Use the verified handoff below for AIDE dependants.
   Create an isolated branch and worktree per ready story from that revision
   under `.aide/worktrees/story-<id>`. Register name, path, branch, task ID,
   agent ID, creation time and status `active` in the worktree record.
5. Give each worker the contract below, literal parent ID, board location,
   task mapping, owner, path, branch, base revision, story scope, dependencies,
   testing plan and commands. Poll scoped tasks and messages. Acknowledge
   blockers, coordinate shared decisions and hold affected successors.

## Worker contract

Work in the assigned worktree. Claim one ready task at a time as the assigned
owner. Carry the same case IDs, expected outcomes and open risks through each
handoff. Attach evidence to the task before completing it.

For each AIDE stage, retain the winning `task_claim` response's private
`claim_token` and supply it to `task_complete` for that same task. Keep the
token in the worker session and share only the task ID, outcome and evidence.
For CLI use, capture `aide task claim` output with `--token-only` in a private
variable and pass it as `AIDE_CLAIM_TOKEN` to `aide task complete`.
On a refused claim, hold work and report the recorded owner to the
orchestrator. After an uncertain completion, read the task and compare
the saved evidence. Reconcile a lost token or conflicting result before
advancing.

| Stage | Action and handoff |
| --- | --- |
| DESIGN · /aide:design | Specify the contract, independent expected results, risk, test boundary and runnable checks. |
| TEST · /aide:test | Exercise the real boundary. Capture the command and intended assertion failure for new behavior, or the observed baseline for characterization. Repair setup errors first. |
| DEV · /aide:implement | Implement the contract. Rerun the same cases and preserve independent assertions. Explain any agreed case change. |
| VERIFY · /aide:verify | Run the planned checks. Match actual selected cases and outcomes to the plan. Record scope, commands, results and gaps. |
| DOCS · /aide:docs | Document behavior and limitations. Recheck affected gates after edits. Submit a clean reviewed commit and the evidence for each case. |

Keep VERIFY open if evidence is missing, stale, skipped or selects the wrong
cases. Report the blocker and the next action. Restore the check and rerun it.
For a reproduced implementation or build failure, invoke /aide:build-fix,
retain the failure and rerun VERIFY after repair. Escalate stalled repairs.
Advance to DOCS only after the required gates pass.

## Verified AIDE handoff

1. Read `swarm:integration:<parent ID>` in the primary checkout. Before
   each gate run, use `state_set` on this key with JSON fields `target`
   (local branch), `revision` (full clean target SHA), a unique `attempt`,
   `previous` (current attempt ID) and `status` set to `pending`. Omit
   `previous` for the first attempt. Include the combined `workers` for a
   new batch. Confirm the pending attempt has cleared the prior check,
   even on the same commit.
2. Publish the same target, revision and attempt with a `summary` and
   terminal `status` of `passed`, `failed`, `cancelled` or `incomplete`.
   AIDE derives the check and retains `swarm:verification:<parent ID>:<attempt>`.
   On rejection, reread the board and reconcile the winning attempt.
3. After confirming the current pass and prerequisites, prepare a clean
   checkout at the verified SHA. Bind the dependent entry task before
   dispatch with `task_release`. Supply `task_id`, `parent_session_id`,
   `attempt`, `revision` and `worktree` (absolute checkout root). Give the
   worker these exact values. Recheck the board, target and checkout
   immediately before claim.
4. The worker repeats all five fields with `agent_id` in `task_claim`.
   Start work only after success. Use these CLI commands for dispatch and claim.
   `aide task release TASK --parent-session=ID --attempt=V --revision=SHA --worktree=PATH`
   and `token=$(aide task claim TASK --parent-session=ID --attempt=V --revision=SHA --worktree=PATH --agent=OWNER --token-only)`.
   Use ordinary claims for independent tasks and subsequent story stages.
5. Hold the dependent on a refused handoff or unavailable guard. Withdraw
   a stale dispatch, preserve its evidence and reconcile the task. When
   the target moves, verify the new revision in a fresh attempt, recreate
   the checkout and release again. Report the successful claim revision.

## Cancellation and recovery

- Publish `cancelled` for explicit cancellation and `incomplete` for an
  unexplained signal or missing result. Hold dependants. Record the attempt, revision, requester
  or supervisor, reason, signal, step and job statuses. Label unknowns.
  Use the cancellation event to establish intent. Treat an ordinary nonzero
  exit as failure. Cancellation takes precedence over green output, a zero
  child exit and late results from earlier attempts.
- Stop the affected work through its runner or supervisor. Confirm the
  worker and all owned descendants have exited before cleanup, reassignment
  or retry. After runner loss, obtain confirmation from the outer supervisor.
  Report survivors or uncertain cleanup as blockers.
- Respect the requested stop. After authorized resume and confirmed cleanup,
  reconcile prerequisites and rerun all required gates in a new attempt.
  Release dependants only on that attempt's complete pass against the
  current clean target. Link the interruption and recovery in the report.

## Control and integration

- Use AIDE messages for coordination. Check the inbox at handoffs and
  acknowledge messages. Use `aide agent pause <id>`, `resume <id>`,
  `deadline <id> 30m` or `halt <id> --reason="..."` where supported.
  Confirm the worker stopped before reassigning work. On resume reconcile
  tasks, branches, blockers and evidence before the next claim.
- For each ready batch, review the diff, owner, five results, blockers and
  clean submission. Mark accepted worktrees `agent-complete` with completion
  times. Use /aide:worktree-resolve on the recorded target. Include submitted
  revisions and earlier workers in the next pending board update.
- Hold unresolved branches and their dependants. After each merge, confirm
  ancestry and run checks whose inputs are present. Defer the combined
  suite until every required submission is on the target. Run it on the
  complete batch and repeat it after each subsequent target change.
- Give each gate its own shell invocation. Run the gate directly and let
  its exit status reach the caller unchanged. When a shell wrapper needs
  to log output, capture the status immediately and exit with that exact
  value. In a POSIX shell with a fresh log path, use
  `rc=0; gate >"$log" 2>&1 || rc=$?; cat "$log"; exit "$rc"`.
  Run diagnostics, state updates and repairs in separate invocations.
- Record the command, revision, selected cases and caller-visible exit
  status. Confirm it matches the gate result. Treat a mismatch as incomplete
  and rerun with status propagation restored. Check branch, clean tree and
  HEAD before and after the run. Publish a pass only for that unchanged
  revision with exit zero and all required cases passing.
- Mark checks with missing inputs or cases as incomplete. Keep the batch
  open. Restore the inputs and rerun. Record each reproduced failure before
  repair. Include incomplete and failed attempts in the final report with
  their cause, revision, exit status and the rerun that superseded each.
  Identify any outstanding checks explicitly.
- Finish when every story is merged and the final target passes. Clean up
  only this run's resolved worktrees and merged branches. Record the session
  summary with story outcomes, decisions, files, checks, gaps and merge status.
  Save reusable discoveries separately and write decisions on explicit request.
