// The recorder asks questions and checks evidence. Only the developer's
// recorded session may import blueprints, set decisions or edit the app.
const assert = require("node:assert/strict");
module.exports = async function scenario(ctx) {
  const { show, finish, terminal, writeLog } = ctx;
  const ask = (view, prompt, narration, filter = "") =>
    show(view, prompt, "", "", narration, filter);
  const topics = () =>
    terminal("aide decision list")
      .split("\n")
      .slice(1)
      .map((line) => line.trim().split(/\s+/)[1]);
  await ask(
    "decisions",
    "Please import the Rust and Rust GitHub Actions blueprints with the aide CLI. Which checks do we get?",
    "What standards can we reuse before writing any code?",
  );
  const imported = () =>
    ["rust-ci-workflow", "rust-testing"].every((t) => topics().includes(t));
  if (!imported())
    await ask(
      "decisions",
      "I can't see both sets of decisions yet. Please run aide blueprint import rust rust-github-actions here and check the result.",
      "Checking that both sets of conventions reached this repository.",
    );
  assert(imported(), "Blueprint decisions missing");
  const inherited = topics().length;
  const baseline = topics();
  await ask(
    "decisions",
    "We run our services in Docker containers in production. This should fit that model too. Can you record that?",
    "How the team runs its services is part of the project brief.",
  );
  const hostingSaved = async () =>
    (await writeLog()).decisions.some(
      (d) => !baseline.includes(d.topic) && /docker/i.test(d.decision),
    );
  if (!(await hostingSaved()))
    await ask(
      "decisions",
      "Could you save our production hosting convention as a project decision?",
      "Checking that the team’s hosting choice is in the decision log.",
    );
  assert(await hostingSaved(), "Missing Docker hosting decision");
  await ask(
    "decisions",
    "So what are we building, and which conventions did we inherit?",
    "The project has a purpose and " + inherited + " inherited decisions.",
    "rust-",
  );
  finish();
  await ask(
    "decisions",
    "I’d like a little REST service with Basic auth from a test file. Pass a name to a local mock that fails about one time in four. Show me the timing and actual response for each of ten calls, even when some fail. What design decisions do we still need to agree on?",
    "A simple greeting gets interesting when the next service stops answering.",
    "rust-testing",
  );
  await ask(
    "decisions",
    "Keep it local. One GET /hello?name=Sam should return the whole report. Default to world and challenge bad or missing credentials with a 401. How should we handle timeouts and retries?",
    "A predictable failure makes the next run easy to compare.",
    "rust-error-handling",
  );
  await ask(
    "decisions",
    "Ten calls per request, one at a time, no retries. Return 503 with busy on four and delay eight by a second. Give each call 250 ms, then carry on.",
    "The failure pattern starts over with each greeting.",
  );
  await ask(
    "decisions",
    "Our test client expects JSON with an attempts array. Each entry needs attempt, ms, status and content. Use the HTTP status text or timeout, and null for a missing body.",
    "Every attempt stays visible, even when a response never arrives.",
  );
  await ask(
    "decisions",
    "Use users.txt for one user:password pair. Give both services random loopback ports and print the /hello URL on startup. Can you save what we’ve agreed and why, including how we’ll test it?",
    "Recording the behaviour we want to verify later.",
  );
  const recorded = async () =>
    (await writeLog()).decisions.filter((d) => !prior.has(d.topic));
  const prior = new Set(baseline);
  const complete = async () => {
    const rows = await recorded(),
      text = JSON.stringify(rows);
    return (
      rows.length >= 4 &&
      [/250/, /503/, /retr/i, /401|basic/i, /timeout|deadline/i].every((re) =>
        re.test(text),
      )
    );
  };
  if (!(await complete()))
    await ask(
      "decisions",
      "Can you check the saved decisions against our requirements and record any gaps?",
      "Checking the log for gaps while the conversation is fresh.",
    );
  assert(await complete(), "Missing project decisions");
  const count = (await recorded()).length;
  await ask(
    "injections",
    "What did we decide about retries, and why? Answer from the context you already have, without tools.",
    "Starting a fresh conversation brings the project decisions back into view.",
  );
  await ask(
    "decisions",
    "Can you show me the full decision log, grouped by what we inherited and what we agreed here? What have we missed?",
    count +
      " new decisions sit alongside " +
      inherited +
      " inherited conventions.",
  );
  finish();
  await require("./implementation.cjs")({ ...ctx, ask, topics });
};
