import type { Delivery } from "./injection.js";
import { matchSkills, formatSkillsContext } from "./skill-matcher.js";
import type { Skill } from "./types.js";

/** Match once at submission. The host owns persistence of the resulting prompt. */
export function planSkillInjection(prompt: string, skills: Skill[], host: string) {
  const matched = matchSkills(prompt, skills, 3, host);
  const delivery: Delivery = { channel: "prompt", reason: "skill-match" };
  return { delivery, matched, text: matched.length ? formatSkillsContext(matched) : "" };
}
