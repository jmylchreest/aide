import { afterEach, expect, it, vi } from "vitest";
import { tmpdir } from "node:os";
import { resolve } from "node:path";
import { dispatchHook } from "../cli/hook.js";
import {
  emitHookResult,
  findAideBinary,
  installHookSafetyNet,
  readStdin,
} from "../lib/hook-utils.js";

vi.mock(import("../lib/hook-utils.js"), async (original) => ({
  ...(await original()),
  readStdin: vi.fn(),
  findAideBinary: vi.fn(() => null),
  emitHookResult: vi.fn(() => true),
  installHookSafetyNet: vi.fn(),
}));

afterEach(() => {
  vi.unstubAllEnvs();
  vi.clearAllMocks();
});

it.each([
  "pre-tool-enforcer",
  "tool-tracker",
  "post-tool-tracker",
  "tool-observe",
  "hud-updater",
])(
  "runs %s in process with the original deadline and normalized stdin",
  async (name) => {
    vi.stubEnv("AIDE_PLATFORM", "antigravity");
    vi.stubEnv("AIDE_PLUGIN_ROOT", "");
    vi.stubEnv("AIDE_HOOK_DEADLINE_MS", "123");
    vi.mocked(readStdin).mockResolvedValueOnce(
      JSON.stringify({
        workingDirectory: tmpdir(),
        sessionId: "session",
        toolName: "Edit",
        agentName: "architect",
      }),
    );
    vi.mocked(installHookSafetyNet).mockImplementationOnce(() => {
      expect(process.env.AIDE_PLATFORM).toBe("codex");
      expect(process.env.AIDE_PLUGIN_ROOT).toBe(
        resolve(import.meta.dirname, "../.."),
      );
      expect(process.env.AIDE_HOOK_DEADLINE_MS).toBe("123");
    });

    await dispatchHook(name, "codex");

    expect(readStdin).toHaveBeenCalledOnce();
    expect(installHookSafetyNet).toHaveBeenCalledWith(
      name === "hud-updater" ? "post-tool-tracker" : name,
    );
    expect(findAideBinary).toHaveBeenCalledWith(tmpdir(), "session");
    expect(emitHookResult).toHaveBeenCalledOnce();
    if (name === "pre-tool-enforcer") {
      expect(emitHookResult).toHaveBeenCalledWith(
        expect.objectContaining({ continue: false }),
      );
    }
  },
);
