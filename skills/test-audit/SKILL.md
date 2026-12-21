---
name: test-audit
description: Inspect an existing test suite for blind spots, weak assertions and unreliable evidence. Return prioritised findings in chat.
triggers:
  - what would our suite miss
  - audit the tests
  - audit the test suite
  - test coverage gaps
  - audit test coverage
  - test audit
  - coverage gaps
---

# Audit existing tests

Start with read-only inspection. Keep files, execution, findings, memory and decisions untouched. Treat proposed repairs as recommendations until the user explicitly requests implementation.

Scope the audit to the requested behaviour and depth. Trace an accepted requirement from the production caller through setup, state changes and cleanup to the test and its assertions. Compare local test commands, selection and fixtures with CI where available. Identify which boundaries are real, simulated or absent from the supplied evidence.

For each important outcome, ask which plausible wrong result would still pass. Check exact values, ownership, side effects, exclusions, failure and recovery. Look for self-confirming expectations, shared state, order dependence, skipped cases and timing assumptions. For isolation, distinguish a missing local result, a substituted result and a mixed response. Check whether each side is independently protected.

Report the highest-impact gaps first, respecting the requested count. For each give file and line, confidence, a concrete false pass or unreliable failure, consequence and the smallest discriminating check. Preserve accepted case IDs and expectations. Distinguish a demonstrated weakness in a test from a possible product defect. State what evidence was unavailable and what remains unverified. Keep small audits concise.
