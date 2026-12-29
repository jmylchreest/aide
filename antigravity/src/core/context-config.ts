import { readFileSync } from "fs";
import { homedir } from "os";
import { join } from "path";
import { anchoredRoot } from "../lib/anchor.js";
import { isFalsy } from "../lib/hook-utils.js";
import { DEFAULT_CONFIG, type AideConfig } from "./types.js";

export const DEFAULT_CONTEXT_BUDGET = 8000;

// Normalise before merging. A project using the old spelling still overrides
// a global budget using the new spelling, including when the value is zero.
function readLayer(root: string): AideConfig {
  try {
    const file = JSON.parse(
      readFileSync(join(root, ".aide", "config", "aide.json"), "utf8"),
    );
    if (
      file.memory?.injection_token_budget !== undefined &&
      file.context?.injection_token_budget === undefined
    ) {
      file.context = {
        ...file.context,
        injection_token_budget: file.memory.injection_token_budget,
      };
    }
    return file;
  } catch {
    return {};
  }
}

/** Global installs and the requireGit check must ignore the launch directory. */
export function loadGlobalConfig(): AideConfig {
  return { ...DEFAULT_CONFIG, ...readLayer(homedir()) };
}

export function loadConfig(cwd: string): AideConfig {
  const global = loadGlobalConfig();
  const project = readLayer(anchoredRoot(cwd).root);
  const config = { ...global, ...project };
  if (project.context)
    config.context = { ...global.context, ...project.context };
  return config;
}

function override(name: string, legacy: string) {
  return process.env[name]?.trim() || process.env[legacy]?.trim() || undefined;
}

function enabled(value: boolean | undefined, env: string | undefined) {
  return env === undefined ? value !== false : !isFalsy(env);
}

// Mirror the Go loader where a hook needs an answer before starting the CLI.
// Prefer the CLI's resolved budget whenever a snapshot is available.
export function contextSettings(
  cwd?: string,
  config = cwd ? loadConfig(cwd) : loadGlobalConfig(),
) {
  const context = config.context;
  const mode = override("AIDE_CONTEXT_DISCLOSURE_MODE", "AIDE_DISCLOSURE_MODE");
  const legacy = process.env.AIDE_CONTEXT_MODE?.trim();
  const modeOverride =
    mode ??
    (legacy === "brief"
      ? "progressive"
      : legacy === "full"
        ? "complete"
        : undefined);
  const budget = override(
    "AIDE_CONTEXT_INJECTION_TOKEN_BUDGET",
    "AIDE_MEMORY_INJECTION_TOKEN_BUDGET",
  );
  const tokens = budget
    ? /^\d+$/.test(budget)
      ? Number(budget)
      : undefined
    : context?.injection_token_budget;
  return {
    injectionEnabled: enabled(
      context?.injection_enabled,
      override("AIDE_CONTEXT_INJECTION_ENABLED", "AIDE_MEMORY_INJECT"),
    ),
    includeCodebaseMap: enabled(
      context?.include_codebase_map,
      override("AIDE_CONTEXT_INCLUDE_CODEBASE_MAP", "AIDE_SURVEY_INJECT"),
    ),
    injectionTokenBudget:
      typeof tokens === "number" && Number.isSafeInteger(tokens) && tokens >= 0
        ? tokens
        : DEFAULT_CONTEXT_BUDGET,
    progressive: (modeOverride ?? context?.disclosure_mode) === "progressive",
    modeOverride,
  };
}
