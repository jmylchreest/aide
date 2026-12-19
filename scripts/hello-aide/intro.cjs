const typeLine = require("./typing.cjs");
const assert = require("node:assert/strict");
const { setTimeout: delay } = require("node:timers/promises");

module.exports = async function introShots(
  remote,
  capture,
  existing,
  launch = true,
) {
  const intro = [];
  const commandsToFilm = existing
    ? ["git clone team/aide.git", "cd aide", "git describe --tags --always"]
    : ["mkdir hello-aide", "cd hello-aide", "git init -q"];
  if (launch) commandsToFilm.push("codex");
  for (const line of commandsToFilm) {
    await typeLine(remote, line, (seconds) => intro.push([capture(), seconds]));
    await delay(160);
    intro.push([capture(), 0.88]);
    assert(
      remote("get-text")
        .trim()
        .endsWith("$ " + line),
      "Terminal dropped input: " + line,
    );
    remote("send-key", "enter");
    await delay(180);
    if (existing && line !== "codex") {
      for (
        let i = 0;
        i < 100 && !remote("get-text").trim().endsWith("$");
        i++
      ) {
        await delay(180);
        if (i % 4 === 0) intro.push([capture(), 0.24]);
      }
      assert(
        remote("get-text").trim().endsWith("$"),
        "Clone command timed out",
      );
      const screen = remote("get-text");
      assert(!screen.includes("fatal:"), "Git command failed: " + line);
      intro.push([capture(), 1]);
    }
  }
  return intro;
};
