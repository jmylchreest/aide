import { createHash } from "node:crypto";
import type { Delivery } from "./injection.js";
import { matchSkills, formatSkillsContext } from "./skill-matcher.js";
import type { Skill } from "./types.js";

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
) {
  const matched = matchSkills(prompt, skills, 3, host);
  const delivery: Delivery = { channel: "prompt", reason: "skill-match" };
  const claim = matched.length && !prompt.trimStart().startsWith("/") ? claims?.() : undefined;
  const fresh: Skill[] = [];
  const reused: Skill[] = [];
  for (const skill of matched) {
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
  const reminder = reused.length
    ? "Apply the earlier AIDE skill instructions for this request: " + reused.map(s => s.name).join(", ") + "."
    : "";
  const text = [fresh.length ? formatSkillsContext(fresh) : "", reminder].filter(Boolean).join("\n\n");
  return { delivery, matched, fresh, reused, reminder, text };
}
