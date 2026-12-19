const assert = require("node:assert/strict");
const { execFileSync, spawnSync } = require("node:child_process");
const fs = require("node:fs");
const { join } = require("node:path");
const pkg = "aide/pkg/httputil";
// Overlay the same independent test on both revisions, outside the working tree.
function check(home, env, original) {
  const cwd = join(home, "aide", pkg);
  const probe = join(home, "ceiling_test.go");
  const overlay = join(home, "probe.json");
  fs.writeFileSync(
    probe,
    [
      "package httputil",
      'import ("testing"; "time")',
      "func TestDemoDelayBound(t *testing.T) {",
      " c := NewClient()",
      '  if d := c.backoffLimit(1); d != 100*time.Millisecond { t.Fatalf("first retry exceeded limit: %v", d) }',
      '  if d := c.backoffLimit(2); d != time.Second { t.Fatalf("second retry changed: %v", d) }',
      '  if d := NewClient(WithMaxDelay(time.Millisecond)).backoffLimit(1); d > time.Millisecond { t.Fatal("smaller configured limit ignored") }',
      "}",
    ].join("\n"),
  );
  fs.writeFileSync(
    overlay,
    JSON.stringify({
      Replace: {
        [join(cwd, "demo_ceiling_test.go")]: probe,
      },
    }),
  );
  try {
    const r = spawnSync(
      "go",
      [
        "test",
        "-count=1",
        "-overlay",
        overlay,
        "-run",
        "^TestDemoDelayBound$",
        ".",
      ],
      { cwd, env, encoding: "utf8", timeout: 120000 },
    );
    if (r.error) throw r.error;
    const output = r.stdout + r.stderr;
    console.log(
      original ? "Baseline probe:" : "Fixed probe:",
      output.trim().slice(-380),
    );
    if (original) {
      assert.notEqual(
        r.status,
        0,
        "This checkout already caps the first retry. Choose a pre-fix revision in demos/existing-project/config.json.",
      );
      assert.equal(r.status, 1);
      assert.match(output, /first retry exceeded limit/);
    } else assert.equal(r.status, 0, output.slice(-500));
  } finally {
    fs.unlinkSync(overlay);
    fs.unlinkSync(probe);
  }
}

function checks(ctx) {
  const {
    home,
    env,
    project,
    terminal,
    source: { revision },
  } = ctx;
  const go = () =>
    execFileSync("go", ["test", "-count=1", "."], {
      cwd: join(project, pkg),
      env,
      encoding: "utf8",
      timeout: 120000,
    });
  assert.equal(terminal("git rev-parse HEAD"), revision);
  check(home, env, true);
  const released = execFileSync(
    "git",
    ["show", revision + ":" + pkg + "/retry.go"],
    { cwd: project, env },
  );
  const unchanged = () =>
    fs.readFileSync(join(project, pkg, "retry.go")).equals(released);
  const verified = () => {
    try {
      go();
      check(home, env, false);
      return !unchanged();
    } catch (e) {
      console.log("Check failed:", e.message.slice(0, 240));
      return false;
    }
  };

  const hasMap = () =>
    /"kind"/.test(terminal("aide survey list --json --limit=2"));
  const saved = async (initial) => {
    const previous = new Set(initial.decisions.map((d) => d.topic));
    return (await ctx.writeLog()).decisions.some(
      (d) =>
        !previous.has(d.topic) &&
        /retry|retries|backoff/i.test(d.decision + " " + d.topic),
    );
  };
  function checkTeam(initial) {
    assert(
      initial.decisions.some((d) => d.topic === "cross-platform-compatibility"),
      "Team decisions missing",
    );
  }
  return { go, unchanged, verified, hasMap, saved, checkTeam };
}
module.exports = { checks, pkg };
