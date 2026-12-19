const test = require("node:test");
const assert = require("node:assert/strict");
const { parts, metadata } = require("../src/chapters.cjs");
const scenes = [
  { title: "A = B", start: 0, end: 300 },
  { title: "Next", start: 300, end: 480 },
  { title: "Final", start: 480, end: 510 },
];
test("keep whole chapters and stay strictly under the limit", () => {
  assert.deepEqual(parts(scenes, 480), [[scenes[0]], scenes.slice(1)]);
  assert.throws(() => parts(scenes, 180), /exceeds/);
});
test("each part starts at zero and escapes ffmetadata characters", () => {
  const s = metadata(scenes.slice(1));
  assert.match(s, /START=0\nEND=180000/);
  assert.match(s, /START=180000\nEND=210000/);
  assert(metadata(scenes).includes("A \\= B"));
});
