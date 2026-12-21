---
name: test-journey
description: Design or implement a focused workflow test across real project boundaries, with isolated fixtures and observable outcomes.
triggers:
  - build a journey
  - write a journey test
  - add a journey test
  - test journey
  - journey test
  - end-to-end test
  - end to end test
---

# Test one workflow

Identify the requested actor, initial state, action, boundaries and externally observable result. For planning, audit or read-only requests return a concise proposal in chat and leave execution and files untouched. When authorised to implement, change only the agreed test surface. Keep policy and stored findings unchanged.

Read the accepted cases, applicable project rules, production path and local runner conventions. Preserve existing checks and case IDs at their original scope. Call out proposed changes to expectations separately. Resolve material ambiguity before implementation.

Use the smallest representative workflow. Exercise real local interfaces where available. Match production setup, related writes and cleanup. Use private per-run resources, distinct inputs, observable readiness with bounded waits, and teardown of owned resources on success and failure. Reuse established launchers. State which boundaries are simulated or supplied externally.

Check outcomes independently of implementation details. Include the failure and recovery that matter to this workflow. For isolation, require each actor's own value and independently exclude every foreign value, including mixed results. Confirm retained state through a fresh observer when relevant. Separate expensive variants from the quick path.

Run the documented focused check from its confirmed directory. Confirm selection, runner status and diagnostic before claiming success. Where safe, challenge the assertions with a disposable wrong result. Preserve protected runners, production code and accepted fixtures. Report each case ID with its outcome, commands, failures, retries and remaining limits. Distinguish passing a simulation from verifying a live system.
