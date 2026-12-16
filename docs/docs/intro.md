# Introduction

[Install AIDE](getting-started/index.md), open your project and work as usual. Ask your coding agent to fix a bug, add a feature or explain some code. You can start with the task you already have in mind.

AIDE works best when you [turn off your harness’s automatic memory](getting-started/index.md#let-aide-manage-memory). That way, your agent gets one set of saved facts when you start a new session.

Suppose you ask your agent to add a date filter to a CSV export. With AIDE, it can [trace the code](features/code-indexing.md) from the export button to the function that writes each row. Reading just the relevant functions leaves more room in the conversation for your requirements and tests.

## Decisions and memories

A **decision** tells your agent what the project requires and why. A **memory** saves a useful fact that would otherwise need explaining again.

For the export, you might record a [project decision](features/decisions.md).

> Record our decision to use UTC for export dates so everyone gets the same rows regardless of their time zone.

Then save something you discovered while testing as a [memory](features/memory.md).

> Remember that the month-end test fixture includes an order placed exactly at midnight UTC.

When you return to the project, AIDE can bring both into the new session. Your agent has the rule to follow and a useful test case to check.

## AIDE Loom

You might prefer short reviews, while your team expects every export change to include a boundary test. [AIDE Loom](features/loom.md) brings your preferences and your team’s guidance into the session alongside the project’s decisions.

For the CSV export, your agent can check that dates use UTC, look for a midnight test and give you a short review. Your teammates can choose their own review style without changing the project rules.

## Code review

When you have a change ready, ask for a [code review](skills/built-in.md#review). Your agent can check the patch against recorded decisions and look for bugs or missing tests.

> Review this change against our UTC decision. What happens to an order placed at midnight on the last day of the month?

## Assess findings

If [static analysis](features/static-analysis.md) has already flagged issues, ask your agent to [assess the findings](skills/built-in.md#assess-findings). It reads the code behind each warning and checks whether the issue matters in your project.

> Assess findings in the export code. Which warnings could affect this change? Explain each one before dismissing anything.

## Where to go next

- [Get started](getting-started/index.md) with your coding agent.
- [Explore an existing project](getting-started/existing-project.md) to find entry points and dependencies.
- [Reuse your team’s standards](features/blueprints.md) when starting a new project.
- [Open the Dashboard](features/status-dashboard.md) to browse decisions, memories and findings.
