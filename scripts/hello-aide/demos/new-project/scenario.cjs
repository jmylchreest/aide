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
    "We’re using Rust and GitHub Actions. Do we have a standard setup we can start from?",
    "The team already has a Rust setup we can use.",
  );
  const imported = () =>
    ["rust-ci-workflow", "rust-testing"].every((t) => topics().includes(t));
  if (!imported())
    await ask(
      "decisions",
      "Let’s go with both the Rust and GitHub Actions blueprints for this project.",
      "Let’s check that both sets of defaults made it in.",
    );
  assert(imported(), "Blueprint decisions missing");

  const baseline = topics();
  await ask(
    "decisions",
    "We’ve decided to use Docker in production for this one.",
    "That’ll matter when someone else wants to run it.",
  );
  const hostingSaved = async () =>
    (await writeLog()).decisions.some(
      (d) => !baseline.includes(d.topic) && /docker/i.test(d.decision),
    );
  if (!(await hostingSaved()))
    await ask(
      "decisions",
      "How will someone joining the project know what we decided about hosting?",
      "Will the next person know we use Docker?",
    );
  assert(await hostingSaved(), "Missing Docker hosting decision");
  finish();
  await ask(
    "decisions",
    "Let’s just agree on the design for now. Hold off on code until I ask. Kestrel needs a little Rust service. Could GET /hello?name=Sam call a local mock ten times in a row and give me one report? How could we make a couple fail reliably?",
    "It’s much easier to debug if the same calls fail each time.",
  );
  await ask(
    "decisions",
    "Let’s get a 503 with busy on the fourth call and make the eighth take a second. We’ve decided on a 250 ms timeout and no retries so both failures show up in the report.",
    "One call gets a busy response. Another takes too long.",
  );
  await ask(
    "decisions",
    "Kestrel expects JSON with an attempts list. Each row needs attempt, ms, status and content. Something like 200 OK and Hello, Sam! Use world if there’s no name.",
    "We want to see what happened on all ten calls.",
  );
  await ask(
    "decisions",
    "Basic auth is fine for this. One user:password in users.txt, a 401 if it’s wrong. Pick free local ports and print the /hello URL. What should we test?",
    "Kestrel needs to know where to connect and how to sign in.",
  );
  const recorded = async () =>
    (await writeLog()).decisions.filter((d) => !prior.has(d.topic));
  const prior = new Set(baseline);
  const complete = async () => {
    const rows = await recorded(),
      text = JSON.stringify(rows);
    return [/250/, /503/, /retr/i, /401|basic/i, /timeout|deadline/i].every(
      (re) => re.test(text),
    );
  };
  if (!(await complete()))
    await ask(
      "decisions",
      "Someone else might pick this up tomorrow. Could you fill any gaps in our project decisions before we start coding?",
      "Let’s check our notes while it’s still fresh.",
    );
  if (!(await complete()))
    await ask(
      "decisions",
      "Let’s include the login rules, the exact failures on four and eight, and why we have a timeout with no retries in the project decisions.",
      "Could a teammate reconstruct the behaviour from our notes?",
    );
  assert(await complete(), "Missing project decisions");
  const { rustRetry } = require("../../outcomes.cjs");
  let result = await ask(
    "injections",
    "What did we decide about retries again? Why was that?",
    "We’ve started a new chat. Does the reason come through?",
  );
  const recalled = rustRetry(result.initial ?? result.answer);
  if (!result.followed && !recalled)
    result = await ask(
      "decisions",
      "What do our project notes say about that?",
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
    "What was the test client called again?",
    "We saved the name at the start.",
  );
  finish();
  await require("./implementation.cjs")({ ...ctx, ask, topics });
};
