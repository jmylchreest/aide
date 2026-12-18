const { writeFileSync } = require("node:fs");
const { join } = require("node:path");
const { execFileSync } = require("node:child_process");
module.exports = function encode({
  home,
  env,
  frames,
  elapsed,
  file,
  branding,
  fps,
}) {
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
      ...(branding === "aide"
        ? [
            "-stream_loop",
            "-1",
            "-framerate",
            String(fps),
            "-i",
            "logo-%d.png",
            "-filter_complex",
            "[0:v]fps=" + fps + "[stage];[stage][1:v]overlay=24:17:shortest=1",
          ]
        : ["-vf", "fps=" + fps]),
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
