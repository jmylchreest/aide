const typeLine = require("../../typing.cjs");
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
  ["01-survey", "Where do I start?"],
  ["02-trace", "What happens when the server’s busy?"],
  ["03-reproduce", "Can the first wait exceed 100 ms?"],
  ["04-recall", "Will a fresh chat remember the plan?"],
  ["05-verify", "Does the same test pass now?"],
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
    await typeLine(remote, command, frame);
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
      ? "The current first wait can exceed our proposed 100 ms budget."
      : "The new test passes along with the rest.",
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
  const overview = await ask(
    "survey",
    "Can you help me get familiar with this project?",
    `We’re starting with a fresh copy of AIDE ${ref === revision ? revision.slice(0, 12) : ref}.`,
  );
  if (!hasMap())
    await ask(
      "survey",
      "Could you walk me through the codebase structure and the main entry points?",
      "The survey shows how the pieces fit together.",
    );
  assert(hasMap(), "Repository survey missing");
  const initial = await writeLog();
  checkTeam(initial);
  if (overview.handled !== "team-platforms")
    await ask(
      "decisions",
      "Anything the team’s agreed on that I should know about? Do we need to support Windows too?",
      "The team’s notes came with the repo.",
      "cross-platform",
    );
  finish();

  const diagnosis = await ask(
    "code",
    "I’ve got a problem with a grammar download. It looks stuck when the server’s busy. Can you take a look without changing anything yet?",
    "A busy server can make the downloader wait between attempts.",
  );
  if (diagnosis.handled !== "shared-client") {
    if (!/\b(?:retr(?:y|ies|ying)|back[ -]?off)\b/i.test(diagnosis.answer))
      await ask(
        "code",
        "I noticed it happens when the server’s busy. Where do we decide how long to wait before trying again?",
        "Let’s follow the wait back to the HTTP client.",
      );
    await ask(
      "code",
      "Who else uses that retry logic? I’d hate to break something else.",
      "A change here could affect more than downloads.",
    );
  }
  finish();

  if (ctx.explore) {
    assert(unchanged(), "Exploration changed the source");
    return;
  }
  console.log("Original tests:", go().trim());

  assert(unchanged(), "Source changed before reproduction");
  await ask(
    "code",
    "Can we try a faster first retry? I’d like a failing test called TestFirstRetryBudget for a 100 ms ceiling on the default client’s first wait. Check the bound directly. Leave the implementation alone for now.",
    "We’re trying a shorter first wait without changing the later ones.",
  );
  assert(unchanged(), "Reproduction changed the implementation");
  await tests(ctx, true);
  finish();

  await ask(
    "decisions",
    "We’ve decided to cap just the first retry. Cap it at 100 ms in the shared client, respecting smaller limits. Keep later waits, jitter and the retry count unchanged. No edits yet.",
    "We want a shorter wait without changing how often we retry.",
  );
  if (!(await saved(initial)))
    await ask(
      "decisions",
      "I’ll have to pick this up another day. Will the next person know what we decided?",
      "Let’s leave a note for whoever picks this up.",
    );
  assert(await saved(initial), "No new retry decision");
  let result = await ask(
    "injections",
    "I’m picking up the retry issue again. Where did we land on that?",
    "We’ve opened a new chat. Watch what AIDE brings across.",
  );
  const { goRetry } = require("../../outcomes.cjs");
  const recalled = goRetry(result.initial ?? result.answer);
  if (!result.followed && !recalled)
    result = await ask(
      "decisions",
      "What do the project notes say about what should stay the same?",
      "Let’s check what we agreed before editing the code.",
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
      ? "Let’s implement that first retry cap and run the package tests."
      : "Does the fix match what we agreed? Can you run the package tests too?",
    "Will the first wait stay under the limit?",
  );
  if (!verified()) {
    await ask(
      "code",
      "Please double-check the first wait with a smaller configured max and make sure the second wait is unchanged. Can you rerun the tests?",
      "Even the first retry has to respect the limit.",
    );
    assert(verified(), "Retry ceiling check failed");
  }
  await tests(ctx, false);
  finish();
}

module.exports = { record, prepare, chapters };
