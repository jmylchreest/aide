// Optional, after reviewing the worker code. This runs the fixture's tests locally.
const fs = require("node:fs");
const path = require("node:path");
const assert = require("node:assert/strict");
const { setTimeout: delay } = require("node:timers/promises");
const display = require("./display.cjs");
const children = [];

async function captureProof() {
  const root = process.argv[2];
  assert(
    /^\/var\/tmp\/aide-demo-[a-zA-Z0-9]+$/.test(root),
    "Expected a temporary demo home",
  );
  const output = path.join(process.env.OUT, "04-natural", "proof.png");
  const { remote, capture } = await display(
    fs.mkdtempSync(path.join(root, "screen-")),
    { PATH: process.env.PATH, AIDE_WIDE_TERMINAL: "1" },
    children,
    undefined,
    path.join(root, "orders"),
  );
  for (const command of [
    "git branch --show-current",
    "git log --graph --oneline --color=always main..HEAD",
    "python3 -B -m unittest",
  ]) {
    remote("send-text", command);
    remote("send-key", "enter");
    await delay(700);
    for (let i = 0; i < 40 && !remote("get-text").trim().endsWith("$"); i++)
      await delay(250);
    assert(
      remote("get-text").trim().endsWith("$"),
      "Terminal did not return to prompt",
    );
  }
  const text = remote("get-text").trim();
  console.log(text);
  assert(
    text.includes("feature/daily-report") &&
      /Ran [1-9]\d* tests?/.test(text) &&
      /^OK$/m.test(text),
    "Verify the feature branch and combined tests",
  );
  fs.writeFileSync(
    output,
    Buffer.from(capture({ width: 1870, height: 914 }), "base64"),
  );
}
captureProof().finally(() => Promise.allSettled(children.map((f) => f())));
