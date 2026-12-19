const test = require("node:test");
const assert = require("node:assert/strict");
const { join } = require("node:path");
const { load, validate } = require("./plan.cjs");
const plan = load(join(__dirname, "../demos/project-tour"));
function scene(changes) {
  validate({ ...plan, scenes: [{ ...plan.scenes[0], ...changes }] });
}
test("sample uses one, two and four panes", () => {
  assert.deepEqual(
    plan.scenes.map((scene) => scene.layout.flat().length),
    [1, 2, 4],
  );
});
test("a scene can combine unequal rows", () => {
  scene({ layout: [["shell"], ["folders", "types"]] });
});
test("reject invalid layouts and transitions before launching tools", () => {
  assert.throws(() => scene({ layout: [["shell", "shell"]] }), /Repeated/);
  assert.throws(() => scene({ layout: [["unknown"]] }), /unknown/);
  assert.throws(() => scene({ transition: "spin" }), /transition/);
});
test("actions must target a visible compatible pane or a named check", () => {
  for (const invalid of [
    { pane: "folders", click: "h1" },
    { pane: "shell", goto: "index.html" },
    { pane: "shell", run: "pwd", key: "x" },
    { check: "missing" },
    { pane: "shell", script: "exit" },
  ])
    assert.throws(() => scene({ steps: [invalid] }));
});
test("browser actions validate selectors and timing", () => {
  const browser = (step) =>
    scene({ layout: [["folders"]], steps: [{ pane: "folders", ...step }] });
  browser({ fill: ["input", "abc"], transition: "slide" });
  assert.throws(
    () => browser({ click: "button", transition: "spin" }),
    /transition/,
  );
  assert.throws(() => browser({ fill: "input" }), /selector/);
  assert.throws(() => browser({ scroll: 400, seconds: -1 }), /duration/);
});
