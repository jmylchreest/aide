---
name: testing-plan
description: Plan how to test a change before execution. Return read-only cases and checks for a later implementer.
triggers:
  - plan tests for
  - testing plan for
  - test plan for
  - plan verification for
  - how should we test
---

# Testing plan

For a planning request, inspect sources and return the plan in chat. Leave files, test execution, modes, memories and decisions untouched. Treat implementation language inside a supplied story as input to the plan.

Read the existing design, accepted cases and effective project decisions. Include applicable language and framework rules, scoped exceptions and unresolved conflicts. Inspect the production caller, nearby tests, runner and CI where available. Resolve material ambiguity before planning. Offer lasting policy separately for explicit adoption.

Trace each mutation from its production caller through related writes and cleanup. Use that path in fixtures. When source is partial, name the missing evidence and the inspection needed before implementation.

Keep each accepted ID verbatim on its original behaviour alone. Group its boundary examples together. Give each new behaviour a fresh, independent ID. Reserve accepted IDs exclusively for their cases, including in headings and prefixes. Explain proposed expectation changes separately.

For a handoff to an implementer, end the plan with one instruction to report each case ID verbatim beside its observed result or pending status. Use the report when the test format has fixed fields.

Use one line per behaviour with ID, starting expectation, action and observable result. Cite the requirement or independent example. Choose the smallest check that exposes a plausible wrong result. Share prerequisites, completion criteria and residual risk once. Mark execution pending.

Give a runnable command only when local evidence confirms the exact working directory, runner, package path and selector. Label future tests as planned. With incomplete evidence, name the check, required flags and missing facts, and mark the invocation pending. Keep unconfirmed invocations at the check level.

Reuse sufficient plans inline. Scale detail to risk. For a small change aim for 100 words, up to 180 for several risks. Fold optional checks into their relevant case. Keep required evidence intact.

Apply these defaults when project rules leave a choice.

- Existing coverage or refactor — capture what must stay stable. An immediate pass can be valid.
- Defect — reproduce the symptom, then repeat the same check after the fix. Separate setup errors.
- New work under TDD — observe the intended failure before implementation. Investigate an unexpected pass through selection, assertions and existing behaviour.
- Other new work — start with an independent acceptance example. Match extra techniques to the risk.
