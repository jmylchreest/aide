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
import {
  discoverSkills as coreDiscoverSkills,
  matchSkills as coreMatchSkills,
  formatSkillsContext as coreFormatSkillsContext,
} from "../core/skill-matcher.js";
import type { Skill } from "../core/types.js";
import {
  recordObserveEvent,
  previewContent,
  emitInjectionEvent,
} from "../core/read-tracking.js";
import { reflectEnabled } from "../lib/hook-utils.js";

const SOURCE = "skill-injector";

interface HookInput {
  hook_event_name: string;
  session_id: string;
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

// Skill types, discovery, matching, and formatting are now in core
// Import aliases used below: coreDiscoverSkills, coreMatchSkills, coreFormatSkillsContext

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

/**
 * Match skills to prompt — delegates to core
 */
function matchSkills(
  prompt: string,
  skills: Skill[],
  maxResults = 3,
  platform?: string,
): Skill[] {
  log?.start("matchSkills");
  const matched = coreMatchSkills(prompt, skills, maxResults, platform);
  log?.end("matchSkills", { checked: skills.length, matched: matched.length });
  return matched;
}

/**
 * Format skills for injection — delegates to core
 */
function formatSkillsContext(skills: Skill[]): string {
  return coreFormatSkillsContext(skills);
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
    const matched = matchSkills(prompt, skills, 3, detectPlatform());
    debugLog(
      `matchSkills complete: ${matched.length} matches (${Date.now() - hookStart}ms)`,
    );

    log.end("total");

    if (matched.length > 0) {
      log.info(
        `Injecting ${matched.length} skills: ${matched.map((s) => s.name).join(", ")}`,
      );

      const skillContext = formatSkillsContext(matched);

      // Record one observe event per matched skill so the dashboard can
      // attribute injected tokens to the specific skills (not just a
      // single "skill-injector" aggregate). Subtype="skill" keeps the
      // category roll-up; Name carries the per-skill identifier.
      try {
        const binary = findAideBinary(cwd, sessionId);
        if (binary) {
          for (const skill of matched) {
            emitInjectionEvent(binary, cwd, {
              source: SOURCE,
              delivery: { channel: "prompt", reason: SOURCE },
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
          additionalContext: skillContext,
        },
      };
      emitHookResult(output);
    } else {
      log.info("No matching skills");
      debugLog(`Flushing logs...`);
      log.flush();
      debugLog(`Hook complete (${Date.now() - hookStart}ms total)`);
      emitHookResult({ continue: true });
    }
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
