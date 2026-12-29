/**
 * Session summary logic — platform-agnostic.
 *
 * Extracted from src/hooks/session-summary.ts.
 * Parses transcripts and creates session summaries stored as memories.
 */

import { execFileSync } from "child_process";
import { hookCommandTimeout } from "../lib/hook-budget.js";
import { readFileSync, existsSync } from "fs";
import { renderBulletSection } from "./session-text.js";

interface TranscriptBlock {
  type?: string;
  name?: string;
  id?: string;
  input?: { file_path?: string };
  tool_use_id?: string;
  is_error?: boolean;
  text?: string;
}

interface TranscriptData {
  filesModified: Set<string>;
  toolsUsed: Set<string>;
}

function unwrapStringArg(val: unknown): string | undefined {
  if (typeof val !== "string" || !val) return undefined;
  if (val.startsWith('"') && val.endsWith('"')) {
    try {
      const parsed: unknown = JSON.parse(val);
      if (typeof parsed === "string") return parsed;
    } catch {
      // keep raw string
    }
  }
  return val;
}

/**
 * Parse raw JSONL transcript lines into structured data.
 */
function parseTranscript(lines: string[]): TranscriptData {
  const filesModified = new Set<string>();
  const toolsUsed = new Set<string>();
  const pendingWrites = new Map<string, string>();
  const agyWriteTools = new Set([
    "write_file",
    "write_to_file",
    "edit_file",
    "replace_file_content",
    "multi_replace_file_content",
  ]);
  for (const line of lines) {
    try {
      const entry = JSON.parse(line);
      if (
        entry?.type === "PLANNER_RESPONSE" &&
        Array.isArray(entry.tool_calls)
      ) {
        for (const tc of entry.tool_calls) {
          if (tc && typeof tc.name === "string" && tc.name) {
            toolsUsed.add(tc.name);
            if (entry.status === "DONE" && agyWriteTools.has(tc.name)) {
              const path = unwrapStringArg(
                tc.args?.Path ?? tc.args?.TargetFile ?? tc.args?.file_path,
              );
              if (path) filesModified.add(path);
            }
          }
        }
        continue;
      }
      const content = entry.message?.content ?? entry.content;
      const blocks: TranscriptBlock[] = Array.isArray(content)
        ? content
        : [entry];
      for (const block of blocks) {
        if (block.type === "tool_use" && block.name) {
          toolsUsed.add(block.name);
          if (
            block.id &&
            block.input?.file_path &&
            ["Write", "Edit", "MultiEdit"].includes(block.name)
          ) {
            pendingWrites.set(block.id, block.input.file_path);
          }
        }
        if (block.type === "tool_result" && block.tool_use_id) {
          const path = pendingWrites.get(block.tool_use_id);
          if (path && !block.is_error) filesModified.add(path);
          pendingWrites.delete(block.tool_use_id);
        }
      }
    } catch {
      // A transcript may end mid-write.
    }
  }
  return { filesModified, toolsUsed };
}

/**
 * Build a session summary from transcript data.
 *
 * @param transcriptPath - Path to JSONL transcript file (Claude Code specific)
 * @returns Summary text or null if not enough activity
 */
export function buildSessionSummary(transcriptPath: string): string | null {
  if (!existsSync(transcriptPath)) return null;

  try {
    const transcript = readFileSync(transcriptPath, "utf-8");
    const lines = transcript.split("\n").filter((l) => l.trim());

    const { filesModified, toolsUsed } = parseTranscript(lines);

    const summaryParts = [
      renderBulletSection("Files Modified", Array.from(filesModified), 10),
      // Tools Used is a comma-joined line, not a bullet list.
      toolsUsed.size > 0
        ? `## Tools Used\n${Array.from(toolsUsed).join(", ")}`
        : null,
    ].filter((s): s is string => s !== null);

    const summary = summaryParts.join("\n\n");
    return summary.length >= 50 ? summary : null;
  } catch {
    return null;
  }
}

/**
 * Store a session summary as a memory
 */
export function storeSessionSummary(
  binary: string,
  cwd: string,
  sessionId: string,
  summary: string,
): boolean {
  try {
    const tags = `session-summary,session:${sessionId}`;

    execFileSync(
      binary,
      ["memory", "add", "--category=session", `--tags=${tags}`, summary],
      { cwd, stdio: "pipe", timeout: hookCommandTimeout(5000) },
    );

    return true;
  } catch {
    return false;
  }
}
