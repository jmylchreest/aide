const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const { tmpdir } = require("node:os");
const { join } = require("node:path");
const { load } = require("../src/plan.cjs");
const plan = load(join(__dirname, "../examples/loom-chat.yaml"));

test(
  "Loom chat uses the same project and team guidance in separate profiles",
  { skip: !process.env.AIDE_RELEASE },
  (t) => {
    const { setup, reviewMemory } = require("../../hello-aide/loom-chat.cjs");
    const { variables: v } = plan;
    const reviewer = () => {
      const home = fs.mkdtempSync(join(tmpdir(), "stage-loom-"));
      t.after(() => fs.rmSync(home, { recursive: true, force: true }));
      return setup(home, process.env.AIDE_RELEASE, v);
    };
    const maya = reviewer(),
      sam = reviewer();
    const rule = "Use a short checklist with the biggest risk first.";
    maya.aide("memory", "--layer=personal", "add", rule, "--category=learning");
    assert.equal(reviewMemory(maya.personal()).content, rule);
    assert.equal(sam.personal().length, 0);
    assert.equal(maya.run("bash", "-o", "pipefail", "-c", v.cli).trim(), rule);
    assert.equal(sam.run("bash", "-o", "pipefail", "-c", v.cli).trim(), "");
    maya.aide("decision", "--layer=personal", "set", "review-style", rule);
    assert.throws(
      () => reviewMemory(maya.personal()),
      /promoted to a decision/,
    );
  },
);

test("the CLI example reads personal memories", () => {
  const code = plan.slides.cli.components.find((c) => c.type === "code");
  assert(plan.variables.cli.startsWith("aide memory --layer=personal"));
  assert(plan.variables.cli.endsWith(code.text));
});
