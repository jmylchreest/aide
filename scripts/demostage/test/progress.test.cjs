const assert = require("node:assert/strict");
const test = require("node:test");
const { join } = require("node:path");
const { load, parse } = require("../src/plan.cjs");
const { reveal } = require("../src/slide.cjs");
const { paintRecap } = require("../src/tracks.cjs");

test("a chapter reveals its own answers without changing earlier slides", () => {
  const questions = {
    type: "questions",
    items: [
      { question: "Who?", answer: "Maya", after: "01-start" },
      { question: "Where?", answer: "Loom", after: "02-end" },
    ],
  };
  const first = new Set(["01-start"]);
  assert.deepEqual(
    reveal(questions, first).items.map((i) => i.answer),
    ["Maya", ""],
  );
  assert.deepEqual(
    reveal(questions, new Set()).items.map((i) => i.answer),
    ["", ""],
  );
  assert.equal(questions.items[1].answer, "Loom");
  const checks = {
    type: "checklist",
    items: [
      { text: "Start", after: "01-start" },
      { text: "End", after: "02-end" },
      { text: "Fixed", done: true },
    ],
  };
  assert.deepEqual(
    reveal(checks, first).items.map((i) => i.done),
    [true, false, true],
  );
  assert.equal(checks.items[0].done, undefined);
});

test("a recap needs a slide and each reveal needs a known chapter", () => {
  const plan = load(join(__dirname, "../examples/live-existing.yaml"));
  delete plan.base;
  const scene = plan.scenes.find((s) => s.recap);
  const slide = plan.slides[scene.recap.slide];
  const check = () => parse(JSON.stringify(plan));
  check();
  const questions = slide.components.find((p) => p.type === "questions");
  questions.items[0].after = "99-unknown";
  assert.throws(check, /Unknown reveal chapter/);
  questions.items[0].after = scene.chapter;
  slide.components.push({
    type: "checklist",
    items: [{ text: "Check", done: true, after: scene.chapter }],
  });
  assert.throws(check, /done or after/);
  slide.components.pop();
  scene.recap.slide = "missing";
  assert.throws(check, /known slide/);
});

test("new ticks draw in sequence within the recap duration", async () => {
  for (const seconds of [0.04, 2.5]) {
    const captured = [],
      nodes = Array.from({ length: 2 }, () => {
        const path = {
          style: {},
          removeAttribute() {
            this.style = {};
          },
        };
        return { querySelector: () => path };
      });
    const marks = {
      count: async () => nodes.length,
      evaluateAll: async (fn, p) => fn(nodes, p),
    };
    const frame = () =>
      nodes.map((n) => Number(n.querySelector().style.strokeDashoffset ?? 0));
    const panel = async (name, animate) => {
      await animate(
        {
          locator: (selector) => {
            assert.equal(selector, 'svg[data-after="02-check"]');
            return marks;
          },
        },
        frame,
      );
      return frame();
    };
    await paintRecap(
      { chapter: "02-check", recap: { seconds, slide: "progress" } },
      24,
      panel,
      async (images, ticks, swap) =>
        captured.push({ frame: images["pane-right"], ticks, swap }),
      "right",
    );
    assert.equal(
      captured.reduce((t, f) => t + f.ticks, 0),
      Math.round(seconds * 24),
    );
    assert.equal(captured[0].swap, "swap");
    assert.deepEqual(captured.at(-1).frame, [0, 0]);
    if (seconds > 1) {
      assert.deepEqual(captured[0].frame, [1, 1]);
      assert(captured.some(({ frame: [a, b] }) => a < 1 && a > 0 && b === 1));
      assert(captured.some(({ frame: [a, b] }) => a === 0 && b > 0 && b < 1));
    }
  }
});
