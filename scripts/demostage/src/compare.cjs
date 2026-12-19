// Align by chapter rather than elapsed time because live model turns vary in length.
const fs = require("node:fs");
const { join, relative, resolve } = require("node:path");
const { execFileSync } = require("node:child_process");
function readTimeline(dir) {
  return JSON.parse(fs.readFileSync(join(dir, "recording.json"), "utf8"));
}
function align(scenes, previous) {
  const offsets = new Map(
    previous.filter((s) => s.chapter).map((s) => [s.chapter, s.start]),
  );
  return scenes
    .filter((s) => s.chapter && offsets.has(s.chapter))
    .map((s) => ({
      title: s.title,
      original: offsets.get(s.chapter),
      current: s.start,
    }));
}
function chapterFiles(dir, scenes) {
  let start = 0;
  return scenes.map(({ chapter }) => {
    if (!/^[0-9]+-[a-z-]+$/.test(chapter))
      throw Error("Expected a complete chaptered timeline");
    const duration = Number(
      execFileSync(
        "ffprobe",
        [
          "-v",
          "error",
          "-of",
          "csv=p=0",
          "-show_entries",
          "format=duration",
          join(dir, chapter + ".mp4"),
        ],
        { encoding: "utf8" },
      ),
    );
    if (!(duration > 0)) throw Error("Invalid duration for " + chapter);
    const entry = { chapter, start };
    start += duration;
    return entry;
  });
}
function compare(original, dir) {
  const { name, scenes } = readTimeline(dir);
  const old = resolve(original);
  fs.accessSync(old);
  fs.accessSync(join(dir, "movie.mp4"));
  const base = resolve(old, "..");
  const previous = fs.existsSync(join(base, "recording.json"))
    ? readTimeline(base).scenes
    : chapterFiles(base, scenes);
  const chapters = align(scenes, previous);
  if (!chapters.length) throw Error("No shared chapters to compare");
  const source = relative(dir, old)
    .split("/")
    .map(encodeURIComponent)
    .join("/");
  const data = JSON.stringify({
    name,
    chapters,
    source,
    highlights: fs.existsSync(join(dir, "comparison.mp4")),
  }).replaceAll("<", "\\u003c");
  const viewer = fs.readFileSync(join(__dirname, "compare.html"), "utf8");
  fs.writeFileSync(
    join(dir, "compare.html"),
    viewer.replace("__RECORDINGS__", () => data),
  );
}
if (require.main === module) {
  const [original, dir] = process.argv.slice(2);
  if (!original || !dir)
    throw Error("Usage: node src/compare.cjs original.mp4 render-directory");
  compare(original, resolve(dir));
}
module.exports = { align };
