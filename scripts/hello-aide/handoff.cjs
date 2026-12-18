const fs = require("node:fs");
const { join } = require("node:path");
const { execFileSync } = require("node:child_process");
const { setTimeout: delay } = require("node:timers/promises");
const assert = require("node:assert/strict");
const { configure, credential } = require("./opencode.cjs");

module.exports = async function handoff({
  home,
  proof,
  instance,
  children,
  project,
  terminal,
  movie,
  title,
}) {
  const guest = join(home, "teammate");
  fs.mkdirSync(guest);
  const config = ".aide/config/aide.json";
  fs.mkdirSync(join(project, ".aide/config"), { recursive: true });
  fs.writeFileSync(
    join(project, config),
    JSON.stringify({ share: { auto_import: true } }),
  );
  terminal("aide share export --decisions");
  terminal(
    "git add -f .aide/shared .aide/config/aide.json" +
      (proof ? "" : " Cargo.toml Cargo.lock .dockerignore"),
  );
  if (fs.existsSync(join(project, ".gitignore")))
    terminal("git add .gitignore");
  if (!proof) {
    for (const dir of [
      "src",
      "crates",
      "tests",
      "Dockerfile",
      "Containerfile",
      "README.md",
    ]) {
      if (fs.existsSync(join(project, dir))) terminal("git add -- " + dir);
    }
    assert(terminal("git ls-files").includes(".rs"), "Missing Rust sources");
  }
  assert(
    !terminal("git ls-files")
      .split("\n")
      .some((f) => /(^|\/)users\.txt$/.test(f)),
    "Test credentials must stay private",
  );
  terminal(
    "git -c user.name=Demo -c user.email=demo@example.invalid commit -qm 'Share Hello AIDE and its decisions'",
  );
  const topics = (list) =>
    list
      .trim()
      .split("\n")
      .slice(1)
      .map((l) => l.trim().split(/\s+/)[1])
      .sort();
  const expected = topics(terminal("aide decision list"));
  const aide = join(process.env.AIDE_RELEASE, "aide");
  configure(guest, aide);
  // Only the OpenCode process reads the key. Do not put it in terminal input.
  const pipe = join(guest, "provider");
  execFileSync("mkfifo", ["-m", "600", pipe]);
  fs.mkdirSync(join(guest, "bin"));
  fs.writeFileSync(
    join(guest, "bin", "opencode"),
    '#!/bin/bash\nread -r OPENROUTER_API_KEY < "$HOME/provider" || exit 1\nexport OPENROUTER_API_KEY\nexec /usr/bin/opencode "$@"\n',
    { mode: 0o700 },
  );
  const { remote, capture } = await require("./display.cjs")(
    guest,
    { PATH: guest + "/bin:/usr/bin:/bin" },
    children,
  );
  const left = await movie.terminal();
  let shots = [];
  let reading;
  let tail;
  const frame = async (seconds) => {
    const screenshot = capture();
    shots.push(
      tail
        ? [screenshot, seconds, await tail.frame()]
        : [left, seconds, screenshot],
    );
  };
  const save = async (takeaway) => {
    await movie.shot(
      title,
      tail ? "guest-injections" : "guest",
      "",
      "",
      "",
      takeaway,
      "",
      {
        shots,
        revealAt: -1,
        reading,
      },
    );
    shots = [];
    reading = undefined;
  };
  async function type(line, model = false) {
    const start = shots.length;
    for (let pos = 0; pos < line.length; pos += 6) {
      remote("send-text", line.slice(pos, pos + 6));
      await delay(90);
      await frame(0.18);
    }
    if (model)
      reading = {
        start,
        submitted: shots.length,
        words: (line.split('"')[1] || line).trim().split(/\s+/).length,
      };
    const key = model ? credential() : null;
    remote("send-key", "enter");
    if (model) {
      execFileSync(
        "timeout",
        ["10", "bash", "-c", 'cat > "$1"', "demo", pipe],
        { input: key + "\n", stdio: ["pipe", "ignore", "ignore"] },
      );
    }
    for (let i = 0; i < 150; i++) {
      await delay(500);
      const screen = remote("get-text").trim();
      if (screen.includes("sk-or-"))
        throw Error("Provider credential appeared in output");
      if (screen.endsWith("$")) {
        await frame(model ? 9 : 1.4);
        return screen;
      }
      if (i < 6 || i % 3 === 0) await frame(0.45);
    }
    throw Error("OpenCode demo command timed out");
  }
  await type("git clone --no-local ../hello-aide");
  await type("cd hello-aide");
  const run = (...args) =>
    execFileSync(aide, args, {
      cwd: join(guest, "hello-aide"),
      env: { HOME: guest, TMPDIR: guest, PATH: "/usr/bin:/bin" },
      encoding: "utf8",
    });
  await save(
    "We exported the decisions to Git and enabled auto-import. A teammate clones the repository.",
  );
  const { url, version } = await instance(guest);
  tail = await require("./tail.cjs")(movie.page, url + "injections", version);
  let answer = await type(
    'opencode run --standalone "Why does call eight time out? What deadline did we agree on, and should we retry? Answer briefly from the context you already have, without tools."',
    true,
  );
  const explained = () =>
    /250[ *_-]*(ms|milliseconds)/i.test(answer) &&
    /retr(y|ies|ied|ying)/i.test(answer);
  if (!explained()) {
    await save(
      "Looking for the original reasoning in a fresh project session.",
    );
    answer = await type(
      'opencode run --standalone --continue "Please look up the project decisions about the mock and the HTTP client. What is the per-call timeout in milliseconds, and why do we have that retry policy?"',
      true,
    );
  }
  if (!explained())
    throw Error("OpenCode did not explain the deadline and retry policy");
  shots.at(-1)[2] = await tail.finish();
  assert.deepEqual(topics(run("decision", "list")), expected);
  require("./hooks.cjs").verify(run, "opencode-system");
  await save(
    "OpenCode receives the project context from a fresh clone, without the original chat.",
  );
};
