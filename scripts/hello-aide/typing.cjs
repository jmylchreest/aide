const { setTimeout: delay } = require("node:timers/promises");
const letters = new Intl.Segmenter(undefined, { granularity: "grapheme" });

// Give the terminal time to redraw. Playback uses a separate clock so
// waiting for a remote terminal never slows down the recorded keystrokes.
module.exports = async function typeLine(remote, text, frame) {
  for (const { segment } of letters.segment(text)) {
    remote("send-text", segment);
    await delay(90);
    await frame(1 / 24);
  }
};
