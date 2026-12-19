const fs = require("node:fs");
const { join, resolve } = require("node:path");
const { execFileSync } = require("node:child_process");

function parts(scenes, limit) {
  const groups = [];
  for (const scene of scenes) {
    if (scene.end - scene.start >= limit)
      throw Error(
        scene.title +
          " exceeds the chapter limit. Split or shorten this scene.",
      );
    if (!groups.length || scene.end - groups.at(-1)[0].start >= limit)
      groups.push([]);
    groups.at(-1).push(scene);
  }
  return groups;
}
function metadata(scenes) {
  const stamp = (value) => Math.round((value - scenes[0].start) * 1000);
  return (
    ";FFMETADATA1\n" +
    scenes
      .map((s) =>
        [
          "[CHAPTER]",
          "TIMEBASE=1/1000",
          "START=" + stamp(s.start),
          "END=" + stamp(s.end),
          "title=" +
            s.title.replace(/[\r\n]/g, " ").replace(/[\\;#=]/g, "\\$&"),
        ].join("\n"),
      )
      .join("\n") +
    "\n"
  );
}

// Keep the master for editing. Stream-copy a single episode. Split masters
// need accurate frame cuts because chapter starts may fall between keyframes.
function publish(dir, limit = 480) {
  const read = (name) => fs.readFileSync(join(dir, name), "utf8");
  const { scenes, output } = JSON.parse(read("recording.json"));
  const groups = parts(scenes, limit - 1 / output.fps);
  const folder = fs.mkdtempSync(join(dir, "chapters-"));
  for (const [index, group] of groups.entries()) {
    const file = join(folder, "part-" + (index + 1) + ".mp4");
    const start = group[0].start;
    const duration = group.at(-1).end - start;
    const startArg = ["-ss", String(start)];
    const temp = join(folder, "segment.mp4");
    const codec =
      groups.length === 1
        ? ["-c:v", "copy"]
        : [
            "-c:v",
            "libx264",
            "-threads",
            "4",
            "-preset",
            "veryfast",
            "-crf",
            "17",
          ];
    // Normalize the video track before adding chapters. The LCM of the
    // original 12288 Hz video and microsecond subtitle clocks overflows
    // QuickTime's 32-bit chapter durations for ordinary scenes.
    execFileSync("ffmpeg", [
      "-nostdin",
      "-v",
      "error",
      ...startArg,
      "-i",
      join(dir, "movie.mp4"),
      ...startArg,
      "-i",
      join(dir, "movie.vtt"),
      "-t",
      String(duration),
      "-map",
      "0:v:0",
      "-map",
      "1:s:0",
      ...codec,
      "-video_track_timescale",
      "24000",
      "-c:s",
      "mov_text",
      "-metadata:s:s:0",
      "language=eng",
      temp,
    ]);
    try {
      execFileSync(
        "ffmpeg",
        [
          "-nostdin",
          "-v",
          "error",
          "-i",
          temp,
          "-f",
          "ffmetadata",
          "-i",
          "pipe:0",
          "-map",
          "0:v",
          "-map",
          "0:s",
          "-map_chapters",
          "1",
          "-c",
          "copy",
          "-movflags",
          "+faststart",
          file,
        ],
        { input: metadata(group) },
      );
    } finally {
      fs.unlinkSync(temp);
    }
    const info = JSON.parse(
      execFileSync(
        "ffprobe",
        [
          "-v",
          "error",
          "-show_chapters",
          "-show_entries",
          "format=duration:chapter=start_time,end_time:chapter_tags=title",
          "-of",
          "json",
          file,
        ],
        { encoding: "utf8" },
      ),
    );
    if (
      Number(info.format.duration) >= limit ||
      Math.abs(Number(info.format.duration) - duration) > 0.15 ||
      info.chapters.length !== group.length ||
      info.chapters.some(
        (c, i) =>
          c.tags.title !== group[i].title ||
          Math.abs(Number(c.start_time) - group[i].start + start) > 0.05,
      )
    )
      throw Error("Invalid chapter export " + file);
    console.log(file, info.format.duration, group.length, "chapters");
  }
}
if (require.main === module) {
  if (!process.argv[2])
    throw Error(
      "Usage: node src/chapters.cjs render-directory [limit-seconds]",
    );
  const limit = Number(process.argv[3] ?? 480);
  if (!Number.isFinite(limit) || limit <= 0) throw Error("Invalid duration");
  publish(resolve(process.argv[2]), limit);
}
module.exports = { parts, metadata };
