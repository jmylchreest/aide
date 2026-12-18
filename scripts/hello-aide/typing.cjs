const { setTimeout: delay } = require("node:timers/promises");
const { keystrokes } = require("../demostage/src/typing.cjs");

// Give the terminal time to redraw. Playback uses a separate clock so
// waiting for a remote terminal never slows down the recorded keystrokes.
module.exports = async function typeLine(remote, text, frame) {
  for (const { segment, seconds } of keystrokes(text)) {
    remote("send-text", segment);
    await delay(90);
    await frame(seconds);
  }
};
