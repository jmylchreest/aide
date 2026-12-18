const assert = require("node:assert/strict");
const fs = require("node:fs");
const { join } = require("node:path");
const { setTimeout: delay } = require("node:timers/promises");
const { checks, pkg } = require("./checks.cjs");
const config = require("./config.json");
const prepare = (home, env) =>
  require("../../recorder/source.cjs").prepare(
    home,
    env,
    config,
    __dirname,
    "aide.git",
  );
const chapters = [
  ["01-survey", "Find your way around a new codebase"],
  ["02-trace", "Follow a download back to its callers"],
  ["03-reproduce", "Check what the tests miss"],
  ["04-recall", "Resume the investigation in a fresh session"],
  ["05-verify", "Prove the fix against the original code"],
];

// Film the actual package tests. Keep the Codex answer visible on the left.
async function tests(ctx, before) {
  const { home, env, children, movie } = ctx;
  const dir = join(home, before ? "red" : "green");
  fs.mkdirSync(dir);
  const { remote, capture } = await require("../../display.cjs")(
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
  const { show, finish, writeLog } = ctx;
  const ask = (view, prompt, narration, filter = "") =>
    show(view, prompt, "", "", narration, filter);
  const { go, unchanged, verified, hasMap, saved, checkTeam } = checks(ctx);
  const { ref, revision } = ctx.source;
  await ask(
    "survey",
    "I’ve just joined. A grammar download stalls. Use the AIDE survey to show where to start. Keep it brief.",
    `A fresh clone of AIDE ${ref === revision ? revision.slice(0, 12) : ref}, with its own history and team decisions.`,
  );
  if (!hasMap())
    await ask(
      "survey",
      "Can you run the AIDE survey so I can see the map too?",
      "The survey groups the code by responsibility.",
    );
  assert(hasMap(), "Repository survey missing");
  const initial = await writeLog();
  checkTeam(initial);
  await ask(
    "decisions",
    "Which shared decision should guide a portable retry test? Cite the relevant project rule.",
    "The project brings its decisions along with the code.",
    "cross-platform",
  );
  finish();

  await ask(
    "code",
    "Use the AIDE index to trace a busy-server response from the grammar downloader to the retry delay function.",
    "Tracing a download from the caller to the shared HTTP client.",
  );
  await ask(
    "code",
    "Who else uses that retry logic? Show one indexed reference and the risk of changing it.",
    "Checking which other requests share the same retry policy.",
  );
  finish();

  console.log("Original tests:", go().trim());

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
    "Record a project decision before the fix. The limit applies to every wait, including the first. Keep the jitter and retry count.",
    "The team records how the delay limit should work.",
  );
  if (!(await saved(initial)))
    await ask(
      "decisions",
      "Can you save that as a project decision for the next person?",
      "A future session needs the reasoning too.",
    );
  assert(await saved(initial), "No new retry decision");
  let result = await ask(
    "injections",
    "I’m picking up the retry issue. What did we agree to change, and what should stay the same? Cite the decision.",
    "Can a fresh session recover the constraint and what must stay unchanged?",
  );
  const { goRetry } = require("../../outcomes.cjs");
  const recalled = goRetry(result.initial ?? result.answer);
  if (!result.followed && !recalled)
    result = await ask(
      "decisions",
      "Check the saved retry decision. What is the exact constraint, including the parts we should leave unchanged?",
      "Checking the stored decision before editing the client.",
    );
  console.log(
    "Go retry evidence",
    JSON.stringify({ recalled, policyFound: goRetry(result.answer) }),
  );
  if (!goRetry(result.answer))
    throw Error("Retry constraint remains unconfirmed after lookup");
  finish();

  await ask(
    "code",
    unchanged()
      ? "Let’s fix it and run the package tests."
      : "Can you check the fix against that decision and run the package tests?",
    "Checking the implementation against the saved decision.",
  );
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

module.exports = { record, prepare, chapters };
