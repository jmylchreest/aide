const assert = require("node:assert/strict");
const { execFileSync } = require("node:child_process");
module.exports = {
  revision({ project, env, source }) {
    assert.equal(
      execFileSync("git", ["rev-parse", "HEAD"], {
        cwd: project,
        env,
        encoding: "utf8",
      }).trim(),
      source.revision,
    );
  },
  async summary({ panes }) {
    assert.match(
      await panes.folders.page.locator("span").innerText(),
      /^\d+ tracked files$/,
    );
  },
  history({ panes, source }) {
    assert.ok(
      panes.history.text().includes(source.revision.slice(0, 7)),
      "Missing selected revision",
    );
  },
};
