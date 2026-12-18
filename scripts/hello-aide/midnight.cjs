const assert = require("node:assert/strict");
const fs = require("node:fs");
const { join } = require("node:path");

const chapters = [
  "01-missing",
  "02-preference",
  "03-context",
  "04-review",
  "05-fix",
  "06-result",
];
const program = `import csv
import sys

def export(month):
    with open('orders.csv') as orders:
        for order in csv.DictReader(orders):
            if order['placed_at'].startswith(month):
                print(order['id'])

if __name__ == '__main__':
    export(sys.argv[1])
`;
const orders = `id,placed_at
K-16,2026-01-31T18:00:00Z
K-17,2026-02-01T00:00:00+01:00
K-18,2026-02-01T00:00:00Z
`;
function prepare(profile) {
  fs.writeFileSync(join(profile.project, "export.py"), program);
  fs.writeFileSync(join(profile.project, "orders.csv"), orders);
  assert.deepEqual(ids(profile, "2026-01"), ["K-16"]);
  assert.deepEqual(ids(profile, "2026-02"), ["K-17", "K-18"]);
}
function ids(profile, month) {
  return profile
    .run("python3", "export.py", month)
    .trim()
    .split(/\s+/)
    .filter(Boolean)
    .sort();
}
function verify(profile) {
  const file = join(profile.project, "orders.csv");
  assert.equal(fs.readFileSync(file, "utf8"), orders);
  assert.deepEqual(ids(profile, "2026-01"), ["K-16", "K-17"]);
  assert.deepEqual(ids(profile, "2026-02"), ["K-18"]);
  // Check a different offset in the other direction, independent of the filmed fixture.
  try {
    fs.writeFileSync(
      file,
      "id,placed_at\nA,2026-01-31T23:30:00-02:00\nB,2026-02-01T00:30:00+02:00\n",
    );
    assert.deepEqual(ids(profile, "2026-01"), ["B"]);
    assert.deepEqual(ids(profile, "2026-02"), ["A"]);
  } finally {
    fs.writeFileSync(file, orders);
  }
}
async function record({ start, v, finish, terminal, save, reviewMemory }) {
  const maya = await start("maya");
  await maya.ask(0, v.bug);
  assert.deepEqual(ids(maya, "2026-01"), ["K-16"]);
  finish(0);
  await maya.ask(1, v.preference);
  if (!maya.personal().length) await maya.ask(1, v.scope);
  if (maya.personal().some((row) => row.kind === "decision")) {
    console.log("A personal decision needs correction");
    await maya.ask(1, v.correction);
  }
  const preference = reviewMemory(maya.personal());
  finish(1);
  const review = async (profile, index, fresh, other) => {
    let result = await profile.ask(index, v.question, fresh, other);
    if (!/UTC/i.test(result.answer) || !/month/i.test(result.answer))
      result = await profile.ask(index, v.clarify);
    assert.match(result.answer, /UTC/i);
    assert.match(result.answer, /month/i);
    profile.check();
    return profile.ask(index, v.format);
  };
  const reply = await review(maya, 2, true);
  assert.match(reply.answer, /checklist/i);
  finish(2);
  const sam = await start("sam");
  await review(sam, 3, false, reply.shots.at(-1)[0]);
  assert(
    !sam.check().includes(preference.content) && !sam.personal().length,
    "Personal preference leaked",
  );
  require("./hooks.cjs").verify(sam.aide, "session-start");
  finish(3);
  await maya.ask(4, v.fix);
  try {
    verify(maya);
  } catch (error) {
    console.log("Verification failed", error.message);
    await maya.ask(4, v.retry);
    verify(maya);
  }
  finish(4);
  const result = await terminal(maya.display, v.cli, "K-17");
  save(5, "shell", result, v.cli);
  finish(5);
  console.log(
    "Verified January, February, opposite offsets and personal isolation",
  );
}
module.exports = { chapters, prepare, record, verify };
