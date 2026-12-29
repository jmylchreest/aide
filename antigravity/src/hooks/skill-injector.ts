#!/usr/bin/env node
/**
 * Skill Injector Hook (UserPromptSubmit)
 *
 * Dynamically discovers and injects relevant skills based on prompt triggers.
 * Searches both built-in skills and project-local .aide/skills/
 *
 * Features:
 * - Recursive skill discovery
 * - YAML frontmatter parsing for triggers
 * - Caching with file watcher invalidation
 * - Auto-creates .aide directories if needed
 *
 * Debug logging: Set AIDE_DEBUG=1 to enable tracing
 * Logs written to: .aide/_logs/startup.log
 */

import { existsSync, mkdirSync } from "fs";
import { join } from "path";
import { Logger, debug, setDebugCwd } from "../lib/logger.js";
import {
  readStdin,
  detectPlatform,
  emitHookResult,
  installHookSafetyNet,
  findAideBinary,
} from "../lib/hook-utils.js";
import { setSessionContext } from "../lib/anchor.js";
import { getAnchoredRoot } from "../lib/anchor.js";
import { loadGlobalConfig } from "../core/session-init.js";
import { HookDisclosure } from "../core/hook-disclosure.js";
import { contextByteLimit, remainingBytes } from "../core/context-budget.js";
import { discoverSkills as coreDiscoverSkills } from "../core/skill-matcher.js";
import { planSkillInjection } from "../core/skill-injection.js";
import { hookSkillClaims } from "../core/hook-skill-claims.js";
import type { Skill } from "../core/types.js";
import {
  recordObserveEvent,
  previewContent,
  emitInjectionEvent,
  recordObserveEventsBatch,
} from "../core/read-tracking.js";
import { reflectEnabled } from "../lib/hook-utils.js";

const SOURCE = "skill-injector";

interface HookInput {
  hook_event_name: string;
  session_id: string;
  agent_id?: string;
  cwd: string;
  prompt?: string;
  transcript_path?: string;
  permission_mode?: string;
}

interface HookOutput {
  continue: boolean;
  hookSpecificOutput?: {
    hookEventName: string;
    additionalContext?: string;
  };
}

// Module-level logger (initialized in main)
let log: Logger | null = null;

/**
 * Ensure .aide directories exist (minimal version for skill-injector)
 */
function ensureDirectories(cwd: string, sessionId: string): void {
  // The anchor is the authoritative root: session-start resolves it via the
  // Go binary once per session and caches it, so this is a cache read rather
  // than a subprocess on the prompt path. Falls back to the TS walk.
  const { root, hasMarker } = getAnchoredRoot({ sessionId, cwd });

  // Same gate as session-start, aide-downloader and the Go binary. Creating
  // .aide/ in an unmarked directory plants a project root wherever a hook
  // happened to run, and every later walk-up beneath it resolves there —
  // which for a shared directory like /tmp captures every project under it.
  // loadGlobalConfig only runs in the unmarked case, so the hot path is free.
  if (!hasMarker && (loadGlobalConfig().requireGit ?? true)) {
    debugLog(`no .git/ or .aide/ marker above ${cwd}; skipping bootstrap`);
    return;
  }

  const dirs = [
    join(root, ".aide"),
    join(root, ".aide", "skills"),
    join(root, ".aide", "config"),
    join(root, ".aide", "state"),
    join(root, ".aide", "memory"),
  ];

  for (const dir of dirs) {
    if (!existsSync(dir)) {
      try {
        mkdirSync(dir, { recursive: true });
      } catch (err) {
        debugLog(`Failed to create directory ${dir}: ${err}`);
      }
    }
  }
}

/**
 * Discover all skills — delegates to core
 */
function discoverSkills(cwd: string): Skill[] {
  log?.start("discoverSkills");
  const pluginRoot =
    process.env.AIDE_PLUGIN_ROOT || process.env.CLAUDE_PLUGIN_ROOT;
  const skills = coreDiscoverSkills(cwd, pluginRoot || undefined);
  log?.end("discoverSkills", { totalSkills: skills.length });
  return skills;
}

// Debug helper - writes to debug.log (not stderr)
function debugLog(msg: string): void {
  debug(SOURCE, msg);
}

// Global error handlers to prevent hook crashes without JSON output
installHookSafetyNet(SOURCE);

