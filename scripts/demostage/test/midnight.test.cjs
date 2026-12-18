const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const { execFileSync } = require("node:child_process");
const { tmpdir } = require("node:os");
const { join } = require("node:path");
const { prepare, verify } = require("../../hello-aide/midnight.cjs");

test("the monthly export checks both UTC boundaries and restores the sample orders", (t) => {
  const project = fs.mkdtempSync(join(tmpdir(), "midnight-"));
  t.after(() => fs.rmSync(project, { recursive: true, force: true }));
  const profile = {
    project,
    run: (file, ...args) =>
      execFileSync(file, args, { cwd: project, encoding: "utf8" }),
  };
  prepare(profile);
  const orders = () => fs.readFileSync(join(project, "orders.csv"), "utf8");
  const original = orders();
  assert.throws(() => verify(profile), assert.AssertionError);
  const file = join(project, "export.py");
  const fixed =
    "from datetime import datetime, timezone\n" +
    fs
      .readFileSync(file, "utf8")
      .replace(
        "order['placed_at'].startswith(month)",
        "datetime.fromisoformat(order['placed_at'].replace('Z','+00:00')).astimezone(timezone.utc).strftime('%Y-%m') == month",
      );
  fs.writeFileSync(file, fixed);
  verify(profile);
  assert.equal(orders(), original);
});
