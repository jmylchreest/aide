const fs = require("node:fs");
const { join, resolve } = require("node:path");
const assert = require("node:assert/strict");
const { execFileSync } = require("node:child_process");
const { setTimeout: delay } = require("node:timers/promises");
const { load } = require("../demostage/src/plan.cjs");
const typeLine = require("./typing.cjs");

function reviewMemory(records) {
  assert(records.length, "No personal review preference after clarification");
  assert(
    records.every((row) => row.kind === "memory"),
    "Review preference was promoted to a decision",
  );
  return records[0];
}

function setup(home, release, vars) {
  const project = join(home, "exports");
  const env = {
    HOME: home,
    PATH: release + ":" + process.env.PATH,
    TMPDIR: home,
    LANG: "C.UTF-8",
    GIT_CONFIG_NOSYSTEM: "1",
    NO_COLOR: "1",
  };
  const run = (program, ...args) =>
    execFileSync(program, args, {
      cwd: project,
      env,
      encoding: "utf8",
      timeout: 30000,
      maxBuffer: 8e6,
    });
  fs.mkdirSync(project);
  run("git", "init", "-q", "-b", "main");
  // Local skills take precedence over the pinned plugin in these disposable projects.
  if (process.env.AIDE_DEMO_SKILLS) {
    const source = resolve(process.env.AIDE_DEMO_SKILLS);
    assert(fs.statSync(source).isDirectory(), "Expected a skill directory");
    fs.cpSync(source, join(project, ".aide/skills"), { recursive: true });
    console.log("Using local AIDE skills from", source);
  }
  const config = join(home, ".aide/config");
  fs.mkdirSync(config, { recursive: true });
  fs.writeFileSync(join(home, "review.md"), vars.teamRule + "\n");
  fs.writeFileSync(
    join(config, "aide.json"),
    JSON.stringify({
      loom: {
        enabled: true,
        teams: ["exports"],
        includes: [
          {
            id: "review",
            provider: "file",
            path: "~/review.md",
            kind: "guidance",
            scope: "team",
            scope_id: "exports",
          },
        ],
      },
    }),
  );
  const aide = (...args) => run("aide", ...args);
  aide("decision", "set", "export-clock", vars.projectRule);
  // Check both stores so a duplicate decision also fails the recording.
  const personal = () =>
    ["memory", "decision"]
      .flatMap(
        (kind) =>
          JSON.parse(
            aide(kind, "--layer=personal", "list", "--format=json") || "[]",
          ) ?? [],
      )
      .filter(
        (row) =>
          row.scope === "personal" &&
          /checklist/i.test(row.content) &&
          /risk/i.test(row.content),
      );
  const check = () => {
    const context = aide("decision", "context");
    assert(
      context.includes(vars.projectRule) && context.includes(vars.teamRule),
      "Missing shared guidance",
    );
    return context;
  };
  check();
  assert.equal(personal().length, 0);
  return { project, env, run, aide, personal, check };
}

async function terminal({ remote, capture }, command, expected) {
  remote("send-text", "/exit");
  remote("send-key", "enter");
  for (let i = 0; i < 60 && !remote("get-text").trim().endsWith("$"); i++)
    await delay(200);
  assert(
    remote("get-text").trim().endsWith("$"),
    "Codex did not return to Bash",
  );
  remote("send-key", "ctrl+l");
  await delay(350);
  const shots = [];
  await typeLine(remote, command, (seconds) =>
    shots.push([capture(), seconds]),
  );
  shots.push([capture(), 1.5]);
  remote("send-key", "enter");
  for (let i = 0; i < 50; i++) {
    await delay(250);
    const text = remote("get-text").replaceAll("\n", "").trim();
    if (text.endsWith("$") && text.includes(expected)) {
      shots.push([capture(), 6]);
      return { shots };
    }
  }
  throw Error("CLI output did not match the saved preference");
}

