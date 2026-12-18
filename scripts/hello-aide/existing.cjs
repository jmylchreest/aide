// Use the configured Git revision, including its own shared decisions and tests.
// Neither the current working tree nor the developer's .aide store is copied.
const assert = require("node:assert/strict");
const { execFileSync, spawnSync } = require("node:child_process");
const fs = require("node:fs");
const { join, resolve } = require("node:path");
const { setTimeout: delay } = require("node:timers/promises");
const config = require("./demo-2.json");
const pkg = "aide/pkg/httputil";
const chapters = [
  ["01-survey", "Find your way around a new codebase"],
  ["02-trace", "Follow a download back to its callers"],
  ["03-reproduce", "Check what the tests miss"],
  ["04-recall", "Resume the investigation in a fresh session"],
  ["05-verify", "Prove the fix against the original code"],
];

function prepare(
  home,
  env,
  { ref, commit } = config,
  source = resolve(__dirname, "../.."),
) {
  const tag = /^v\d+\.\d+\.\d+$/.test(ref);
  const sha = /^[0-9a-f]{40}$/;
  assert(
    typeof ref === "string" && (tag || ref === "main" || sha.test(ref)),
    "Set demo-2.json ref to main, a release tag or a full Git commit",
  );
  const remoteRef = tag
    ? "refs/tags/" + ref
    : ref === "main"
      ? "refs/heads/main"
      : ref;

  const mirror = join(home, "team/aide.git");
  const git = (...args) =>
    execFileSync("git", args, { cwd: home, env, encoding: "utf8" }).trim();
  git("init", "-q", "--bare", "-b", "main", mirror);

  git(
    "-C",
    mirror,
    "fetch",
    "--quiet",
    "--no-tags",
    "--depth=20",
    source,
    tag ? remoteRef + ":" + remoteRef : remoteRef,
  );
  // Resolve once so a moving branch cannot change the baseline mid-recording.
  const revision = git("-C", mirror, "rev-parse", "FETCH_HEAD^{commit}");
  if (commit !== undefined)
    assert.equal(
      revision,
      commit,
      "Demo 2 source does not match the configured commit",
    );

  git("-C", mirror, "update-ref", "refs/heads/main", revision);
  fs.unlinkSync(join(mirror, "FETCH_HEAD"));
  return { ref, revision };
}

// Overlay the same independent test on both revisions, outside the working tree.
// A one-nanosecond ceiling makes the original bug observable without a slow sleep.
function check(home, env, original) {
  const cwd = join(home, "aide", pkg);
  const probe = join(home, "ceiling_test.go");
  const overlay = join(home, "probe.json");
  fs.writeFileSync(
    probe,
    [
      "package httputil",
      'import ("testing"; "time")',
      "func TestDemoDelayBound(t *testing.T) {",
      " c := NewClient(WithBaseDelay(time.Second), WithMaxDelay(time.Nanosecond))",
      " for i := 0; i < 16; i++ {",
      '  if d := c.backoff(1); d < 0 || d > time.Nanosecond { t.Fatalf("first retry exceeded limit: %v", d) }',
      " }",
      "}",
    ].join("\n"),
  );
  fs.writeFileSync(
    overlay,
    JSON.stringify({
      Replace: {
        [join(cwd, "demo_ceiling_test.go")]: probe,
      },
    }),
  );
  try {
    const r = spawnSync(
      "go",
      [
        "test",
        "-count=1",
        "-overlay",
        overlay,
        "-run",
        "^TestDemoDelayBound$",
        ".",
      ],
      { cwd, env, encoding: "utf8", timeout: 120000 },
    );
    if (r.error) throw r.error;
    const output = r.stdout + r.stderr;
    console.log(
      original ? "Baseline probe:" : "Fixed probe:",
      output.trim().slice(-380),
    );
    if (original) {
      assert.notEqual(
        r.status,
        0,
        "This checkout already caps the first retry. Choose a pre-fix revision in demo-2.json.",
      );
      assert.equal(r.status, 1);
      assert.match(output, /first retry exceeded limit/);
    } else assert.equal(r.status, 0, output.slice(-500));
  } finally {
    fs.unlinkSync(overlay);
    fs.unlinkSync(probe);
  }
}

module.exports = { prepare, chapters, check };

