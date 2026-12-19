const { execFileSync } = require("node:child_process");

function wordCount(text) {
  return text.match(/[\p{L}\p{N}]+(?:[./_-][\p{L}\p{N}]+)*/gu)?.length ?? 0;
}

// A duration replaces the hold on the final frame. Only automatic timing
// credits time spent typing. A zero hold still leaves one video frame.
function duration(rule, words, credit = 0) {
  if (rule === "off") return 0;
  if (typeof rule === "number") return rule;
  const { wpm, min = 0, max = 6 } = rule;
  return Math.min(max, Math.max(min, (60 * words) / wpm - credit));
}
function pauseTime(step, pacing) {
  if (step.pause) return step.pause;
  const rule = pacing?.output;
  return duration(
    typeof rule === "object" ? rule : { wpm: 180, min: 1.5 },
    wordCount(step.read),
  );
}

function pacedFrames({ frames, reading }, pacing, outputWords = 0) {
  if (!pacing) return frames;
  const result = frames.map((frame) => ({ ...frame }));
  if (reading && pacing.prompt !== undefined) {
    const { start, submitted, words } = reading;
    if (
      ![start, submitted, words].every(Number.isInteger) ||
      start < 0 ||
      submitted <= start ||
      submitted >= frames.length ||
      words < 1
    )
      throw Error("Invalid prompt timing");
    const typed = frames
      .slice(start, submitted - 1)
      .reduce((sum, f) => sum + f.seconds, 0);
    result[submitted - 1].seconds = duration(pacing.prompt, words, typed);
  }
  if (pacing.output === undefined) return result;
  const answer = reading?.answer ?? frames.length - 1;
  if (!Number.isInteger(answer) || answer < 0 || answer >= frames.length)
    throw Error("Invalid result timing");
  // The legacy recorder held the first decision page before scrolling.
  // Preserve the scroll itself, and apply the new hold only once at the end.
  if (answer < frames.length - 1)
    result[answer].seconds = Math.min(1, result[answer].seconds);
  const hold = duration(pacing.output, outputWords);
  result.at(-1).seconds = hold;
  const delay = Math.min(pacing.revealDelay ?? 0, hold);
  if (
    delay &&
    reading &&
    answer > 0 &&
    frames[answer].right &&
    !frames[answer - 1].right
  ) {
    result.splice(answer, 0, { left: frames[answer].left, seconds: delay });
  }
  return result;
}

// Read just the current viewport of each changed pane. Compare lines so
// scrolling existing content into another position does not count it twice.
function visibleWords(before, after, recognize) {
  let words = 0;
  for (const [id, image] of Object.entries(after)) {
    if (!image || image === before[id]) continue;
    const old = new Set(before[id] ? recognize(before[id]) : []);
    for (const line of recognize(image))
      if (!old.has(line)) words += wordCount(line);
  }
  return words;
}

function reader(image, { preserveCase = false } = {}) {
  const cache = new Map();
  return (id) => {
    if (!cache.has(id)) {
      let text;
      try {
        text = execFileSync("tesseract", ["stdin", "stdout", "--psm", "6"], {
          input: Buffer.from(image(id), "base64"),
          env: { ...process.env, OMP_THREAD_LIMIT: "1" },
          encoding: "utf8",
          timeout: 15000,
          stdio: ["pipe", "pipe", "pipe"],
        });
      } catch (error) {
        throw Error(
          "Automatic output pacing needs Tesseract with English language data. Set output to seconds or off to skip OCR.",
          { cause: error },
        );
      }
      if (cache.size >= 16) cache.delete(cache.keys().next().value);
      cache.set(
        id,
        (preserveCase ? text : text.toLowerCase())
          .split("\n")
          .map((line) => line.trim().replace(/\s+/g, " "))
          .filter(Boolean),
      );
    }
    return cache.get(id);
  };
}
module.exports = {
  wordCount,
  duration,
  pacedFrames,
  pauseTime,
  visibleWords,
  reader,
};
