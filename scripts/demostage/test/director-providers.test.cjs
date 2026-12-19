const test = require("node:test");
const assert = require("node:assert/strict");
const { decide } = require("../src/director.cjs");
const { parse } = require("../src/plan.cjs");
const { readFileSync } = require("node:fs");
const { join } = require("node:path");
const point = {
  chapter: "01-start",
  turn: 1,
  view: "terminal",
  startsWith: "Why",
  goal: "Get the reason",
  prompts: { lookup: "Check our notes." },
};
const config = {
  model: "demo-fast",
  timeoutMs: 3000,
  checkpoints: { retry: point },
};
const command = (script) => ({
  ...config,
  provider: "command",
  command: [process.execPath, "-e", script],
});
test("a command reads the redacted evidence and model from stdin without shell expansion", async () => {
  const result = await decide(
    command(`
 const value=JSON.parse(require("node:fs").readFileSync(0,"utf8"));
 require("node:assert")(value.model==="demo-fast"&&value.terminal.includes("[redacted]")&&!value.terminal.includes("sensitive")&&value.choices.includes("lookup")&&value.recovery.lookup==="Check our notes.");
 console.log(JSON.stringify({choice:"lookup"}));
 `),
    point,
    "token=sensitive. Can't find this record.",
  );
  assert.equal(result.choice, "lookup");
});
test("command failures cannot supply text to the recording", async () => {
  for (const script of [
    'console.log("more output")',
    'console.log(JSON.stringify({choice:"lookup",prompt:"unauthorised"}))',
    "process.exit(1)",
    'console.log("x".repeat(18000))',
  ]) {
    const result = await decide(command(script), point, "missing");
    assert.equal(result.choice, "abstain");
  }
  assert.equal(
    (
      await decide(
        { ...command("setInterval(()=>{},1000)"), timeoutMs: 80 },
        point,
        "missing",
      )
    ).status,
    "timeout",
  );
});
test("explicit OpenAI-compatible connections support chat and responses", async (t) => {
  process.env.DEMOSTAGE_TEST_TOKEN = "test-only";
  t.after(() => delete process.env.DEMOSTAGE_TEST_TOKEN);
  for (const api of ["chat", "responses"]) {
    let sent;
    const result = await decide(
      {
        ...config,
        provider: "openai",
        endpoint: "https://example.org/custom/path",
        apiKeyEnv: "DEMOSTAGE_TEST_TOKEN",
        api,
      },
      point,
      "No policy",
      (url, options) => {
        sent = { url: String(url), ...options, body: JSON.parse(options.body) };
        const text = JSON.stringify({ choice: "lookup" });
        return Response.json(
          api === "chat"
            ? { choices: [{ message: { content: text } }] }
            : {
                status: "completed",
                output: [
                  { type: "reasoning" },
                  { type: "message", content: [{ type: "output_text", text }] },
                ],
              },
        );
      },
    );
    assert.equal(result.choice, "lookup");
    assert.equal(sent.url, "https://example.org/custom/path");
    assert.equal(sent.headers.Authorization, "Bearer test-only");
    assert.equal(sent.redirect, "error");
    assert.equal(sent.body.model, config.model);
    assert(!JSON.stringify(sent.body).includes("test-only"));
    const format =
      api === "chat"
        ? sent.body.response_format.json_schema
        : sent.body.text.format;
    assert.deepEqual(format.schema.properties.choice.enum, [
      "continue",
      "lookup",
      "abstain",
    ]);
  }
});
test("reject accidental remote connections or missing credentials before sending text", async () => {
  let called = false;
  for (const options of [
    { endpoint: "http://example.org/" },
    { endpoint: "https://user@example.org/" },
    { endpoint: "https://example.org/?key=bad" },
    { endpoint: "https://example.org/", apiKeyEnv: "UNSET_DEMOSTAGE_KEY" },
  ]) {
    const result = await decide(
      { ...config, provider: "openai", ...options },
      point,
      "text",
      () => {
        called = true;
      },
    );
    assert.equal(result.choice, "abstain");
  }
  assert.equal(called, false);
});
test("director schema separates CLI, local and remote configuration", () => {
  const base = parse(
    readFileSync(join(__dirname, "../examples/live-new.yaml"), "utf8"),
  );
  function check(director) {
    return parse(JSON.stringify({ ...base, director }));
  }
  for (const valid of [
    config,
    command("process.exit(0)"),
    { ...config, provider: "codex" },
    {
      ...config,
      provider: "openai",
      endpoint: "https://example.org/v1/responses",
      api: "responses",
    },
  ]) {
    assert.ok(check(valid));
  }
  for (const invalid of [
    { ...config, provider: "command", command: "bash" },
    { ...config, provider: "codex", endpoint: "https://example.org/" },
    { ...config, endpoint: "https://example.org/" },
    {
      ...config,
      provider: "openai",
      endpoint: "https://example.org/",
      apiKey: "secret",
    },
  ])
    assert.throws(() => check(invalid));
});

test("the standalone CLI evaluates one checkpoint without a producer", (t) => {
  const fs = require("node:fs");
  const dir = fs.mkdtempSync(
    join(require("node:os").tmpdir(), "stage-director-"),
  );
  t.after(() => fs.rmSync(dir, { recursive: true, force: true }));
  const file = join(dir, "demo.yaml");
  const plan = parse(
    readFileSync(join(__dirname, "../examples/live-new.yaml"), "utf8"),
  );
  plan.director = command(
    'const data=JSON.parse(require("fs").readFileSync(0)); console.log(JSON.stringify({choice:data.terminal==="missing"&&data.model==="chosen"?"lookup":"abstain"}))',
  );
  fs.writeFileSync(file, JSON.stringify(plan));
  const result = JSON.parse(
    require("node:child_process").execFileSync(
      process.execPath,
      [
        join(__dirname, "../src/decide.cjs"),
        file,
        "retry",
        "--model",
        "chosen",
      ],
      { input: "missing", encoding: "utf8" },
    ),
  );
  assert.equal(result.proposed, point.prompts.lookup);
  assert.equal(result.model, "chosen");
});
