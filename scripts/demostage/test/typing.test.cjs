const test = require("node:test");
const assert = require("node:assert/strict");
const { browser } = require("../src/panes.cjs");
const { parse } = require("../src/plan.cjs");

test("text fields show one complete character per frame", async () => {
  let value = "old";
  const field = {
    evaluate: async () => true,
    fill: async (text) => {
      value = text;
    },
    pressSequentially: async (text) => {
      value += text;
    },
  };
  const page = { setDefaultTimeout() {}, locator: () => field };
  const pane = await browser({
    browser: { newPage: async () => page },
    project: __dirname,
  });
  const frames = [];
  const plan = parse(`version: 1
name: Typing
panes: {web: browser}
scenes:
  - title: Search
    layout: [[web]]
    steps:
      - {pane: web, fill: [input, "Café👋🏽"], typing: 0.12}
`);
  await pane.perform(plan.scenes[0].steps[0], (seconds) => {
    assert.equal(seconds, 0.12);
    frames.push(value);
  });
  assert.deepEqual(frames, ["C", "Ca", "Caf", "Café", "Café👋🏽"]);
  field.evaluate = async () => false;
  await pane.perform({ fill: ["input", "2026-12-18"] }, assert.fail);
  assert.equal(value, "2026-12-18");
});

test("automatic timing varies after rounding and stays repeatable", () => {
  const { keystrokes } = require("../src/typing.cjs");
  const line = "Can we try this again, please?";
  for (const fps of [12, 24, 30, 60]) {
    const keys = [...keystrokes(line, undefined, fps)];
    assert.deepEqual(keys, [...keystrokes(line, undefined, fps)]);
    const ticks = keys.map((k) => Math.round(k.seconds * fps));
    assert(ticks.every((t) => t >= 1));
    const letters = keys.filter((k) => /[a-z]/i.test(k.segment));
    assert(new Set(letters.map((k) => Math.round(k.seconds * fps))).size > 1);
    assert(keys.at(-1).seconds > Math.max(...letters.map((k) => k.seconds)));
    assert(keys.every((k) => k.seconds < 0.24));
  }
  assert([...keystrokes(line, 0.1)].every((k) => k.seconds === 0.1));
});

test("a static pane can reveal a known slide after a check", () => {
  const yaml = `version: 1
name: Show the answer
panes:
  notes: {type: static, slide: question}
slides:
  question: {components: [{type: text, text: 'Who?'}]}
  answer: {components: [{type: text, text: 'Maya'}]}
scenes:
  - title: Review
    layout: [[notes]]
    steps: [{pane: notes, show: answer}]
`;
  assert.doesNotThrow(() => parse(yaml));
  assert.throws(
    () => parse(yaml.replace("show: answer", "show: missing")),
    /Unknown slide/,
  );
  assert.throws(
    () => parse(yaml.replace("show: answer", "run: echo")),
    /Incompatible action/,
  );
});
