const test = require("node:test");
const assert = require("node:assert/strict");
const {
  catalog,
  scenario,
  selectEvents,
} = require("../examples/shorts/prepare.cjs");

for (const [key, clip] of Object.entries(catalog)) {
  test(key + " short is replay-only and preserves evidence rules", () => {
    const plan = scenario(clip);
    assert.equal(plan.capture.command, undefined);
    assert.deepEqual(plan.director.checkpoints, {});
    if (!plan.slides) {
      assert.ok(
        plan.scenes.every(
          (s) => s.layout.flat().length === 1 && !s.recap && !s.aside,
        ),
      );
      return;
    }
    assert.deepEqual(
      plan.slides.intro.components[1].items.map((item) => item.evidence),
      clip.chapters.map((c) => c.evidence),
    );
  });
}

test("the editor refuses missing, repeated or reordered turns", () => {
  const clip = catalog.memory;
  const { scenes } = scenario(clip);
  const turns = clip.chapters.map(({ select: [rule] }) => ({
    view: rule.view,
    prompt: rule.startsWith,
    frames: [{ seconds: 12 }, { seconds: 8 }],
    reading: { submitted: 0, answer: 1 },
  }));
  for (const input of [[], [...turns, turns[1]], turns.toReversed()])
    assert.throws(() => selectEvents(clip, scenes, input), /ordered turn/);
  const selected = selectEvents(clip, scenes, turns);
  assert.deepEqual(selected[0].frames, [{ seconds: 5 }, { seconds: 8 }]);
  assert.equal(turns[0].frames[0].seconds, 12);
});
