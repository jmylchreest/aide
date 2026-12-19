const test = require("node:test");
const assert = require("node:assert/strict");
const { assess } = require("../src/evidence.cjs");
const { reveal } = require("../src/slide.cjs");
const { parse, load } = require("../src/plan.cjs");

function fixture() {
  const slides = {
    s: {
      components: [
        {
          type: "questions",
          items: [
            {
              question: "Which client?",
              answer: "Original",
              after: "a",
              evidence: {
                retryLater: true,
                goal: "Identify the actual client",
              },
            },
          ],
        },
        {
          type: "checklist",
          items: [
            {
              text: "Test",
              after: "a",
              evidence: {
                retryLater: true,
                goal: "test passes",
                rightIncludes: "PASS: client",
              },
            },
          ],
        },
      ],
    },
  };
  const scenes = ["a", "b"].map((chapter) => ({
    chapter,
    recap: { slide: "s" },
  }));
  const take = {
    tracks: new Map([
      [
        "a",
        [
          {
            frames: [{ left: "prompt" }, { left: "unknown", right: "fail" }],
            reading: { submitted: 1 },
          },
        ],
      ],
      ["b", [{ frames: [{ left: "answer", right: "pass" }] }]],
    ]),
  };
  return { slides, scenes, take, director: { model: "demo" } };
}
const read = (id) => [
  {
    prompt: "please PASS: client",
    unknown: "please PASS: client",
    fail: "FAIL: client",
    answer: "The client is Kestrel. token=sk-secret",
    pass: "PASS: client",
  }[id],
];
test("wait for actual evidence, then reveal a changed answer and tick on the later recap", async () => {
  const plan = fixture();
  const report = await assess(plan, read, async (_, input) => {
    assert(!JSON.stringify(input).includes("Original"));
    assert(!JSON.stringify(input).includes("sk-secret"));
    return input.question
      ? { quote: "client is kestrel", answer: "Kestrel" }
      : { quote: "PASS: client" };
  });
  const [q, c] = plan.slides.s.components;
  assert.equal(reveal(q, new Set(["a"])).items[0].answer, "");
  assert.equal(reveal(q, new Set(["a", "b"])).items[0].answer, "Kestrel");
  assert.equal(reveal(c, new Set(["a"])).items[0].done, false);
  assert.equal(reveal(c, new Set(["a", "b"])).items[0].after, "b");
  assert.equal(report.filter((r) => r.status === "supported").length, 2);
  assert(!JSON.stringify(report).includes("sk-secret"));
});
test("missing evidence, invalid replies and provider errors leave panels open", async () => {
  for (const decide of [
    () => ({ quote: "invented line", answer: "yes" }),
    () => ({ quote: "client is kestrel", answer: "" }),
    () => {
      throw Error("offline");
    },
    () => null,
  ]) {
    const plan = fixture();
    await assess(plan, read, decide);
    const [q, c] = plan.slides.s.components;
    assert.equal(reveal(q, new Set(["a", "b"])).items[0].answer, "");
    assert(!reveal(c, new Set(["a", "b"])).items[0].done);
  }
});
test("evidence needs a director, a chapter and a recap for that slide", () => {
  const p = load(
    require("node:path").join(__dirname, "../examples/live-existing.yaml"),
  );
  delete p.base;
  p.slides.investigation.components.find(
    (p) => p.type === "questions",
  ).items[0].evidence = { goal: "observed" };
  parse(JSON.stringify(p));
  delete p.director;
  assert.throws(() => parse(JSON.stringify(p)), /Director/);
});
test("a topic anchor rejects a real quote about the wrong subject", async () => {
  const p = fixture();
  p.slides.s.components[0].items[0].evidence.anchor = "UTC";
  const report = await assess(p, read, () => ({
    quote: "client is Kestrel",
    answer: "UTC",
  }));
  assert(report.some((r) => r.status === "unanchored"));
});
test("one shorter answer is allowed only after a verified quote, with a source location", async () => {
  const p = fixture();
  const inputs = [];
  const report = await assess(p, read, (_, input) => {
    if (!input.question) return { quote: "" };
    inputs.push(input);
    return {
      quote: "client is Kestrel",
      answer: inputs.length === 1 ? "Kestrel ".repeat(18) : "Kestrel",
    };
  });
  assert.equal(inputs.length, 2);
  assert.match(inputs[1].instructions, /shorten/i);
  assert.deepEqual(report.find((r) => r.status === "supported").source, {
    turn: 1,
    pane: "left",
  });
});
test("a prompt alone cannot count as evidence and cannot satisfy the other pane", async () => {
  const p = fixture();
  p.scenes.pop();
  const report = await assess(p, read, () => {
    throw Error("should not call the model");
  });
  assert.deepEqual(
    report.map((r) => r.status),
    ["empty", "missing-result"],
  );
});
test("an offline replay-only capture never starts a producer", async () => {
  const { openTake } = require("../src/take.cjs");
  const p = load(
    require("node:path").join(__dirname, "../examples/memory-replay.yaml"),
  );
  await assert.rejects(openTake(p, { live: true }), /replay-only/);
});
test("a different chapter cannot satisfy a missed condition unless explicitly enabled", async () => {
  const p = fixture();
  for (const part of p.slides.s.components)
    delete part.items[0].evidence.retryLater;
  const report = await assess(p, read, (_, input) =>
    input.question
      ? { quote: "client is Kestrel", answer: "Kestrel" }
      : { quote: "PASS: client" },
  );
  assert.deepEqual(
    report.map((r) => r.chapter),
    ["a", "a"],
  );
});
test("the command provider receives a question without the scripted answer", async () => {
  const p = fixture();
  p.director = {
    provider: "command",
    timeoutMs: 3000,
    command: [
      process.execPath,
      "-e",
      `const text=require("node:fs").readFileSync(0,"utf8");if(text.includes("Original"))process.exit(1);
console.log(JSON.stringify(JSON.parse(text).question?{quote:"client is Kestrel",answer:"Kestrel"}:{quote:"PASS: client"}))`,
    ],
  };
  const report = await assess(p, read);
  assert.equal(report.filter((r) => r.status === "supported").length, 2);
});