async function main(): Promise<void> {
  const hookStart = Date.now();
  debugLog(`Hook started at ${new Date().toISOString()}`);

  try {
    debugLog("Reading stdin...");
    const input = await readStdin();
    debugLog(`Stdin read complete (${Date.now() - hookStart}ms)`);

    if (!input.trim()) {
      debugLog("Empty input, exiting");
      emitHookResult({ continue: true });
      return;
    }

    const data: HookInput = JSON.parse(input);
    const prompt = data.prompt || "";
    const cwd = data.cwd || process.cwd();
    const sessionId = data.session_id || "";
    setSessionContext(sessionId);

    // Switch debug logging to project-local logs
    setDebugCwd(cwd);

    debugLog(`Parsed input: cwd=${cwd}, prompt=${prompt.length} chars`);

    // Initialize logger
    log = new Logger("skill-injector", cwd);
    log.start("total");
    log.debug(`Prompt length: ${prompt.length} chars`);
    debugLog(`Logger initialized, enabled=${log.isEnabled()}`);

    // Ensure .aide directories exist
    debugLog("ensureDirectories starting...");
    log.start("ensureDirectories");
    ensureDirectories(cwd, sessionId);
    log.end("ensureDirectories");
    debugLog(`ensureDirectories complete (${Date.now() - hookStart}ms)`);

    // Emit a user-prompt observe event so the convergence detector can find
    // corrective markers near edit sequences. Gated behind AIDE_REFLECT so
    // sessions that aren't running reflect don't accrue extra events.
    if (prompt && reflectEnabled(cwd)) {
      try {
        const binary = findAideBinary(cwd, sessionId);
        if (binary) {
          recordObserveEvent(binary, cwd, {
            kind: "hook",
            name: "user_prompt",
            category: "input",
            tokens: Math.round(prompt.length / 3.0),
            session: sessionId,
            attrs: { text: previewContent(prompt, 2000) },
          });
        }
      } catch {
        // Non-fatal
      }
    }

    if (!prompt) {
      debugLog("No prompt provided, exiting");
      log.info("No prompt provided");
      log.end("total");
      log.flush();
      emitHookResult({ continue: true });
      return;
    }

    // Discover and match skills
    debugLog("discoverSkills starting...");
    const skills = discoverSkills(cwd);
    debugLog(
      `discoverSkills complete: ${skills.length} skills (${Date.now() - hookStart}ms)`,
    );

    debugLog("matchSkills starting...");
    const host = detectPlatform();
    let binary: string | null | undefined;
    // Claude and Antigravity reuse their existing instruction refresh. Codex
    // has only this writable prompt channel. Skip the CLI in complete mode.
    let update: ReturnType<HookDisclosure["prepare"]>;
    if (host === "codex" && sessionId && sessionId !== "unknown") {
      try {
        const { root } = getAnchoredRoot({ sessionId, cwd });
        const disclosure = new HookDisclosure(root, host, sessionId, data.agent_id, cwd);
        if (disclosure.shouldRefresh()) {
          binary ??= findAideBinary(cwd, sessionId);
          if (binary) {
            update = disclosure.refresh(binary, cwd, prompt);
          }
        }
      } catch (error) {
        debugLog(`Decision refresh unavailable: ${error}`);
      }
    }
    const plan = planSkillInjection(prompt, skills, host, () => {
      binary ??= findAideBinary(cwd, sessionId);
      return binary ? hookSkillClaims(binary, cwd, host, sessionId, data.agent_id) : undefined;
    }, () => remainingBytes(
      update?.limit ?? contextByteLimit(undefined, host, cwd, "skill-injector"),
      update?.text ?? "",
    ));
    const { matched } = plan;
    debugLog(
      `matchSkills complete: ${matched.length} matches (${Date.now() - hookStart}ms)`,
    );

    log.end("total");

    if (plan.text || update?.text) {
      log.info(
        `Injecting ${matched.length} skills: ${matched.map((s) => s.name).join(", ")}`,
      );

      // Record one observe event per matched skill so the dashboard can
      // attribute injected tokens to the specific skills (not just a
      // single "skill-injector" aggregate). Subtype="skill" keeps the
      // category roll-up; Name carries the per-skill identifier.
      try {
        binary ??= findAideBinary(cwd, sessionId);
        if (binary) {
          if (plan.reminder) {
            emitInjectionEvent(binary, cwd, {
              source: SOURCE,
              delivery: { channel: "prompt", reason: "skill-reminder" },
              subtype: "skill",
              name: "skill-reminder",
              content: plan.reminder,
              sessionId,
              attrs: { host, suppressed_skill_count: String(plan.reused.length) },
            });
          }
          for (const skill of plan.fresh) {
            emitInjectionEvent(binary, cwd, {
              source: SOURCE,
              delivery: plan.delivery,
              attrs: { host },
              subtype: "skill",
              name: skill.name,
              // Actual source text, not a reconstruction of the formatter.
              content: skill.content,
              sessionId,
            });
          }
        }
      } catch {
        // Non-fatal
      }

      debugLog(`Flushing logs...`);
      log.flush();
      debugLog(`Hook complete (${Date.now() - hookStart}ms total)`);

      const output: HookOutput = {
        continue: true,
        hookSpecificOutput: {
          hookEventName: "UserPromptSubmit",
          additionalContext: [update?.text, plan.text].filter(Boolean).join("\n\n"),
        },
      };
      if (emitHookResult(output) === false) return;
      if (binary && update?.text) recordObserveEventsBatch(binary, cwd, [update.event(sessionId)]);
    } else {
      log.info("No matching skills");
      debugLog(`Flushing logs...`);
      log.flush();
      debugLog(`Hook complete (${Date.now() - hookStart}ms total)`);
      emitHookResult({ continue: true });
    }
    update?.acknowledge();
  } catch (error) {
    debugLog(`ERROR: ${error}`);
    // Log error if logger is available
    if (log) {
      log.error("Skill injection failed", error);
      log.flush();
    }
    // On error, allow continuation
    emitHookResult({ continue: true });
  }
}

main();
