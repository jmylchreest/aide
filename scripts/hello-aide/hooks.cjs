const fs = require("node:fs");
const { join } = require("node:path");
const { spawn, execFileSync } = require("node:child_process");
const assert = require("node:assert/strict");
const { createInterface } = require("node:readline");
function plugin(version) {
  assert(/^\d+\.\d+\.\d+$/.test(version));
  return "@jmylchreest/aide-plugin@" + version;
}
function install(home, profile, version) {
  const env = {
    HOME: home,
    CODEX_HOME: profile,
    TMPDIR: home,
    PATH: process.env.PATH,
  };
  assert(
    profile === join(home, ".codex") &&
      !fs.existsSync(join(profile, "hooks.json")),
  );
  const source = process.env.AIDE_SOURCE;
  const path = join(profile, "hooks.json");
  let prefix = "bunx -y @jmylchreest/aide-plugin hook";
  if (source) {
    assert(
      /^\/[A-Za-z0-9_./-]+$/.test(source),
      "Expected an absolute source path without shell metacharacters",
    );
    prefix = "bun " + join(source, "src", "cli", "index.ts") + " hook";
    const { generateHooksJson } = require(
      join(source, "dist/cli/codex-config.js"),
    );
    fs.cpSync(join(source, "skills"), join(profile, "skills"), {
      recursive: true,
    });
    fs.writeFileSync(path, JSON.stringify(generateHooksJson(prefix)));
  } else
    execFileSync(
      "bunx",
      ["-y", plugin(version), "install", "--platform", "codex"],
      { env, cwd: home, timeout: 90000, stdio: "pipe" },
    );
  const manifest = JSON.parse(fs.readFileSync(path));
  const allowed = new Set(
    "session-start usage-catchup subagent-tracker pre-compact post-compact skill-injector tool-tracker write-guard pre-tool-enforcer context-guard search-enrichment tool-observe post-tool-tracker hud-updater comment-checker context-pruning persistence session-summary agent-cleanup session-end".split(
      " ",
    ),
  );
  const commands = new Set();
  for (const group of Object.values(manifest.hooks).flat())
    for (const hook of group.hooks) {
      const name = hook.command.split(" ").at(-1);
      const managed = !source &&
        hook.command === "bunx --bun --package " + plugin(version) + " aide-plugin hook " + name;
      assert(
        allowed.has(name) &&
          hook.type === "command" &&
          (managed || hook.command === prefix + " " + name),
        "Unexpected AIDE hook",
      );
      if (!source && !managed) hook.command = "bunx -y " + plugin(version) + " hook " + name;
      commands.add(hook.command);
    }
  fs.writeFileSync(path, JSON.stringify(manifest));
  return commands;
}
async function list(home, profile) {
  const proc = spawn("codex", ["app-server", "--listen", "stdio://"], {
    env: { HOME: home, CODEX_HOME: profile, PATH: process.env.PATH },
    cwd: home,
    stdio: ["pipe", "pipe", "ignore"],
    timeout: 15000,
  });
  const send = (data) => proc.stdin.write(JSON.stringify(data) + "\n");
  try {
    send({
      id: 1,
      method: "initialize",
      params: {
        clientInfo: { name: "demo", version: "1" },
        capabilities: { experimentalApi: true },
      },
    });
    for await (const line of createInterface({ input: proc.stdout })) {
      const msg = JSON.parse(line);
      if (msg.id === 1) {
        send({ method: "initialized" });
        send({ method: "hooks/list", id: 2, params: { cwds: [home] } });
      }
      if (msg.id === 2) {
        const data = msg.result.data[0];
        assert(!data.errors?.length);
        return data.hooks;
      }
    }
    throw Error("Could not inspect Codex hooks");
  } finally {
    proc.stdin.end();
  }
}
async function trust(home, profile, commands) {
  const path = join(profile, "hooks.json");
  const hooks = await list(home, profile);
  const entries = hooks.map((h) => {
    assert(
      h.sourcePath === path &&
        h.key.startsWith(path + ":") &&
        h.enabled &&
        commands.has(h.command) &&
        /^sha256:[a-f0-9]{64}$/.test(h.currentHash),
      "Unexpected Codex hook",
    );
    return (
      "[hooks.state." +
      JSON.stringify(h.key) +
      "]\ntrusted_hash=" +
      JSON.stringify(h.currentHash)
    );
  });
  assert(
    hooks.some((h) => h.eventName === "sessionStart") &&
      hooks.some((h) => h.eventName === "userPromptSubmit"),
  );
  fs.appendFileSync(
    join(profile, "config.toml"),
    "\n" + entries.join("\n") + "\n",
  );
  const ready = await list(home, profile);
  assert(
    ready.length === hooks.length &&
      ready.every((h) => h.trustStatus === "trusted" && h.enabled),
  );
  console.log("Verified", ready.length, "Codex lifecycle hooks");
}
function verify(run, source) {
  const events =
    JSON.parse(
      run("observe", "list", "--kind=injection", "--json", "--limit=500"),
    ) || [];
  const relevant = events.filter((e) => e.file === source && e.session);
  assert(
    relevant.length,
    "No " + source + " hook injections in the isolated store",
  );
  console.log("Verified", relevant.length, source, "injection events");
}
module.exports = { install, trust, plugin, verify };
