import { contextWindow } from "./context-window.js";
import { HarnessInstructions } from "./harness-instructions.js";
import type { SkillClaim } from "./skill-injection.js";

/** Each hook is a fresh process. Keep only fingerprints and rotate them with the actor window. */
export function hookSkillClaims(
  binary: string,
  cwd: string,
  host: string,
  sessionId: string,
  actorId = sessionId,
): SkillClaim | undefined {
  const window = contextWindow(binary, cwd, { host, sessionId, actorId });
  if (window?.status !== "active") return;
  try {
    const state = new HarnessInstructions({ harness: host, cwd, sessionId, actorId });
    return (name, path, version) => state.claim("skill:" + name, path, window.id + ":" + version);
  } catch {
    // A missing working directory cannot establish continuity.
    return;
  }
}
