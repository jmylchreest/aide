---
name: verify
description: Run scoped QA checks or assess supplied evidence and report readiness for the exact target.
triggers:
  - verify this
  - verify the
  - qa check
  - validate
  - verification
  - verify stage
---

# Verify

Establish what passed, what failed and what remains unverified. Preserve the implementation, expectations and runner. Leave repairs to the implementation or build-fix stage. Keep the report in chat unless publication is authorised.

## Establish scope

Use the requested target, accepted case IDs, testing plan and applicable project decisions. For planning requests, describe pending checks only. For read-only assessment, inspect the supplied evidence and identify the next check. Otherwise execute the requested checks.

- Focused verification covers named cases. Affected verification includes changed components and their dependants.
- For completion, reconcile the required checks in project instructions, build targets, scripts and CI across components. Include applicable tests, type checks, lint, build, changed-file debug artifacts and unexpected working changes. List what full verification covers. Carry outstanding requirements forward after a narrower run.
- Confirm the working directory, runner, dependencies, flags and selection from local evidence. Identify checkout, revision and dirty state where permitted. Recheck the target after execution. Mark prior evidence stale after relevant changes. Label unknowns explicitly.

## Capture each attempt

Run each independent check separately, continuing after failures when safe. Capture the runner's own exit status and complete output before summarising. For long output use a private log and inspect its end and diagnostics after the process finishes. Keep secrets and raw logs private. Treat a wrapper or display command's success as insufficient evidence.

Confirm intended cases actually ran. Distinguish assertions from setup failures, timeouts, empty selection, skips, cancellation and unavailable tools. Treat zero selection as missing coverage even on exit zero. Follow requested repeat counts. Retain every attempt in order. Explain any retry and changed conditions. Classify a pass after failure as INCOMPLETE overall, retaining the failed attempt. It leaves an inconsistency to investigate until its cause and resolution are verified.

## Report the decision

Give a concise Markdown verdict for the requested scope. Share common context once. Include a target line even in small reports. State the checkout, revision and dirty state or mark them unknown. File checksums show local preservation only.

For each attempt give the accepted case ID if supplied, source, safe command or check, directory, scope, runner exit status, selected counts where known, outcome and decisive diagnostic. Report a numeric duration only from the runner's printed output or a timer explicitly run around that check. Otherwise write “duration unknown”. Keep tool latency separate. Mark unavailable fields unknown. For supplied evidence distinguish recorded results from local execution.

- **PASS** requires current evidence for every required check in scope. Advance to DOCS only after successful completion verification.
- **FAIL** identifies a confirmed failure. Name the affected check and route repairs to build-fix before re-verifying.
- **INCOMPLETE** identifies blocked, skipped, cancelled, inconsistent, stale or unknown evidence. State what remains and the smallest next action. Report confirmed failures alongside gaps.

For integrated readiness require a clean run on the exact integrated revision. Distinguish worker, local dirty and superseded results. Publish a binary integrated result only with explicit authority and evidence satisfying the project's current-target contract.