// Film the actual package tests. Keep the Codex answer visible on the left.
async function tests(ctx, before) {
  const { home, env, children, movie } = ctx;
  const dir = join(home, before ? "red" : "green");
  fs.mkdirSync(dir);
  const { remote, capture } = await require("./display.cjs")(
    dir,
    env,
    children,
  );
  const terminal = await movie.terminal();
  const shots = [];
  const frame = (seconds) => shots.push([terminal, seconds, capture()]);
  async function type(command) {
    for (let i = 0; i < command.length; i += 5) {
      remote("send-text", command.slice(i, i + 5));
      await delay(100);
      frame(0.17);
    }
    remote("send-key", "enter");
    for (let i = 0; i < 300; i++) {
      await delay(360);
      const text = remote("get-text").trim();
      if (text.endsWith("$")) {
        frame(1);
        return text;
      }
      if (i < 5 || i % 6 === 0) frame(0.25);
    }
    throw Error("Test terminal did not return to the prompt");
  }
  await type("cd ../aide/" + pkg);
  const output = await type(
    before ? "go test -count=1 ." : "go test -count=1 -v .",
  );
  console.log(
    before ? "Test before fix" : "Test after fix",
    output.slice(-410),
  );
  assert.match(
    output,
    before ? /--- FAIL: Test/ : /\bPASS\b[\s\S]*\bok\s+github.com/,
  );
  shots.at(-1)[1] = 7;
  await movie.shot(
    chapters[before ? 2 : 4][1],
    "go-tests",
    "",
    "",
    "",
    before
      ? "The new test fails on the original code."
      : "The same package now passes, including the regression test.",
    "",
    { shots, revealAt: -1 },
  );
}

async function record(ctx) {
  const { show, finish, terminal, writeLog, home, env, project } = ctx;
  const ask = (view, prompt, narration, filter = "") =>
    show(view, prompt, "", "", narration, filter);
  const go = () =>
    execFileSync("go", ["test", "-count=1", "."], {
      cwd: join(project, pkg),
      env,
      encoding: "utf8",
      timeout: 120000,
    });
  const { ref, revision } = ctx.source;
  assert.equal(terminal("git rev-parse HEAD"), revision);
  check(home, env, true);
  await ask(
    "survey",
    "I’ve just joined the team. Can you survey this repo and give me a quick tour? Where should I start?",
    `A fresh clone of AIDE ${ref === revision ? revision.slice(0, 12) : ref}, with its own history and team decisions.`,
  );
  const hasMap = () =>
    /"kind"/.test(terminal("aide survey list --json --limit=2"));
  if (!hasMap())
    await ask(
      "survey",
      "Can you run the AIDE survey so I can see the map too?",
      "The survey groups the code by responsibility.",
    );
  assert(hasMap(), "Repository survey missing");
  const initial = await writeLog();
  assert(
    initial.decisions.some((d) => d.topic === "cross-platform-compatibility"),
    "Team decisions missing",
  );
  await ask(
    "decisions",
    "What conventions has the team already agreed on that I should know before changing anything?",
    "The project brings its decisions along with the code.",
    "cross-platform",
  );
  finish();

  await ask(
    "code",
    "A grammar download sometimes takes longer than expected. Where does it go when the server is busy?",
    "Tracing a download from the caller to the shared HTTP client.",
  );
  await ask(
    "code",
    "Who else uses that retry logic? What could we break if we changed it?",
    "Checking which other requests share the same retry policy.",
  );
  finish();

  console.log("Original tests:", go().trim());

  const released = execFileSync(
    "git",
    ["show", revision + ":" + pkg + "/retry.go"],
    { cwd: project, env },
  );
  const unchanged = () =>
    fs.readFileSync(join(project, pkg, "retry.go")).equals(released);
  assert(unchanged(), "Source changed before reproduction");
  await ask(
    "code",
    "I set a 100 ms maximum wait, but the first retry sometimes takes longer. Can you add a reliable failing regression test? Leave the fix for now.",
    "A passing suite can still miss a caller’s configuration.",
  );
  assert(unchanged(), "Reproduction changed the implementation");
  await tests(ctx, true);
  finish();

  await ask(
    "decisions",
    "Before we touch the code, can you record our decision? The limit applies to every wait, including the first. Keep the jitter and retry count.",
    "The team records how the delay limit should work.",
  );
  const previous = new Set(initial.decisions.map((d) => d.topic));
  const saved = async () =>
    (await writeLog()).decisions.some(
      (d) =>
        !previous.has(d.topic) &&
        /retry|retries|backoff/i.test(d.decision + " " + d.topic),
    );
  if (!(await saved()))
    await ask(
      "decisions",
      "Can you save that as a project decision for the next person?",
      "A future session needs the reasoning too.",
    );
  assert(await saved(), "No new retry decision");
  await ask(
    "injections",
    "I’m picking up the retry issue. What did we agree to change, and what should stay the same?",
    "A new Codex conversation starts with the saved decisions.",
  );
  finish();

  await ask(
    "code",
    unchanged()
      ? "Let’s fix it and run the package tests."
      : "Can you check the fix against that decision and run the package tests?",
    "Checking the implementation against the saved decision.",
  );
  const verified = () => {
    try {
      go();
      check(home, env, false);
      return !unchanged();
    } catch (e) {
      console.log("Check failed:", e.message.slice(0, 240));
      return false;
    }
  };
  if (!verified()) {
    await ask(
      "code",
      "The independent check still fails. Can you check the first wait when the maximum is smaller than the starting delay and rerun the tests?",
      "Checking the edge case against the team’s decision.",
    );
    assert(verified(), "Retry ceiling check failed");
  }
  await tests(ctx, false);
  finish();
}

module.exports.record = record;
