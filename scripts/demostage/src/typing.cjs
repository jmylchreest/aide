const letters = new Intl.Segmenter(undefined, { granularity: "grapheme" });

// Replay the same rhythm on retakes. Small bursts within words and a beat
// at boundaries should still be visible after rounding to video frames.
function* keystrokes(text, fixedSeconds, fps = 24) {
  // At lower frame rates a uniform 60 ms interval always rounds to one frame.
  const beat = Math.max(0.042, 1 / fps);
  let seed = text.length + 1;
  for (const { segment, index } of letters.segment(text)) {
    seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0;
    const variation = seed / 2 ** 32;
    const pause = /[.!?,;:]$/.test(segment)
      ? 0.086
      : /\s/.test(segment)
        ? 0.038
        : 0;
    const seconds = fixedSeconds ?? beat * (1 + variation * 0.7) + pause;
    yield { segment, seconds, last: index + segment.length === text.length };
  }
}

module.exports = { keystrokes };
