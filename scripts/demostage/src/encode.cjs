const { writeFileSync } = require("node:fs");
const { join } = require("node:path");
const { execFileSync } = require("node:child_process");
module.exports = function encode({ home, env, frames, elapsed, file, fps }) {
  writeFileSync(
    join(home, "shots.txt"),
    frames.join("\n") + "\n" + frames.at(-1).split("\n")[0],
  );
  execFileSync(
    "ffmpeg",
    [
      "-loglevel",
      "error",
      "-f",
      "concat",
      "-i",
      "shots.txt",
      "-vf",
      "fps=" + fps,
      "-t",
      String(elapsed / 1000),
      "-c:v",
      "libx264",
      "-threads",
      "4",
      "-preset",
      "veryfast",
      "-crf",
      "17",
      "-pix_fmt",
      "yuv420p",
      "-movflags",
      "+faststart",
      file,
    ],
    { cwd: home, env },
  );
};
