const test = require("node:test");
const assert = require("node:assert/strict");
const { execFileSync } = require("node:child_process");
const fs = require("node:fs");
const { join } = require("node:path");
const { tmpdir } = require("node:os");
const { load } = require("../src/plan.cjs");
for (const demo of ["swarm-check", "loom"]) {
  test(
    demo + " exercises the installed CLI in disposable profiles",
    { skip: !process.env.AIDE_RELEASE },
    (t) => {
      const home = fs.mkdtempSync(join(tmpdir(), "stage-check-"));
      t.after(() => fs.rmSync(home, { recursive: true, force: true }));
      const cwd = join(home, "project");
      fs.mkdirSync(cwd);
      const plan = load(join(__dirname, "../examples", demo + ".yaml"));
      for (const [name, contents] of Object.entries(plan.files))
        fs.writeFileSync(join(cwd, name), contents);
      for (const name of ["reader", "writer"]) fs.mkdirSync(join(home, name));
      const output = execFileSync("bash", ["check.sh"], {
        cwd,
        timeout: 60000,
        encoding: "utf8",
        env: {
          HOME: home,
          TMPDIR: home,
          PATH: process.env.AIDE_RELEASE + ":" + process.env.PATH,
          GIT_CONFIG_NOSYSTEM: "1",
        },
      });
      assert.match(output, /Verification passed/);
    },
  );
}
