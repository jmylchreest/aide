const fs = require("node:fs");
const { join, resolve } = require("node:path");
const { spawn } = require("node:child_process");
const { once } = require("node:events");

// Live calls require an explicit flag. All subsequent edits can reuse the same take.
async function openTake(plan, options) {
  if (!plan.capture) {
    if (options.live || options.take)
      throw Error("This demo has no live producer");
    return;
  }
  if (Boolean(options.live) === Boolean(options.take))
    throw Error(
      "Select --live to record, or --take DIRECTORY to reuse a recording",
    );
  let directory;
  if (options.live) {
    if (!plan.capture.command)
      throw Error("This capture is replay-only. Use --take DIRECTORY.");
    const root = resolve(plan.destination, "live");
    fs.mkdirSync(root, { recursive: true });
    const parent = fs.mkdtempSync(join(root, plan.capture.name + "-"));
    directory = join(parent, "capture");
    const [program, ...args] = plan.capture.command;
    console.log("Live take:", directory);
    const env = { ...process.env };
    delete env.DEMOSTAGE_DIRECTOR;
    if (options.director)
      env.DEMOSTAGE_DIRECTOR = JSON.stringify({
        mode: options.director,
        config: plan.director,
      });
    const child = spawn(program, [...args, "--capture", directory], {
      cwd: plan.base,
      env,
      stdio: "inherit",
    });
    // A cancelled render must not leave a paid recording running.
    const stop = () => child.kill("SIGTERM");
    const signals = ["SIGTERM", "SIGINT", "SIGHUP"];
    for (const signal of signals) process.once(signal, stop);
    let code;
    try {
      [code] = await once(child, "close");
    } finally {
      for (const signal of signals) process.off(signal, stop);
    }

    if (code !== 0)
      throw Error("Live recording stopped. No render was published.");
  } else directory = resolve(options.take);
  const { name, chapters } = JSON.parse(
    fs.readFileSync(join(directory, "complete.json"), "utf8"),
  );
  if (name !== plan.capture.name)
    throw Error("Wrong recording for " + plan.name);
  const events = fs
    .readFileSync(join(directory, "events.jsonl"), "utf8")
    .trim()
    .split("\n")
    .map((line) => JSON.parse(line));
  const tracks = splitChapters(events);
  const keys = plan.scenes.filter((s) => s.chapter).map((s) => s.chapter);
  if (
    keys.join() !== chapters.map(([key]) => key).join() ||
    keys.join() !== [...tracks.keys()].join()
  )
    throw Error("The take does not contain the expected chapters");
  function image(id) {
    if (!/^[a-f0-9]{64}$/.test(id)) throw Error("Invalid capture frame");
    return fs.readFileSync(join(directory, "images", id + ".png"), "base64");
  }
  return { tracks, image, directory };
}
function splitChapters(events) {
  const tracks = new Map();
  let shots = [];
  for (const event of events) {
    if (event.chapter) {
      if (!shots.length || tracks.has(event.chapter))
        throw Error("Invalid chapter boundary");
      tracks.set(event.chapter, shots);
      shots = [];
    } else {
      if (
        !event.frames?.length ||
        event.frames.some(
          (frame) => !Number.isFinite(frame.seconds) || frame.seconds <= 0,
        )
      )
        throw Error("Invalid frame duration");
      shots.push(event);
    }
  }
  if (shots.length) throw Error("Incomplete chapter");
  return tracks;
}
module.exports = { openTake, splitChapters };
