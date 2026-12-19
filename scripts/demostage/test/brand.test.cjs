const { test } = require("node:test");
const assert = require("node:assert/strict");
const { readFileSync } = require("node:fs");
const { join } = require("node:path");
const { preset, presetPath } = require("../src/brand.cjs");
const { parse } = require("../src/plan.cjs");

test("a scenario can only select installed brand names", () => {
  for (const name of [
    "../src/run",
    "/tmp/script",
    "a/b",
    "file.cjs",
    "..\\run",
  ])
    assert.throws(() => presetPath(name), /Invalid branding/);
  assert.throws(() => presetPath("missing-preset"), /Missing branding preset/);
});

test("the AIDE preset supplies the website styles without an active recording", () => {
  const brand = preset("aide");
  assert.match(brand.styles("stage"), /\.branded header/);
  assert.match(brand.styles("slide"), /\.branded main/);
  assert.deepEqual(brand.overlay, { x: 24, y: 17 });
});

test("switching the Director examples to Gemma preserves checkpoint definitions", () => {
  for (const name of [
    "live-new",
    "live-existing",
    "loom-chat",
    "loom-midnight",
    "memory-replay",
  ]) {
    const source = readFileSync(
      join(__dirname, "../examples", name + ".yaml"),
      "utf8",
    );
    const { director } = parse(source);
    assert.equal(director.provider, "codex");
    assert.equal(director.model, "gpt-6-luna");
    const alt = source
      .replace(/^ {2}(provider|model): .*\n/gm, "")
      .replace(/^ {2}# (provider|model|endpoint): /gm, "  $1: ");
    assert.deepEqual(parse(alt).director, {
      ...director,
      provider: "local",
      model: "gemma",
      endpoint: "http://127.0.0.1:19374/v1/chat/completions",
    });
  }
});
