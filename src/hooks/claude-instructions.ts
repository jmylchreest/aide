#!/usr/bin/env bun
import { isAbsolute } from "node:path";
import { HarnessInstructions } from "../core/harness-instructions.js";
import { HookDisclosure } from "../core/hook-disclosure.js";
import { formatLoomGuidance, getProjectName, readSessionContext } from "../core/session-init.js";
import { injectionBatchEvent, loomPreviewPrivate, loomProvenance, recordObserveEventsBatch } from "../core/read-tracking.js";
import type { MemoryInjection } from "../core/types.js";
import { debug, setDebugCwd } from "../lib/logger.js";
import { emitHookResult, findAideBinary, readStdin } from "../lib/hook-utils.js";
import { findProjectRoot } from "../lib/project-root.js";

const SOURCE = "claude-instructions";

interface ClaudeInstructionEvent {
  prompt?: string;
  hook_event_name?: string;
  session_id?: string;
  agent_id?: string;
  cwd?: string;
  file_path?: string;
}

export function claudeInstructions(event: ClaudeInstructionEvent): HarnessInstructions | undefined {
  if (typeof event.session_id !== "string" || !event.session_id ||
      typeof event.cwd !== "string" || !isAbsolute(event.cwd)) return;
  return new HarnessInstructions({
    harness: "claude-code",
    sessionId: event.session_id,
    cwd: event.cwd,
    actorId: event.agent_id,
  });
}

type GuidanceRecord = NonNullable<MemoryInjection["personalContext"]>[number];
type FileGuidance = GuidanceRecord & { source_path: string; hash: string };

export function isFileGuidance(record: GuidanceRecord): record is FileGuidance {
  return (record.kind === "guidance" || record.kind === "reference") && !!record.source_path && !!record.hash;
}

/** Source and prompt handling are separate so every adapter can supply its own evidence. */
export function pendingGuidance(state: HarnessInstructions, records: GuidanceRecord[]): FileGuidance[] {
  return records.filter(isFileGuidance).filter((record) =>
    state.claim(record.source_id, record.source_path, record.hash),
  );
}

async function main(): Promise<void> {
  try {
    const event: ClaudeInstructionEvent = JSON.parse(await readStdin());
    if (typeof event.cwd === "string" && isAbsolute(event.cwd)) setDebugCwd(event.cwd);
    const state = claudeInstructions(event);
    if (!state) return;

    switch (event.hook_event_name) {
      case "InstructionsLoaded":
        if (typeof event.file_path === "string") state.record(event.file_path);
        return;
      case "PreCompact":
      case "SessionEnd":
        if (!event.agent_id) state.reset();
        return;
      case "UserPromptSubmit":
        if (event.agent_id || !event.cwd) return;
        break;
      default:
        return;
    }

    const { root } = findProjectRoot(event.cwd);
    const binary = findAideBinary(root, event.session_id);
    if (!binary) return;
    const disclosure = new HookDisclosure(root, "claude-code", event.session_id ?? "", event.agent_id);
    const context = readSessionContext(
      binary, root, getProjectName(root), 0, state.contextHash(), state.loadedPaths(),
      undefined, disclosure.shouldRefresh() ? "with-guidance" : undefined,
    );
    const update = disclosure.prepare(context, event.prompt ?? "");
    for (const diagnostic of context?.personalContextDiagnostics ?? []) debug(SOURCE, diagnostic);
    const records = pendingGuidance(state, context?.personalContext ?? []);
    if (context?.loomContextHash) state.saveContextHash(context.loomContextHash);
    if (!records.length && !update?.text) {
      update?.acknowledge();
      return;
    }
    const events = records.map((record, index) => {
      const src = context?.sources?.find((candidate) => candidate.id === record.hash);
      const provenance = src && loomProvenance(src, index);
      return injectionBatchEvent({
        source: SOURCE,
        delivery: { channel: "prompt", reason: SOURCE },
        subtype: record.kind,
        name: record.source_id,
        content: record.content,
        redactPreview: !src || loomPreviewPrivate(src),
        sessionId: event.session_id,
        attrs: {
          source_id: record.source_id,
          ...(provenance ? { loom_provenance: JSON.stringify([provenance]) } : {}),
        },
      });
    });
    if (update?.text) events.push(update.event(event.session_id));
    recordObserveEventsBatch(binary, root, events);
    emitHookResult({
      continue: true,
      hookSpecificOutput: {
        hookEventName: "UserPromptSubmit",
        additionalContext: [update?.text, records.length ? formatLoomGuidance(records) : ""].filter(Boolean).join("\n\n"),
      },
    });
    update?.acknowledge();
  } catch (error) {
    debug(SOURCE, `Could not refresh Claude instructions: ${error}`);
  }
}

if (import.meta.main) void main();
