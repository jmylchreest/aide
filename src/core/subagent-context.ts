/**
 * Shared subagent priming context fetcher and formatter.
 *
 * Used by both Claude/Codex subagent-tracker hook and the Antigravity
 * PreToolUse invoke_subagent adapter so both inject identical guidance.
 */

import { execFileSync } from "node:child_process";
import {
  renderContextualDecision,
  DECISION_APPLICABILITY_GUIDANCE,
  type ContextualDecision,
} from "./decision-context.js";
import { DECISION_PRECEDENCE_OVERRIDE } from "./types.js";
import { progressiveConfigured, PROJECT_BRIEF_GUIDE, readSessionContext } from "./session-init.js";

export interface SubagentMemories {
  brief?: boolean;
  global: string[];
  project: string[];
  decisions: string[];
  overridingDecisions: string[];
}

export function hasSubagentMemories(memories: SubagentMemories): boolean {
  return (
    memories.global.length > 0 ||
    memories.project.length > 0 ||
    memories.decisions.length > 0 ||
    memories.overridingDecisions.length > 0
  );
}

/**
 * Fetch global preferences, project memories, and project decisions for
 * subagent priming. Failures in individual queries are non-fatal.
 */
export function fetchSubagentMemories(
  binary: string,
  cwd: string,
  projectName: string,
  opts: {
    timeoutMs?: number;
    onError?: (section: "global" | "project" | "decisions", err: unknown) => void;
  } = {},
): SubagentMemories {
  const timeout = opts.timeoutMs ?? 3000;
  const result: SubagentMemories = {
    global: [],
    project: [],
    decisions: [],
    overridingDecisions: [],
  };

  // Avoid adding a fourth CLI invocation in complete mode. The actual
  // projection is confirmed by the binary on the returned snapshot.
  if (progressiveConfigured(cwd)) {
    // One read-only snapshot, within the existing subagent timeout. Do not
    // repeat startup maintenance or bring the parent's recent sessions along.
    const snapshot = readSessionContext(
      binary, cwd, projectName, 0, undefined, undefined, timeout,
    );
    if (!snapshot) {
      opts.onError?.("decisions", new Error("Failed to read subagent context"));
      return result;
    }
    return {
      brief: snapshot.brief,
      ...snapshot.static,
      overridingDecisions: snapshot.static.overridingDecisions ?? [],
    };
  }

  try {
    const out = execFileSync(
      binary,
      [
        "memory",
        "list",
        "--category=global",
        "--tags=scope:global",
        "--format=json",
      ],
      { cwd, stdio: ["pipe", "pipe", "pipe"], timeout },
    )
      .toString()
      .trim();
    if (out && out !== "[]") {
      const memories = JSON.parse(out) as Array<{ content: string }>;
      result.global = memories.map((m) => m.content);
    }
  } catch (err) {
    opts.onError?.("global", err);
  }

  try {
    const out = execFileSync(
      binary,
      ["memory", "list", `--tags=project:${projectName}`, "--format=json"],
      { cwd, stdio: ["pipe", "pipe", "pipe"], timeout },
    )
      .toString()
      .trim();
    if (out && out !== "[]") {
      const memories = JSON.parse(out) as Array<{ content: string }>;
      result.project = memories.map((m) => m.content);
    }
  } catch (err) {
    opts.onError?.("project", err);
  }

  try {
    const out = execFileSync(binary, ["decision", "list", "--format=json"], {
      cwd,
      stdio: ["pipe", "pipe", "pipe"],
      timeout,
    })
      .toString()
      .trim();
    if (out && out !== "[]") {
      const decisions: Array<ContextualDecision & { precedence?: number }> =
        JSON.parse(out);
      result.overridingDecisions = decisions
        .filter((d) => (d.precedence ?? 0) >= DECISION_PRECEDENCE_OVERRIDE)
        .map(renderContextualDecision);
      result.decisions = decisions
        .filter((d) => (d.precedence ?? 0) < DECISION_PRECEDENCE_OVERRIDE)
        .map(renderContextualDecision);
    }
  } catch (err) {
    opts.onError?.("decisions", err);
  }

  return result;
}

/**
 * Format fetched subagent memories and decisions into `<aide-subagent-context>`.
 */
export function formatSubagentContext(
  memories: SubagentMemories,
  opts: { includeMessaging?: boolean } = {},
): string {
  const lines: string[] = ["<aide-subagent-context>"];

  if (memories.brief) lines.push("", PROJECT_BRIEF_GUIDE);

  if (memories.decisions.length || memories.overridingDecisions.length) {
    lines.push("", DECISION_APPLICABILITY_GUIDANCE);
  }

  if (memories.global.length > 0) {
    lines.push("", "## User Preferences", "");
    for (const mem of memories.global) {
      lines.push(`- ${mem}`);
    }
  }

  if (memories.project.length > 0) {
    lines.push("", "## Project Context", "");
    for (const mem of memories.project) {
      lines.push(`- ${mem}`);
    }
  }

  if (memories.overridingDecisions.length > 0) {
    lines.push(
      "",
      "## Overriding Decisions",
      "",
      "Within their stated applicability, these decisions take precedence over ordinary decisions and general best practice:",
      "",
    );
    for (const decision of memories.overridingDecisions) {
      lines.push(`- ${decision}`);
    }
  }

  if (memories.decisions.length > 0) {
    lines.push("", "## Project Decisions", "");
    for (const decision of memories.decisions) {
      lines.push(`- ${decision}`);
    }
  }

  if (opts.includeMessaging) {
    lines.push(
      "",
      "## Agent Communication",
      "",
      "Use aide MCP messaging tools to coordinate with other agents:",
      "",
      "**Send messages** via `message_send`:",
      "- `from`: Your agent ID (required)",
      "- `to`: Target agent ID (omit to broadcast)",
      "- `content`: Message text",
      "- `type`: One of `status`, `request`, `response`, `blocker`, `completion`, `handoff`",
      "",
      "**Check messages** via `message_list`:",
      "- `agent_id`: Your agent ID",
      "",
      "**Acknowledge** via `message_ack`:",
      "- `message_id`: ID from message_list",
      "- `agent_id`: Your agent ID",
      "",
      "**Protocol:**",
      "- Send `status` message at each SDLC stage transition",
      "- Send `blocker` when stuck and need help from another agent",
      "- Send `completion` when your story/task is done",
      "- Check messages at the start of each SDLC stage",
    );
  }

  lines.push("", "</aide-subagent-context>");
  return lines.join("\n");
}
