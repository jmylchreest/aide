function readingTime(
  words,
  { wordsPerMinute = 180, settle = 0.75, minimum = 1.5 } = {},
) {
  return Math.max(minimum, settle + (words * 60) / wordsPerMinute);
}

function pauseTime(step, pacing) {
  if (step.pause) return step.pause;
  return readingTime(step.read.trim().split(/\s+/).length, pacing);
}

// Use frame boundaries recorded by the producer. Only count the typing interval
// and the settled result, never the time spent waiting for a model to answer.
function pacedFrames({ frames, reading }, pacing) {
  if (!pacing) return frames;
  const result = frames.map((frame) => ({ ...frame }));
  const seconds = (start, end) =>
    frames.slice(start, end).reduce((sum, f) => sum + f.seconds, 0);
  if (reading) {
    const { start, submitted, words } = reading;
    if (
      ![start, submitted, words].every(Number.isInteger) ||
      start < 0 ||
      submitted <= start ||
      submitted > frames.length ||
      words < 1
    )
      throw Error("Invalid prompt timing");
    const prompt = result[submitted - 1];
    prompt.seconds = Math.max(
      prompt.seconds,
      pacing.minimum ?? 1.5,
      readingTime(words, pacing) - seconds(start, submitted - 1),
    );
  }
  const answer = reading?.answer ?? frames.length - 1;
  if (!Number.isInteger(answer) || answer < 0 || answer >= frames.length)
    throw Error("Invalid result timing");
  const last = result.at(-1);
  const delay = pacing.revealDelay ?? 0;
  const reveal =
    reading && answer > 0 && frames[answer].right && !frames[answer - 1].right
      ? delay
      : 0;
  const budget = readingTime(pacing.outputWords ?? 24, pacing);
  last.seconds = Math.max(
    last.seconds,
    pacing.minimum ?? 1.5,
    budget - seconds(answer, frames.length - 1) - reveal,
  );
  if (reveal)
    result.splice(answer, 0, { left: frames[answer].left, seconds: reveal });
  return result;
}
module.exports = { pacedFrames, pauseTime };
