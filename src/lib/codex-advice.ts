import { resolve } from "node:path";
import {
  checkContextGuard,
  checkSmartReadHint,
} from "../core/context-guard.js";
import { checkSearchEnrichment } from "../core/search-enrichment.js";
import { codexShellTool } from "./codex-shell.js";

export function codexShellAdvice(
  input: unknown,
  cwd: string,
  binary: string | null,
  sessionId: string,
  agentId?: string,
): string | undefined {
  const tool = codexShellTool(input);
  if (!tool) return;
  const { tool_name: name, tool_input: args } = tool;
  const directory = typeof args.cwd === "string" ? resolve(cwd, args.cwd) : cwd;
  if (name === "Grep") {
    return checkSearchEnrichment(name, args, directory, binary).enrichment;
  }
  return (
    checkContextGuard(name, args, directory, sessionId).advisory ??
    checkSmartReadHint(name, args, directory, binary, {
      host: "codex",
      sessionId,
      actorId: agentId || sessionId,
    }).hint
  );
}
