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
    const { setup } = require("../../hello-aide/loom-chat.cjs");
    const { variables: v } = plan;
    const reviewer = () => {
      const home = fs.mkdtempSync(join(tmpdir(), "stage-loom-"));
      t.after(() => fs.rmSync(home, { recursive: true, force: true }));
      return setup(home, process.env.AIDE_RELEASE, v);
    };
    const maya = reviewer(),
      sam = reviewer();
    const rule = "Use a short checklist with the biggest risk first.";
    maya.aide("decision", "--layer=personal", "set", "review-style", rule);
    assert(maya.check().includes(rule));
    assert(!sam.check().includes(rule));
    assert.equal(sam.personal().length, 0);
    assert.equal(maya.personal()[0].content, rule);
    assert.equal(maya.run("bash", "-o", "pipefail", "-c", v.cli).trim(), rule);
  },
);

test("the shell example on the slide matches the recorded pipeline", () => {
  const code = plan.slides.cli.components.find((c) => c.type === "code");
  assert.equal(code.text.replace(/\\\n\s*/g, ""), plan.variables.cli);
});
