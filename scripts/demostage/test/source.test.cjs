const test = require("node:test");
const assert = require("node:assert/strict");
const { execFileSync } = require("node:child_process");
const fs = require("node:fs");
const { join } = require("node:path");
const { tmpdir } = require("node:os");
const { prepare } = require("../src/source.cjs");

test("optional checkout selects a release, a branch tip or an exact commit from local Git", (t) => {
  if (
    require("node:child_process").spawnSync("git", ["--version"]).error
      ?.code === "ENOENT"
  )
    return t.skip("Git unavailable");
  const root = fs.mkdtempSync(join(tmpdir(), "demo-source-"));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  const env = {
    HOME: root,
    PATH: process.env.PATH,
    GIT_CONFIG_NOSYSTEM: "1",
    GIT_AUTHOR_NAME: "Test",
    GIT_AUTHOR_EMAIL: "test@example.invalid",
    GIT_COMMITTER_NAME: "Test",
    GIT_COMMITTER_EMAIL: "test@example.invalid",
  };
  const git = (...args) =>
    execFileSync("git", args, { cwd: root, env, encoding: "utf8" }).trim();
  git("init", "-q", "-b", "main");
  git("commit", "--allow-empty", "-qm", "Initial");
  const commit = git("rev-parse", "HEAD");
  git("tag", "-a", "v1.0.0", "-m", "Release");
  git("commit", "--allow-empty", "-qm", "Updated");
  const tip = git("rev-parse", "HEAD");
  const checkout = (options) => {
    const home = fs.mkdtempSync(join(root, "demo-"));
    const source = prepare(home, env, { repository: root, ...options }, root);
    const mirror = join(home, "team/project.git");
    assert.equal(git("-C", mirror, "rev-parse", "HEAD"), source.revision);
    return source.revision;
  };
  assert.equal(checkout({ ref: "v1.0.0", commit }), commit);
  assert.equal(checkout({ ref: commit }), commit);
  assert.equal(checkout({ ref: "main" }), tip);
  assert.throws(() => checkout({ ref: "main", commit }), /configured commit/);
  assert.throws(() => checkout({ ref: "--all" }), /Invalid Git ref/);
});
