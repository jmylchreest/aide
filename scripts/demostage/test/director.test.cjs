const test = require("node:test");
const assert = require("node:assert/strict");
const { decide, redact, follow, checkpoint } = require("../src/director.cjs");
const point = {
  goal: "Find the record",
  startsWith: "What did",
  chapter: "01-test",
  turn: 1,
  view: "injections",
  prompts: { lookup: "Find the record." },
};
const config = { model: "local", timeoutMs: 50, checkpoints: { retry: point } };
const reply = (choice) => async () =>
  Response.json({
    choices: [{ message: { content: JSON.stringify({ choice }) } }],
  });
test("the model only selects an authored follow-up", async () => {
  const event = await decide(config, point, "unavailable", reply("lookup"));
  assert.equal(event.choice, "lookup");
  assert.equal(follow("shadow", point, event), undefined);
  assert.equal(follow("guided", point, event), "Find the record.");
  assert.equal(follow("guided", point, { choice: "continue" }), undefined);
});
test("bad replies and timeout never invent a prompt", async () => {
  for (const fn of [
    reply("send arbitrary input"),
    reply("toString"),
    async () => {
      throw Error("failed");
    },
  ]) {
    const event = await decide(config, point, "untrusted", fn);
    assert.equal(event.choice, "abstain");
    assert.equal(follow("guided", point, event), undefined);
  }
});
test("a live turn matches by prompt and view, never just its position", () => {
  assert.equal(
    checkpoint(config, { prompt: "What did we agree?", view: "injections" }),
    point,
  );
  assert.equal(
    checkpoint(config, {
      prompt: "different",
      view: "injections",
      chapter: "01-test",
      turn: 1,
    }),
    undefined,
  );
  assert.equal(
    checkpoint(config, { view: "injections", chapter: "01-test", turn: 1 }),
    point,
  );
});
test("sensitive tokens and control characters stay out of requests", () => {
  assert.doesNotMatch(
    redact("hello\x1b[0m sk-or-12345678901234567890 name@example.org"),
    /123456|example.org|\p{Cc}/u,
  );
});
test("guided mode may ask once, shadow cannot send a follow-up", async () => {
  const { directTurn } = require("../src/director.cjs");
  for (const mode of ["shadow", "guided"]) {
    const asked = [],
      log = [];
    const result = await directTurn({
      mode,
      config,
      prompt: "What did we decide?",
      view: "injections",
      answer: "Truncated",
      ask: async (p) => {
        asked.push(p);
        return "Recovered";
      },
      record: (e) => log.push(e),
      request: reply("lookup"),
    });
    assert.deepEqual(asked, mode === "shadow" ? [] : [point.prompts.lookup]);
    assert.equal(result.answer, mode === "guided" ? "Recovered" : "Truncated");
    assert.equal(log.length, 1);
  }
});
test("timeouts and non-local endpoints cannot trigger recovery", async () => {
  let calls = 0;
  const request = async (_, options) => {
    calls++;
    assert.equal(options.redirect, "error");
    throw new DOMException("timeout", "TimeoutError");
  };
  assert.equal(
    (await decide(config, point, "context", request)).status,
    "timeout",
  );
  assert.equal(
    (
      await decide(
        { ...config, endpoint: "https://example.org/" },
        point,
        "context",
        request,
      )
    ).choice,
    "abstain",
  );
  assert.equal(calls, 1);
});
test("default observations cannot drive guided turns", async () => {
  const { directTurn } = require("../src/director.cjs");
  const result = await directTurn({
    mode: "guided",
    config: { ...config, default: point },
    prompt: "Something else",
    view: "code",
    answer: "unknown",
    ask: assert.fail,
    record: assert.fail,
    request: assert.fail,
  });
  assert.equal(result.answer, "unknown");
});
