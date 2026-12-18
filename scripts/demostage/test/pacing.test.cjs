const test = require("node:test");
const assert = require("node:assert/strict");
const { pacedFrames, pauseTime } = require("../src/pacing.cjs");
const { parse } = require("../src/plan.cjs");

test("pause and read are standalone steps", () => {
  const plan = {
    version: 1,
    name: "Timing",
    panes: { shell: "terminal" },
    scenes: [
      {
        title: "One",
        layout: [["shell"]],
        steps: [
          { pane: "shell", run: "echo ready" },
          { pause: 2 },
          { read: "One two three four five six" },
        ],
      },
    ],
  };
  const steps = parse(JSON.stringify(plan)).scenes[0].steps;
  assert.equal(pauseTime(steps[1]), 2);
  assert.equal(pauseTime(steps[2]), 2.75);
  assert.equal(pauseTime(steps[2], { wordsPerMinute: 120, settle: 1 }), 4);
  for (const bad of [{ pause: 0 }, { pause: -1 }, { pause: 1, read: "two" }]) {
    plan.scenes[0].steps = [bad];
    assert.throws(() => parse(JSON.stringify(plan)));
  }
  plan.pacing = { wordsPerMinute: 0 };
  plan.scenes[0].steps = steps;
  assert.throws(() => parse(JSON.stringify(plan)));
});
test("typing counts towards reading but model latency does not", () => {
  const shot = {
    reading: { start: 1, submitted: 3, words: 15, answer: 4 },
    frames: [
      { left: "intro", seconds: 5 },
      { left: "typing", seconds: 2 },
      { left: "ready", seconds: 0.16 },
      { left: "working", seconds: 10 },
      { left: "answer", right: "report", seconds: 6 },
    ],
  };
  assert.equal(pacedFrames(shot), shot.frames);
  const frames = pacedFrames(shot, {
    wordsPerMinute: 180,
    settle: 1,
    outputWords: 30,
    revealDelay: 2,
  });
  assert.deepEqual(
    frames.map((f) => f.seconds),
    [5, 2, 4, 10, 2, 9],
  );
  assert.deepEqual(frames[4], { left: "answer", seconds: 2 });
  assert.equal(frames[5].right, "report");
  assert.equal(shot.frames[2].seconds, 0.16);
});
test("scrolling the same answer does not earn a new reading delay for each frame", () => {
  const shot = {
    reading: { start: 0, submitted: 1, words: 1, answer: 1 },
    frames: [{ seconds: 0.16 }, { seconds: 6 }, { seconds: 3 }, { seconds: 3 }],
  };
  assert.deepEqual(
    pacedFrames(shot, { minimum: 2 }).map((f) => f.seconds),
    [2, 6, 3, 3],
  );
  assert.equal(pacedFrames({ frames: [{ seconds: 14 }] }, {})[0].seconds, 14);
  assert.throws(
    () =>
      pacedFrames({ ...shot, reading: { ...shot.reading, submitted: 7 } }, {}),
    /Invalid prompt/,
  );
});
