const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const { join } = require("node:path");
const { tmpdir } = require("node:os");
const { load, parse, interpolate } = require("../src/plan.cjs");
const { workspace } = require("../src/workspace.cjs");
const { runStep } = require("../src/actions.cjs");

const examples = join(__dirname, "../examples");
for (const file of fs
  .readdirSync(examples)
  .filter((name) => name.endsWith(".yaml"))) {
  test(file + " validates without executing commands", () =>
    assert.ok(load(join(examples, file)).scenes.length),
  );
}
test("editor schema matches the runtime schema", () => {
  assert.deepEqual(
    require("../demo.schema.json"),
    require("../src/schema.cjs"),
  );
});
test("Git-free workspace can start with an empty PATH", (t) => {
  const home = fs.mkdtempSync(join(tmpdir(), "demostage-"));
  t.after(() => fs.rmSync(home, { recursive: true, force: true }));
  const plan = load(join(examples, "workshop.yaml"));
  const run = workspace(plan, { home, env: { PATH: "" } });
  assert.deepEqual(fs.readdirSync(run.project), ["order.html"]);
  assert.equal(run.source, undefined);
});
test("configuration rejects errors before opening panes", () => {
  const plan = load(join(examples, "workshop.yaml"));
  delete plan.base;
  for (const change of [
    (p) => (p.scenes[0].layout = [["display", "display"]]),
    (p) => (p.scenes[0].steps[0].show = "typo"),
    (p) => (p.scenes[0].steps = [{ pane: "display", run: "pwd" }]),
    (p) =>
      (p.scenes[0].steps = [{ pane: "display", show: "intro", scroll: 10 }]),
    (p) => (p.slides.intro.components[0].box.width = 101),
    (p) =>
      (p.scenes[1].steps[0].parallel[1] = { pane: "desk", click: "button" }),
    (p) => (p.output.width = 641),
    (p) => (p.files["../unsafe"] = "bad"),
  ]) {
    const invalid = structuredClone(plan);
    change(invalid);
    assert.throws(() => parse(JSON.stringify(invalid)));
  }
});
test("capture flows from terminal to a browser action, preserving literal dollars", async () => {
  const vars = Object.create(null);
  const calls = [];
  const ctx = {
    vars,
    panes: {
      cli: { text: () => "result: $10" },
      web: { perform: (action) => calls.push(action.fill) },
    },
  };
  await runStep(
    { pane: "cli", capture: { pattern: "result: (.*)", as: "amount" } },
    ctx,
  );
  await runStep({ pane: "web", fill: ["input", "{{amount}}"] }, ctx);
  await runStep(
    {
      pane: "web",
      when: { variable: "amount", equals: "$0" },
      fill: ["input", "zero"],
    },
    ctx,
  );
  assert.deepEqual(calls, [["input", "$10"]]);
  assert.throws(() => interpolate("{{unknown}}", vars), /Unknown variable/);
  await assert.rejects(
    runStep({ pane: "cli", expect: "not present" }, ctx),
    /Missing expected/,
  );
});
test("parallel actions start together and join before rendering", async () => {
  const order = [];
  let resume;
  const wait = new Promise((resolve) => {
    resume = resolve;
  });
  const panes = {
    a: {
      async perform() {
        order.push(1);
        await wait;
        order.push(3);
      },
    },
    b: {
      perform() {
        order.push(2);
        resume();
      },
    },
  };
  await runStep(
    {
      parallel: [
        { pane: "a", click: "input" },
        { pane: "b", click: "input" },
      ],
    },
    { panes, vars: {} },
  );
  assert.deepEqual(order, [1, 2, 3]);
});
