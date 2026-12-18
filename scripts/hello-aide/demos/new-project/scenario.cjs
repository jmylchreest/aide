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
    "Can we start with the Rust and GitHub Actions blueprints in AIDE? How do we usually run tests?",
    "The team already has a Rust setup we can use.",
  );
  const imported = () =>
    ["rust-ci-workflow", "rust-testing"].every((t) => topics().includes(t));
  if (!imported())
    await ask(
      "decisions",
      "I can’t see both blueprints yet. Could you try aide blueprint import rust rust-github-actions and check they’re there?",
      "Let’s check that both sets of defaults made it in.",
    );
  assert(imported(), "Blueprint decisions missing");

  const baseline = topics();
  await ask(
    "decisions",
    "We use Docker in production. Can you make a note of that for later?",
    "That’ll matter when someone else wants to run it.",
  );
  const hostingSaved = async () =>
    (await writeLog()).decisions.some(
      (d) => !baseline.includes(d.topic) && /docker/i.test(d.decision),
    );
  if (!(await hostingSaved()))
    await ask(
      "decisions",
      "Could you save the Docker bit as a project decision?",
      "Will the next person know we use Docker?",
    );
  assert(await hostingSaved(), "Missing Docker hosting decision");
  finish();
  await ask(
    "decisions",
    "Kestrel needs a little Rust service. Could GET /hello?name=Sam call a local mock ten times in a row and give me one report? How could we make a couple fail reliably?",
    "It’s much easier to debug if the same calls fail each time.",
  );
  await ask(
    "decisions",
    "Let’s get a 503 with busy on the fourth call and make the eighth take a second. Give each call 250 ms. No retries, I want to see the failures. Can you save why?",
    "One call gets a busy response. Another takes too long.",
  );
  await ask(
    "decisions",
    "Kestrel expects JSON with an attempts list. Each row needs attempt, ms, status and content. Something like 200 OK and Hello, Sam! Use world if there’s no name.",
    "We want to see what happened on all ten calls.",
  );
  await ask(
    "decisions",
    "Basic auth is fine for this. One user:password in users.txt, a 401 if it’s wrong. Pick free local ports and print the /hello URL. Can you save those decisions and a test plan?",
    "Kestrel needs to know where to connect and how to sign in.",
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
      "Did we miss anything in AIDE? Could you save the bits we left out as separate decisions?",
      "Let’s check our notes while it’s still fresh.",
    );
  assert(await complete(), "Missing project decisions");
  const { rustRetry } = require("../../outcomes.cjs");
  let result = await ask(
    "injections",
    "What did we decide about retries again? Just from memory, why was that?",
    "We’ve started a new chat. Does the reason come through?",
  );
  const recalled = rustRetry(result.initial ?? result.answer);
  if (!result.followed && !recalled)
    result = await ask(
      "decisions",
      "Could you look that up in AIDE? I’d like to see where we wrote down the reason.",
      "Let’s go back to the project notes.",
    );
  console.log(
    "Rust retry evidence",
    JSON.stringify({ recalled, policyFound: rustRetry(result.answer) }),
  );
  if (!rustRetry(result.answer))
    await ask(
      "decisions",
      "Can you show me the original notes on failures and timeouts? Leave them as they are for now.",
      "We’re still missing part of the story.",
    );
  await ask(
    "memories",
    "I’ve forgotten what we called the test client. Could you check AIDE?",
    "We saved the name at the start.",
  );
  finish();
  await require("./implementation.cjs")({ ...ctx, ask, topics });
};
