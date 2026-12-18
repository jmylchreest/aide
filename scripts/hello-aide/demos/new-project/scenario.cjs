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
    "Import the Rust and Rust GitHub Actions blueprints with AIDE. Which test command did we inherit?",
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
  finish();
  await ask(
    "decisions",
    "Kestrel needs a Rust service. One GET /hello?name=Sam must report ten sequential calls to a local mock. Default to world. How can we demonstrate repeatable failures? Keep the answer brief.",
    "The client needs the same failure pattern on every request.",
  );
  await ask(
    "decisions",
    "Return 503 with busy on four. Delay eight by a second. Use a 250 ms deadline per call and no retries so failures stay visible. Save the policy and reasoning in AIDE.",
    "Can the next developer find out why we never retry?",
  );
  await ask(
    "decisions",
    "Return JSON with an attempts array. Include attempt, ms, status and content. Use HTTP status text or timeout and null for a missing body. Successful responses say Hello, Sam!",
    "Each attempt gets its own row in the report.",
  );
  await ask(
    "decisions",
    "Use Basic auth with one user:password pair in users.txt. Challenge bad or missing credentials with 401. Use random loopback ports and print the /hello URL. Record our decisions separately, including tests.",
    "The project log records the contract before implementation.",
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
  const { rustRetry } = require("../../outcomes.cjs");
  let result = await ask(
    "injections",
    "What did we decide about retries, and why? Answer from the context you already have, without tools.",
    "Can a fresh conversation explain the retry policy?",
  );
  const recalled = rustRetry(result.initial ?? result.answer);
  if (!result.followed && !recalled)
    result = await ask(
      "decisions",
      "Look up our retry policy in AIDE. What is the rule and why did we choose it? Cite the topic.",
      "Checking the recorded rule after the fresh-session answer.",
    );
  console.log(
    "Rust retry evidence",
    JSON.stringify({ recalled, policyFound: rustRetry(result.answer) }),
  );
  if (!rustRetry(result.answer))
    await ask(
      "decisions",
      "Show the exact saved decisions about mock failures and deadlines, including any missing rationale. Do not change the records.",
      "Reviewing the saved evidence. The answer remains unconfirmed.",
    );
  await ask(
    "memories",
    "What is our test client called? Look up the saved project memory and give a one-line answer.",
    "Which client name did we save at the start?",
  );
  finish();
  await require("./implementation.cjs")({ ...ctx, ask, topics });
};
