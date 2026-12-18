// Capture only a new X server. Never fall back to the caller's display.

const typeLine = require("./typing.cjs");
const { mkdirSync, symlinkSync, writeFileSync } = require("node:fs");
const { join } = require("node:path");
const { setTimeout: delay } = require("node:timers/promises");
const assert = require("node:assert/strict");

module.exports = async function live(
  home,
  env,
  children,
  reviewTools,
  repoName,
  { prepared = false, onReady } = {},
) {
  const existing = repoName === "aide";
  const project = join(home, repoName);
  const profile = join(home, ".codex");
  mkdirSync(profile);
  symlinkSync(
    join(
      process.env.CODEX_HOME || join(process.env.HOME, ".codex"),
      "auth.json",
    ),
    join(profile, "auth.json"),
  );
  writeFileSync(
    join(profile, "AGENTS.md"),
    "Keep replies concise and conversational. Verify claims before reporting them. Only take credit for work you performed. Only accept findings when explicitly asked. " +
      (prepared || existing
        ? "Only use local tests. Do not deploy or publish anything."
        : "Limit builds and tests to the local Rust project. Do not deploy or publish anything."),
  );
  const hooks = require("./hooks.cjs");
  const commands = hooks.install(
    home,
    profile,
    require("node:fs")
      .readFileSync(join(process.env.AIDE_RELEASE, "version"), "utf8")
      .trim(),
  );
  const tools = [
    "instance_info",
    "memory_add",
    "memory_list",
    "decision_get",
    "decision_set",
    "decision_list",
    ...(existing
      ? [
          "survey_stats",
          "survey_run",
          "survey_list",
          "survey_search",
          "survey_graph",
          "code_symbols",
        ]
      : []),
    "code_search",
    "code_references",
    "findings_list",
    "findings_search",
    ...(reviewTools ? ["findings_report", "findings_resolve"] : []),
    "findings_stats",
    "findings_accept",
    "code_outline",
    "code_read_symbol",
  ];
  writeFileSync(
    join(profile, "config.toml"),
    [
      'sandbox_mode="workspace-write"',
      'approval_policy="never"',
      "[features]",
      "hooks=true",
      "memories=false",
      "external_agent_memory_import=false",
      "[memories]",
      "generate_memories=false",
      "use_memories=false",
      "[sandbox_workspace_write]",
      "network_access=true",
      "exclude_slash_tmp=true",
      "writable_roots=" + JSON.stringify([home]),
      "[shell_environment_policy.set]",
      "PATH=" + JSON.stringify(env.PATH),
      ...(existing
        ? ['GOPROXY="off"', 'GOTOOLCHAIN="local"']
        : ['CARGO_NET_OFFLINE="true"']),
      '[projects."' + project + '"]',
      'trust_level="trusted"',
      "[mcp_servers.aide]",
      "command=" + JSON.stringify(join(process.env.AIDE_RELEASE, "aide")),
      'args=["mcp","--code-watch-delay=30m"]',
      "enabled_tools=" + JSON.stringify(tools),
      ...tools.map((t) => "tools." + t + '.approval_mode="approve"'),
    ].join("\n"),
  );
  await hooks.trust(home, profile, commands);
  const features = require("node:child_process").execFileSync(
    "codex",
    ["features", "list"],
    {
      cwd: home,
      env: { HOME: home, CODEX_HOME: profile, PATH: env.PATH },
      encoding: "utf8",
    },
  );
  for (const name of ["memories", "external_agent_memory_import"]) {
    const line = features.split("\n").find((l) => l.split(/\s+/)[0] === name);
    assert(
      line && /\bfalse\s*$/.test(line),
      "Cannot verify Codex feature " + name,
    );
    console.log(line.trim());
  }
  const { remote, capture } = await require("./display.cjs")(
    home,
    env,
    children,
    profile,
  );
  let intro = [];
  if (prepared) {
    assert(/^[a-z][a-z0-9-]*$/.test(repoName));
    remote("send-text", "cd " + repoName + " && codex");
    remote("send-key", "enter");
  } else intro = await require("./intro.cjs")(remote, capture, existing);
  for (let i = 0; i < 150 && !remote("get-text").includes("for shortcuts"); i++)
    await delay(300);
  onReady?.({ remote, capture });
  let index = 0;
  return async function turn(prompt, trace, tail, fresh = Boolean(tail)) {
    index++;
    const screen = () => remote("get-text").trim();
    if (!screen().includes("for shortcuts"))
      throw Error("Codex CLI is not ready");
    const shots = index === 1 ? intro : [];
    let verifyContext;
    if (fresh) {
      // Start an empty conversation so the previous answer is unavailable.
      const decisions = () =>
        (
          JSON.parse(
            require("node:child_process").execFileSync(
              "aide",
              ["observe", "list", "--kind=injection", "--json", "--limit=500"],
              { env, cwd: project, encoding: "utf8", maxBuffer: 8e6 },
            ),
          ) || []
        ).filter((e) => e.file === "session-start" && e.subtype === "decision");
      const old = new Set(decisions().map((e) => e.session));
      await typeLine(remote, "/new", (seconds) =>
        shots.push([capture(), seconds]),
      );
      await delay(200);
      shots.push([capture(), 1, await tail?.frame()]);
      remote("send-key", "enter");
      let selected = false;
      for (let i = 0; i < 40; i++) {
        await delay(450);
        shots.push([capture(), 0.35, await tail?.frame()]);
        if (!selected && /› 1\. Use current Git worktree/.test(screen())) {
          selected = true;
          remote("send-key", "enter");
          continue;
        }
        if (
          i > 2 &&
          screen().includes("for shortcuts") &&
          screen().includes("Ask Codex to do anything")
        )
          break;
      }
      assert(
        screen().includes("for shortcuts"),
        "New Codex conversation unavailable",
      );
      // Codex can defer SessionStart until it receives the first message.
      verifyContext = () => {
        const current = decisions().filter(
          (e) => e.session && !old.has(e.session),
        );
        assert(
          current.length,
          "No session-start decisions in fresh Codex conversation",
        );
        console.log(
          "Verified",
          current.length,
          "Codex decision injections in fresh conversation",
        );
      };
      await delay(600);
      shots.push([capture(), 2, await tail?.frame()]);
    }
    // Keep the code walkthrough legible even when the lookup is fast.
    if (trace) shots.push([capture(), 0.6]);
    const start = shots.length;
    await typeLine(remote, prompt, (seconds) =>
      shots.push([capture(), seconds]),
    );
    if (tail) shots.push([capture(), 0.55, await tail.frame()]);
    remote("send-key", "enter");
    const submitted = shots.length;
    let working = false,
      idle = 0;
    for (let i = 0; i < 1500; i++) {
      await delay(380);
      const text = screen();
      if (
        /Allow the .*MCP|Sign in to ChatGPT|unexpected status|usage limit reached/i.test(
          text,
        )
      )
        throw Error("Codex needs attention. Capture stopped.");
      if (text.includes("esc to interrupt")) working = true;
      idle =
        working &&
        !text.includes("esc to interrupt") &&
        text.includes("for shortcuts")
          ? idle + 1
          : 0;
      if (i < 6 || i % (i > 100 ? 12 : trace || index === 1 ? 2 : 4) === 0)
        shots.push([capture(), 0.32, await tail?.frame()]);
      if (idle >= 2) {
        verifyContext?.();
        if (index === 1 && !existing && !prepared)
          assert(text.includes(repoName));
        shots.push([
          capture(),
          index === 1 ? 12 : prompt.includes("assess") ? 10 : 6,
          await tail?.frame(),
        ]);
        // Status can appear once the opening command is running. For later
        // turns the post-turn snapshot is only accurate at completion.
        const ready = shots.length - 1;
        return {
          shots,
          answer:
            text
              .split(/^› /m)
              .filter((part) => !part.startsWith("Ask Codex to do anything"))
              .at(-1)
              ?.split("\n")
              .slice(1)
              .join("\n")
              .trim() || text,
          reading: {
            start,
            submitted,
            words: prompt.trim().split(/\s+/).length,
            answer: ready,
          },
          revealAt:
            index === 1 && !existing ? Math.min(submitted + 6, ready) : ready,
        };
      }
    }
    throw Error("Timed out waiting for Codex turn " + index);
  };
};
