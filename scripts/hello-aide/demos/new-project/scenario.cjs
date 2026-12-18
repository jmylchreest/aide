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
    "We’re using Rust and GitHub Actions. Can we start with both of our usual blueprints?",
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
    "Just the design for now. For Kestrel, can GET /hello?name=Sam call a local mock ten times in a row? I’d like one report, even if some calls fail.",
    "It’s much easier to debug if the same calls fail each time.",
  );
  await ask(
    "decisions",
    "Let’s get a 503 with busy on the fourth call and make the eighth take a second. We’ve decided on a 250 ms timeout and no retries so both failures show up in the report.",
    "One call gets a busy response. Another takes too long.",
  );
  await ask(
    "decisions",
    "Kestrel reads a JSON attempts list. Number each attempt from 1, include ms, status and content. Think “200 OK” with “Hello, Sam!”, “503 Service Unavailable” with “busy”, or “timeout” with null. Default to world.",
    "We want to see what happened on all ten calls.",
  );
  await ask(
    "decisions",
    "Basic auth is fine for this. One user:password in users.txt, a 401 if it’s wrong. Pick free local ports. Print just the full /hello URL on the first line. What should we test?",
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
  // The policy and its reason can come through without the client name.
  if (!clientAlreadyNamed(result, recalled))
    await ask(
      "memories",
      "What was the test client called again?",
      "The name was a memory. The retry rule was a decision.",
    );
  finish();
  await require("./implementation.cjs")({ ...ctx, ask, topics });
};

function clientAlreadyNamed(result, recalled) {
  return (
    result.handled === "client-name" &&
    recalled &&
    !result.followed &&
    /\bKestrel\b/i.test(result.answer)
  );
}
module.exports.clientAlreadyNamed = clientAlreadyNamed;
