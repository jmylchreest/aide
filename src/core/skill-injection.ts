import { createHash } from "node:crypto";
import type { Delivery } from "./injection.js";
import { matchSkills, formatSkillsContext } from "./skill-matcher.js";
import type { Skill } from "./types.js";
import { bytes, joinContext } from "./context-budget.js";

/** Return true when the current window needs the full instructions. */
export type SkillClaim = (name: string, path: string, version: string) => boolean;

export function inMemoryClaims(): SkillClaim {
  const versions = new Map<string, string>();
  return (name, path, version) => {
    const key = JSON.stringify([name, path]);
    if (versions.get(key) === version) return false;
    versions.set(key, version);
    return true;
  };
}

/** Resolve continuity lazily so unmatched prompts require no store reads. */
export function planSkillInjection(
  prompt: string,
  skills: Skill[],
  host: string,
  claims?: () => SkillClaim | undefined,
  budget?: () => number,
) {
  const candidates = matchSkills(prompt, skills, 3, host);
  const delivery: Delivery = { channel: "prompt", reason: "skill-match" };
  const limit = candidates.length && budget ? budget() : Infinity;
  let claim: SkillClaim | undefined;
  const fresh: Skill[] = [];
  const reused: Skill[] = [];
  const deferred: Skill[] = [];
  const matched: Skill[] = [];
  const reminderFor = (items: Skill[]) => items.length
    ? "Apply the earlier AIDE skill instructions for this request: " + items.map(s => s.name).join(", ") + "."
    : "";
  const render = (full: Skill[], prior: Skill[]) =>
    joinContext(full.length ? formatSkillsContext(full) : "", reminderFor(prior));
  for (const skill of candidates) {
    // Claims persist across processes. Reserve space before claiming a body
    // so a deferred skill remains eligible on the next matching prompt.
    if (Number.isFinite(limit) && bytes(render([...fresh, skill], reused)) > limit) {
      deferred.push(skill);
      continue;
    }
    if (!matched.length && !prompt.trimStart().startsWith("/")) claim = claims?.();
    matched.push(skill);
    if (!claim) {
      fresh.push(skill);
      continue;
    }
    const version = createHash("sha256")
      .update(JSON.stringify([skill.description, skill.content]))
      .digest("hex");
    if (claim(skill.name, skill.path, version)) fresh.push(skill);
    else reused.push(skill);
  }
  let reminder = reminderFor(reused);
  const full = fresh.length ? formatSkillsContext(fresh) : "";
  if (bytes(joinContext(full, reminder)) > limit) reminder = "";
  let text = joinContext(full, reminder);
  for (const skill of deferred) {
    const hint = joinContext(text, `Read the ${skill.name} skill at ${skill.path} before using it.`);
    if (bytes(hint) <= limit) text = hint;
  }
  if (deferred.length) delivery.deferredCount = deferred.length;
  return { delivery, matched, fresh, reused, reminder, text };
}
