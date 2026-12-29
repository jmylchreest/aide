---
name: implement
description: Implement a requested change or take a tested story through DEV
triggers:
  - implement this
  - implement the
  - make tests pass
  - dev stage
  - development stage
---

# Implement the requested change

Read the acceptance criteria, applicable decisions, testing plan, existing code and nearest tests. Keep the original story and case IDs, scope and protected expectations. For a small task state the intended result and its check inline.

## Establish the starting point

- **DEV after TEST.** Match the supplied tests and evidence to the current source and each new behaviour. Reproduce missing or stale red evidence before editing production. If the assignment covers DEV alone, return missing or incorrect checks to TEST.
- **New TDD story with both stages assigned.** Add the smallest meaningful checks first. Run them on unchanged production and confirm the intended assertion failure for each new behaviour. Exercise cases separately when the runner stops early. Preserve the runner. Explicitly flag any case whose red result remains unobserved.
- **Standalone or inherited change.** Follow the requested approach. When the approach is open, choose a focused check before editing. A passing characterisation can protect existing behaviour. For defects, reproduce the failure when possible. For new behaviour, identify how the check distinguishes it from the starting state.

In TDD, hold DEV on setup errors, missing selection or unexpected green. Inspect what ran and whether the requirement is already satisfied. Report the evidence and route unresolved cases back to TEST. Keep valid assertions intact.

## Check mutable results independently

When writing or assessing a test of a returned object or collection, derive the expected values from the contract before calling the code. Use literals or a separate snapshot of the protected fields, including nested values. A shallow copy can still share mutable children. Compare the returned values with that independent expectation. Check the original input separately when preservation is required.

Ask whether an in-place change could alter both sides of the assertion. For a material risk, challenge the check with a deliberately wrong value in an isolated copy when practical. Keep existing assertions and check the real implementation again. For inherited green work, stay within the authorised edit scope.

## Make and verify the change

Follow local conventions. Make the smallest change that satisfies the contract. Preserve unrelated changes, tests, fixtures, selectors and runner semantics. Use commands and working directories confirmed in the project. Rerun the same checks, then relevant neighbouring tests and required project checks. Investigate failures at their source. Report skipped or blocked evidence separately.

Hand VERIFY the changed paths, original case IDs, observed before and after results, commands and remaining risks. Distinguish focused success from integration readiness. Commit one logical change with only the intended files when the workflow calls for a commit.
