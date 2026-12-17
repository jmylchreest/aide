import { execFileSync } from "node:child_process";
import { existsSync, readFileSync, writeFileSync, cpSync } from "node:fs";

const recordings = "../scripts/hello-aide/hello-aide-preview";
const shows = ["demo-1", "demo-2"];
const haveDemos = shows.every((id) =>
  existsSync(recordings + "/" + id + "/hello-aide.mp4"),
);

function stamp(ms: number) {
  return new Date(ms).toISOString().slice(11, 23);
}

// Use actual encoded chapter lengths so links still work after a new take.
function stageDemos(theme: string) {
  const data = shows.map((id, index) => {
    const dir = recordings + "/" + id + "/";
    const video = dir + "hello-aide.mp4";
    const target = theme + "/" + id;
    cpSync(video, target + ".mp4");
    execFileSync("ffmpeg", [
      "-loglevel",
      "error",
      "-y",
      "-ss",
      index === 0 ? "348" : "75",
      "-i",
      video,
      "-frames:v",
      "1",
      "-vf",
      "scale=1440:-2",
      "-quality",
      "88",
      target + ".webp",
    ]);
    const version = JSON.parse(readFileSync(dir + "instance.json", "utf8"))
      .version.version;
    const html = readFileSync(dir + "index.html", "utf8");
    let total = 0;
    let captions = "WEBVTT\n\n";
    const chapters = Array.from(
      html.matchAll(/<h2>([^<]+)<\/h2><video [^>]*src="(\d+-([a-z-]+))\.mp4"/g),
      ([, title, file, slug]) => {
        const start = total;
        const duration = Number(
          execFileSync(
            "ffprobe",
            [
              "-v",
              "error",
              "-show_entries",
              "format=duration",
              "-of",
              "csv=p=0",
              dir + file + ".mp4",
            ],
            { encoding: "utf8" },
          ),
        );
        total += duration;
        const cues = readFileSync(dir + file + ".vtt", "utf8")
          .replace(/^WEBVTT\s*/, "")
          .trim();
        captions +=
          cues.replace(
            /^(\d\d):(\d\d):(\d\d\.\d+) --> (\d\d):(\d\d):(\d\d\.\d+)/gm,
            (_, h, m, s, H, M, S) =>
              stamp((start + h * 3600 + m * 60 + Number(s)) * 1000) +
              " --> " +
              stamp((start + H * 3600 + M * 60 + Number(S)) * 1000),
          ) + "\n\n";
        return { title, slug, start, duration };
      },
    );
    if (!chapters.length) throw Error("No chapters for " + id);
    writeFileSync(target + ".vtt", captions.trimEnd() + "\n");
    return { id, version, total, chapters };
  });
  writeFileSync(
    theme + "/recordings.js",
    "window.recordings=" + JSON.stringify(data) + ";",
  );
}

if (!haveDemos) throw Error("Both local recordings are required");
stageDemos("themes/shared");
