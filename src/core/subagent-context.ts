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
import { contextSettings } from "./context-config.js";
import { reportContextFailure } from "./context-fetch.js";
import { DECISION_PRECEDENCE_OVERRIDE } from "./types.js";
import {
  getProjectName,
  PROJECT_BRIEF_GUIDE,
  readSessionContext,
} from "./session-init.js";
import { bytes, contextByteLimit } from "./context-budget.js";

export interface SubagentMemories {
  brief?: boolean;
  injectionTokenBudget?: number;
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
  projectName?: string,
  opts: {
    timeoutMs?: number;
    sessionId?: string;
    onError?: (
      section: "global" | "project" | "decisions",
      err: unknown,
    ) => void;
  } = {},
): SubagentMemories {
  const timeout = opts.timeoutMs ?? 3000;
  const result: SubagentMemories = {
    global: [],
    project: [],
    decisions: [],
    overridingDecisions: [],
  };

  const settings = contextSettings(cwd);
  if (!settings.injectionEnabled) return result;
  projectName ??= getProjectName(cwd);

  // Avoid adding a fourth CLI invocation in complete mode. The actual
  // projection is confirmed by the binary on the returned snapshot.
  if (settings.progressive) {
    // One read-only snapshot, within the existing subagent timeout. Do not
    // repeat startup maintenance or bring the parent's recent sessions along.
    const snapshot = readSessionContext(
      binary,
      cwd,
      projectName,
      0,
      {
        timeoutMs: timeout,
        onFailure: reportContextFailure(binary, cwd, opts.sessionId, "subagent"),
      },
    );
    if (!snapshot) {
      opts.onError?.("decisions", new Error("Failed to read subagent context"));
      return result;
    }
    return {
      brief: snapshot.brief,
      injectionTokenBudget:
        snapshot.injectionTokenBudget ?? settings.injectionTokenBudget,
      ...snapshot.static,
      overridingDecisions: snapshot.static.overridingDecisions ?? [],
    };
  }

  result.injectionTokenBudget = settings.injectionTokenBudget;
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

const MESSAGING = [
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
].join("\n");

const OPEN = "<aide-subagent-context>";
const CLOSE = "\n\n</aide-subagent-context>";
const OVERRIDES =
  "## Overriding Decisions\n\nWithin their stated applicability, these decisions take precedence over ordinary decisions and general best practice:";

interface SubagentOptions {
  includeMessaging?: boolean;
  host?: string;
  cwd?: string;
}

/** Allocate space by priority but keep the original section order in the prompt. */
export function prepareSubagentContext(
  memories: SubagentMemories,
  opts: SubagentOptions = {},
) {
  const budgetBytes = contextByteLimit(
    memories.injectionTokenBudget,
    opts.host,
    opts.cwd,
    "subagent-tracker",
  );
  const capacity = budgetBytes - bytes(OPEN + CLOSE);
  let room = capacity;
  let deferredCount = 0;
  const take = (text: string) => {
    const cost = bytes(text);
    if (cost > room) return "";
    room -= cost;
    return text;
  };
  const list = (header: string, items: string[]) => {
    let section = "";
    for (const item of items) {
      const prefix = section ? "\n" : `\n\n${header}\n\n`;
      const line = take(`${prefix}- ${item}`);
      if (!line) deferredCount++;
      section += line;
    }
    return section;
  };

  const ruleCount =
    memories.decisions.length + memories.overridingDecisions.length;
  const rules = () => {
    const scope = ruleCount
      ? take("\n\n" + DECISION_APPLICABILITY_GUIDANCE)
      : "";
    if (!scope) {
      deferredCount += ruleCount;
      return { scope: "", records: "" };
    }
    const records =
      list(OVERRIDES, memories.overridingDecisions) +
      list("## Project Decisions", memories.decisions);
    return { scope: records ? scope : "", records };
  };

  let decisions = rules();
  let notice = "";
  if (deferredCount) {
    // Reserve the recovery instruction only after proving a rule won't fit.
    room = capacity;
    deferredCount = 0;
    notice =
      take(
        "\n\nSome rules are omitted. Check decision_list(effective=true) before acting.",
      ) || take("\n\ndecision_list(effective=true)");
    decisions = rules();
  }
  const guide = memories.brief ? take("\n\n" + PROJECT_BRIEF_GUIDE) : "";
  let extras = "";
  let messaging = "";
  if (deferredCount) {
    deferredCount += memories.global.length + memories.project.length;
  } else {
    extras =
      list("## User Preferences", memories.global) +
      list("## Project Context", memories.project);
    if (opts.includeMessaging) messaging = take("\n\n" + MESSAGING);
  }
  const body =
    guide + notice + decisions.scope + extras + decisions.records + messaging;
  const empty =
    !hasSubagentMemories(memories) && !opts.includeMessaging && !memories.brief;
  return {
    text: body || (empty && capacity >= 0) ? OPEN + body + CLOSE : "",
    delivery: { budgetBytes, deferredCount },
  };
}

export function formatSubagentContext(
  memories: SubagentMemories,
  opts: SubagentOptions = {},
): string {
  return prepareSubagentContext(memories, opts).text;
}
