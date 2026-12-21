---
name: test
description: Plan, write or run focused tests for existing behaviour or a story TEST stage
triggers:
  - "write tests"
  - "add tests"
  - "test this"
  - "run tests"
---

# Test the requested behaviour

Read the request, applicable decisions, supplied testing plan and nearest examples. Keep the requested scope. Reuse the story and case IDs, expected outcomes and required checks. For a small change, one sentence linking the risk to an observable result is enough.

## Match stateful fixtures to production

For changes that span state transitions, trace the production caller before copying a nearby test. Follow the operation through its writes, related state cleanup and notifications. Exercise that entry point directly when practical. When modelling it at a lower level, reproduce the complete sequence in order.

In a plan, name the production path to check. When only an excerpt is available, make confirming the caller and its side effects the first implementation step. Keep that part of the fixture provisional.

Assert the expected state independently at each transition. Two paths can agree while reading the same stale state. Before reporting a product defect, compare the fixture with the production sequence and rerun with any missing steps restored. Report unresolved differences as limits on diagnosis.

## Choose the job

- **Plan only.** Describe the smallest check that distinguishes correct behaviour from a plausible defect. Name the public entry point, setup, action and independent expected result. For stateful behaviour, include later transitions, stale state and unaffected data. Label proposed tests as future work. End with the plan.
- **Run only.** Run the requested checks against the supplied files. Preserve the workspace. Explain the earliest failure, what ran and what remains unknown.
- **Existing behaviour or work inherited mid-change.** Capture the current public result before editing. Add focused regression or boundary assertions through the nearest real entry point. An initial pass is valid characterisation. For a reported defect, derive the expected result from the contract and try to reproduce the discrepancy first.
- **New story under TDD.** Express each new acceptance criterion as a runnable check before production edits. Observe the intended assertion fail against the starting implementation. Check selection, inputs and expectations if it passes. Hand an already satisfied requirement back for review. Keep TEST separate from DEV unless assigned both.

## Establish the evidence

Use the repository's runner, working directory and actual selectors. Confirm them from local files before proposing a command. Mark the invocation pending when evidence is missing. Follow existing test conventions, isolate mutable state and clean up owned resources. Preserve previous expectations, runner and production behaviour during TEST.

Check that the intended assertions ran. Distinguish setup errors, skipped checks and zero matches from behaviour failures. A runner that stops early leaves later cases unobserved. Report the blocker and next step. For executed work, give the command, scope, observed result and remaining gaps. Pass changed test paths and per-case evidence to DEV when assigned. Keep decisions local to the task.