async function recordPreference({ start, v, save, finish }) {
  const maya = await start("maya");
  await maya.ask(0, v.preference);
  if (!maya.personal().length) await maya.ask(0, v.scope);
  const preference = reviewMemory(maya.personal());
  const cli = v.cli;
  console.log("Personal record:", preference.kind);
  maya.check();
  finish(0);
  const shared = (answer) => /UTC/i.test(answer) && /month/i.test(answer);
  let reply = await maya.ask(1, v.question, true);
  if (!shared(reply.answer)) reply = await maya.ask(1, v.clarify);
  assert(shared(reply.answer), "Maya’s project and team guidance need review");
  reply = await maya.ask(1, v.format);
  assert(
    /checklist/i.test(reply.answer),
    "Maya’s fresh chat did not recall her checklist",
  );
  finish(1);
  const sam = await start("sam");
  let other = await sam.ask(2, v.question, false, reply.shots.at(-1)[0]);
  if (!shared(other.answer)) other = await sam.ask(2, v.clarify);
  assert(shared(other.answer), "Sam's answer needs review");
  await sam.ask(2, v.format);
  assert(
    !sam.check().includes(preference.content) && !sam.personal().length,
    "Personal preference leaked",
  );
  require("./hooks.cjs").verify(sam.aide, "session-start");
  finish(2);
  assert.equal(
    maya.run("bash", "-o", "pipefail", "-c", cli).includes(preference.content),
    true,
  );
  console.log("Recording CLI");
  save(3, "shell", await terminal(maya.display, cli, preference.content), cli);
  finish(3);
}

async function main(file, out) {
  const { capture, scenes, variables: v } = load(file);
  fs.mkdirSync(out);
  const midnight =
    capture.name === "loom-midnight" ? require("./midnight.cjs") : null;
  assert.deepEqual(
    scenes.map((scene) => scene.chapter),
    midnight?.chapters ?? ["01-save", "02-fresh", "03-compare", "04-cli"],
    "Unexpected Loom chapter order",
  );
  const movie = require("./capture.cjs")(out);
  const chapters = scenes.map((s) => [s.chapter, s.title]);
  const save = (index, view, result, prompt, other) => {
    // Keep Maya’s last real screen beside Sam throughout his reply.
    if (other) result.shots[0][2] = other;
    movie.shot({
      ...result,
      title: scenes[index].title,
      route: view,
      takeaway: scenes[index].caption,
      prompt,
    });
  };
  const homes = [],
    children = [];
  let closing;
  function close() {
    return (closing ??= (async () => {
      const results = await Promise.allSettled(
        children.reverse().map((fn) => fn()),
      );
      for (const result of results)
        if (result.status === "rejected")
          console.warn("Shutdown:", result.reason);
      await delay(1000);
      for (const home of homes)
        fs.rmSync(home, { recursive: true, force: true, maxRetries: 5 });
    })());
  }
  for (const signal of ["SIGINT", "SIGTERM", "SIGHUP"])
    process.once(signal, () => close().finally(() => process.exit(1)));
  try {
    const start = async (name) => {
      console.log("Starting", name);
      const home = fs.mkdtempSync("/var/tmp/aide-demo-");
      homes.push(home);
      const release = require("./release.cjs")(home);
      process.env.AIDE_RELEASE = release;
      const profile = setup(home, release, v);
      midnight?.prepare(profile);
      const turn = await require("./live.cjs")(
        home,
        profile.env,
        children,
        false,
        "exports",
        { prepared: true, onReady: (display) => (profile.display = display) },
      );
      profile.ask = async (index, prompt, fresh = false, other) => {
        console.log("Asking", name, prompt);
        const result = await turn(prompt, false, null, fresh);
        save(index, name, result, prompt, other);
        return result;
      };
      return profile;
    };
    const record = midnight?.record ?? recordPreference;
    await record({
      start,
      v,
      save,
      terminal,
      reviewMemory,
      finish: (i) => movie.finish(...chapters[i]),
    });
    fs.writeFileSync(
      join(out, "complete.json"),
      JSON.stringify({ name: capture.name, chapters }),
    );
  } finally {
    await close();
  }
}
if (require.main === module) {
  process.umask(0o077);
  const [file, flag, out] = process.argv.slice(2);
  assert(file && flag === "--capture" && out);
  main(file, resolve(out)).catch((error) => {
    console.error(error);
    process.exitCode = 1;
  });
}
module.exports = { setup, reviewMemory };
