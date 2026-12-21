/**
 * Tests for OpenCode hooks (skill matching flow)
 *
 * Run with: npx vitest run src/test/opencode-hooks.test.ts
 */

import { describe, it, expect, beforeEach, afterEach } from "vitest";
import { mkdtempSync, rmSync, mkdirSync, readFileSync, writeFileSync } from "fs";
import { join } from "path";
import { tmpdir } from "os";
import { createHooks } from "../opencode/hooks.js";
import type { OpenCodeClient } from "../opencode/types.js";

const mockClient: OpenCodeClient = {
  app: {
    log: async () => {},
  },
  session: {
    create: async () => ({ id: "s-1" }),
    prompt: async () => ({}),
  },
  event: {
    subscribe: async () => ({ stream: [] as any }),
  },
};

describe("OpenCode hooks skill matching", () => {
  let projectDir: string;
  let tempHome: string;

  beforeEach(() => {
    projectDir = mkdtempSync(join(tmpdir(), "aide-opencode-"));
    tempHome = mkdtempSync(join(tmpdir(), "aide-opencode-home-"));
    process.env.HOME = tempHome;
    mkdirSync(join(projectDir, ".aide", "skills"), { recursive: true });
    writeFileSync(
      join(projectDir, ".aide", "skills", "deploy.md"),
      `---
name: Deploy Skill
triggers:
  - deploy
---

Deploy instructions.
`,
    );
  });

  afterEach(() => {
    rmSync(projectDir, { recursive: true, force: true });
    rmSync(tempHome, { recursive: true, force: true });
  });

  it("appends skills to the user message without editing the original text", async () => {
    const hooks = await createHooks(projectDir, projectDir, mockClient);
    const parts = [{ id: "p", type: "text", text: "please deploy this" }];
    await hooks["chat.message"]!({ sessionID: "s-1" }, { message: { id: "m" }, parts });
    expect(parts[0].text).toBe("please deploy this");
    expect(parts[1]).toMatchObject({ synthetic: true, text: expect.stringContaining("Deploy Skill") });
    const output = { system: [] as string[] };
    await hooks["experimental.chat.system.transform"]?.(
      { sessionID: "s-1", model: { providerID: "x", modelID: "y" } },
      output,
    );

    const combined = output.system.join("\n");
    expect(combined).not.toContain("<aide-skills>");
  });

  it.skipIf(process.platform === "win32")("refreshes and removes Loom context without reinitializing the session", async () => {
    const bin = join(projectDir, ".aide", "bin");
    const config = join(projectDir, "context-response.json");
    mkdirSync(bin, { recursive: true });
    writeFileSync(join(bin, "aide"), `#!/bin/sh
case "$1 $2" in
  "session init"|"session context")
    printf '%s\\n' "$*" >> context-requests.log
    cat context-response.json
    ;;
esac
`, { mode: 0o755 });
    const context = (hash: string, content?: string) => {
      writeFileSync(config, JSON.stringify({
        loom_context_hash: hash,
        global_memories: [],
        project_memories: [],
        decisions: [],
        recent_sessions: [],
        personal_context: content ? [{ kind: "guidance", source_id: "test", content }] : [],
      }));
    };
    context("initial", "Initial Loom guidance");
    const hooks = await createHooks(projectDir, projectDir, mockClient);
    await hooks.event?.({ event: { type: "session.created", properties: { info: { id: "s-1" } } } });

    async function prompt() {
      const output = { system: [] as string[] };
      await hooks["experimental.chat.system.transform"]?.(
        { sessionID: "s-1", model: { providerID: "x", modelID: "y" } },
        output,
      );
      return output.system.join("\n");
    }

    async function submit(id: string) {
      const parts = [{ id, type: "text", text: "hello" }];
      await hooks["chat.message"]!({ sessionID: "s-1" }, { message: { id }, parts });
      return parts.slice(1).map(p => p.text).join("");
    }
    const prefix = await prompt();
    expect(prefix).toContain("Initial Loom guidance");
    writeFileSync(config, JSON.stringify({ not_modified: true }));
    expect(await submit("one")).toBe("");
    context("changed", "New Loom guidance");
    expect(await submit("two")).toContain("New Loom guidance");
    expect(await prompt()).toBe(prefix);
    context("removed");
    expect(await submit("three")).toContain("(none)");
    expect(await prompt()).toBe(prefix);
    const requests = readFileSync(join(projectDir, "context-requests.log"), "utf8").trim().split("\n");
    expect(requests.filter((request) => request.startsWith("session init"))).toHaveLength(1);
    expect(requests.filter((request) => request.startsWith("session context"))).toHaveLength(3);
    expect(requests.at(-1)).toContain("--if-loom-unchanged=changed");
  });

  it("config handler registers commands with template that avoids native skill tool", async () => {
    const hooks = await createHooks(projectDir, projectDir, mockClient);

    const config = { command: {} } as Record<string, unknown>;
    await (hooks as any).config?.(config);

    const commands = config.command as Record<
      string,
      { template: string; description: string }
    >;
    expect(commands["aide:Deploy Skill"]).toBeDefined();
    // Template must NOT contain "Activate" which previously triggered native skill tool
    expect(commands["aide:Deploy Skill"].template).not.toContain("Activate");
    // Template must instruct model NOT to use the skill tool
    expect(commands["aide:Deploy Skill"].template).toContain(
      "Do NOT use the skill tool",
    );
  });

  it("config handler registers native skill paths as fallback", async () => {
    const hooks = await createHooks(projectDir, projectDir, mockClient);

    const config = { command: {} } as Record<string, unknown>;
    await (hooks as any).config?.(config);

    const skills = config.skills as { paths?: string[] };
    expect(skills).toBeDefined();
    expect(skills.paths).toBeInstanceOf(Array);
    // Should include the .aide/skills and skills directories
    expect(skills.paths!.some((p: string) => p.endsWith(".aide/skills"))).toBe(
      true,
    );
    expect(
      skills.paths!.some(
        (p: string) => p.endsWith("/skills") && !p.includes(".aide"),
      ),
    ).toBe(true);
  });

  it("command handler injects skill into output parts once", async () => {
    const hooks = await createHooks(projectDir, projectDir, mockClient);

    const parts: Array<{ type: string; text: string }> = [];
    await hooks["command.execute.before"]?.(
      { command: "aide:Deploy Skill", sessionID: "s-1", arguments: "to prod" },
      { parts },
    );

    // Should inject skill content into output parts
    expect(parts.length).toBeGreaterThan(0);
    expect(parts[0].text).toContain("Deploy instructions");
    expect(parts[0].text).toContain("<aide-instructions>");

    const output = { system: [] as string[] };
    await hooks["experimental.chat.system.transform"]?.(
      { sessionID: "s-1", model: { providerID: "x", modelID: "y" } },
      output,
    );
    const combined = output.system.join("\n");
    expect(combined).not.toContain("Deploy instructions");
  });
});
