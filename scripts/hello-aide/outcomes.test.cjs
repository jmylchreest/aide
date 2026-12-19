const test = require("node:test");
const assert = require("node:assert/strict");
const { rustRetry, goRetry } = require("./outcomes.cjs");
test("an injection or truncated answer cannot count as a successful recall", () => {
  assert(
    !rustRetry(
      "My context is truncated. I can't see a retry decision or its rationale.",
    ),
  );
  assert(!rustRetry("We should retry because this is transient."));
  assert(!rustRetry("No retries."));
  assert(rustRetry("No retries because every failure should remain visible."));
  assert(!goRetry("We agreed to cap every wait."));
  assert(
    goRetry(
      "Cap the first wait at the maximum and preserve jitter and retry count.",
    ),
  );
});
test("contradictions require a lookup even when the terms are present", () => {
  assert(
    !goRetry("Cap the first wait but remove jitter and keep the retry count."),
  );
  assert(
    !goRetry(
      "Cap every wait except the first and preserve jitter and retry count.",
    ),
  );
  assert(
    goRetry(
      "Cap every delay including the first. Keep unchanged: full jitter and the configured retry count.",
    ),
  );
});
test("live prompts get a frame after each complete character", async () => {
  const typeLine = require("./typing.cjs");
  const typed = [],
    frames = [];
  await typeLine(
    (command, letter) => {
      assert.equal(command, "send-text");
      typed.push(letter);
    },
    "A é👋🏽",
    (seconds) => {
      assert(seconds >= 1 / 24 && seconds < 0.16);
      frames.push(typed.join(""));
    },
  );
  assert.deepEqual(frames, ["A", "A ", "A é", "A é👋🏽"]);
});
