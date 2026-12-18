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
