const test = require("node:test");
const assert = require("node:assert/strict");
const {
  pacedFrames,
  pauseTime,
  visibleWords,
  duration,
} = require("../src/pacing.cjs");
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
  assert.equal(pauseTime(steps[2]), 2);
  assert.equal(pauseTime(steps[2], { output: { wpm: 120 } }), 3);
  for (const bad of [{ pause: 0 }, { pause: -1 }, { pause: 1, read: "two" }]) {
    plan.scenes[0].steps = [bad];
    assert.throws(() => parse(JSON.stringify(plan)));
  }
  plan.pacing = { output: { wpm: 0 } };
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
  const frames = pacedFrames(
    shot,
    {
      prompt: { wpm: 180 },
      output: { wpm: 180, max: 7 },
      revealDelay: 2,
    },
    30,
  );
  assert.deepEqual(
    frames.map((f) => f.seconds),
    [5, 2, 3, 10, 2, 7],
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
    pacedFrames(shot, { prompt: { wpm: 180, min: 2 }, output: 3 }).map(
      (f) => f.seconds,
    ),
    [2, 1, 3, 3],
  );
  assert.equal(pacedFrames({ frames: [{ seconds: 14 }] }, {})[0].seconds, 14);
  assert.throws(
    () =>
      pacedFrames(
        { ...shot, reading: { ...shot.reading, submitted: 7 } },
        { prompt: 1 },
      ),
    /Invalid prompt/,
  );
});

test("fixed holds replace old values and off removes both holds and the reveal delay", () => {
  const shot = {
    reading: { start: 0, submitted: 1, words: 45 },
    frames: [{ seconds: 0.16 }, { seconds: 12, right: "screen" }],
  };
  for (const [prompt, output, want] of [
    [2, 4, [2, 4]],
    ["off", "off", [0, 0]],
    [1, "off", [1, 0]],
    ["off", 3, [0, 3]],
  ]) {
    assert.deepEqual(
      pacedFrames(shot, { prompt, output }).map((f) => f.seconds),
      want,
    );
  }
  assert.equal(
    pacedFrames(shot, { prompt: 2, output: "off", revealDelay: 2 }).length,
    2,
  );
  assert.equal(duration({ wpm: 200, max: 3 }, 100), 3);
  assert.equal(duration({ wpm: 200, min: 1 }, 2, 3), 1);
});
test("count changed text only in the latest visible panes", () => {
  const screens = {
    a: ["old line", "still here"],
    b: ["still here", "one new line"],
    c: ["nav", "seen"],
    d: ["nav", "two words"],
    e: ["same"],
  };
  const counts = [];
  assert.equal(
    visibleWords(
      { left: "a", right: "c", other: "e" },
      { left: "b", right: "d", other: "e" },
      (id) => {
        counts.push(id);
        return screens[id];
      },
    ),
    5,
  );
  assert(!counts.includes("e"));
});
test("turn settings override only the specified phase and reset on the next turn", async () => {
  const { playChapter } = require("../src/tracks.cjs");
  const shot = {
    view: "check",
    reading: { start: 0, submitted: 1, words: 5 },
    frames: [
      { left: "a", right: "b", seconds: 0.16 },
      { left: "c", seconds: 8 },
    ],
  };
  const take = {
    tracks: new Map([["01-check", [shot, shot, shot]]]),
    image: (id) => id,
  };
  const scene = {
    chapter: "01-check",
    layout: [["left", "right"]],
    turns: { 1: { prompt: "off" }, 2: { output: 3 } },
  };
  const rows = await playChapter({
    plan: { output: { fps: 24 }, capture: {} },
    scene,
    take,
    screen: { describe() {} },
    now: () => 0,
    cues: [],
    paint: () => {},
    pacing: { prompt: 1, output: 2 },
  });
  assert.deepEqual(
    rows.map((r) => [r.promptHold, r.outputHold]),
    [
      [0, 2],
      [1, 3],
      [1, 2],
    ],
  );
});
