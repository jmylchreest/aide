const fs = require("node:fs");
const { join, resolve } = require("node:path");
const YAML = require("yaml");
const { load, parse } = require("../../src/plan.cjs");

const catalog = YAML.parse(
  fs.readFileSync(join(__dirname, "catalog.yaml"), "utf8"),
);

function scenario({ source, name, chapters }) {
  const { branding, theme, pacing, output, capture, panes, director } = load(
    join(__dirname, "..", source + ".yaml"),
  );
  const single = Object.keys(panes).length === 1;
  const scenes = chapters.map(({ title, turns }, i) => ({
    title,
    chapter: String(i + 1).padStart(2, "0") + "-clip",
    layout: single ? [Object.keys(panes)] : [["developer", "screen"]],
    steps: [],
    ...(i ? { transition: "fade" } : single ? {} : { aside: "intro" }),
    turns,
    recap: single ? undefined : { slide: "intro", seconds: 2.4 },
  }));
  const items = chapters.map(({ title, evidence }, i) => ({
    text: title,
    after: scenes[i].chapter,
    evidence,
  }));
  // Replay only. Never run the source producer or its conversational checkpoints.
  delete capture.command;
  director.checkpoints = {};
  return parse(
    JSON.stringify({
      version: 1,
      branding,
      theme,
      pacing,
      output,
      name,
      capture,
      panes,
      director,
      scenes,
      slides: single
        ? undefined
        : {
            intro: {
              components: [
                { type: "title", text: name, size: 48 },
                { type: "checklist", size: 32, items },
              ],
            },
          },
    }),
  );
}

function selectEvents(clip, scenes, events) {
  const selected = [];
  let previous = -1;
  for (const [i, { chapter, title }] of scenes.entries()) {
    for (const rule of clip.chapters[i].select) {
      const matches = events.filter(
        (e) =>
          e.view === rule.view &&
          e.frames?.length &&
          (!rule.title || rule.title === e.title) &&
          (!rule.takeaway || rule.takeaway === e.takeaway) &&
          (!rule.startsWith || e.prompt?.startsWith(rule.startsWith)),
      );
      if (matches.length !== 1 || events.indexOf(matches[0]) <= previous)
        throw Error("Expected one ordered turn for " + JSON.stringify(rule));
      previous = events.indexOf(matches[0]);
      const turn = structuredClone(matches[0]);
      // Compress waiting for the model without shortening the answer itself.
      if (turn.reading && !turn.view.startsWith("guest")) {
        const wait = turn.frames.slice(
          turn.reading.submitted,
          turn.reading.answer,
        );
        const elapsed = wait.reduce((sum, frame) => sum + frame.seconds, 0);
        if (elapsed > 5)
          for (const frame of wait)
            frame.seconds = Math.max(1 / 24, (frame.seconds * 5) / elapsed);
      }
      selected.push({ ...turn, title, takeaway: title });
    }
    selected.push({ chapter, title });
  }
  return selected;
}

function prepare(key, input, output) {
  if (!Object.hasOwn(catalog, key) || !input || !output)
    throw Error(
      "Expected a clip (" +
        Object.keys(catalog).join(", ") +
        "), capture directory and output directory",
    );
  const clip = catalog[key];
  const plan = scenario(clip);
  const events = fs
    .readFileSync(join(input, "events.jsonl"), "utf8")
    .trim()
    .split("\n")
    .map((line) => JSON.parse(line));
  const selected = selectEvents(clip, plan.scenes, events);
  fs.mkdirSync(output, { recursive: true });
  const dir = fs.mkdtempSync(join(resolve(output), key + "-"));
  try {
    fs.mkdirSync(join(dir, "images"));
    const frames = new Set(
      selected.flatMap(
        (e) =>
          e.frames?.flatMap((f) => [f.left, f.right].filter(Boolean)) || [],
      ),
    );
    for (const frame of frames) {
      if (!/^[a-f0-9]{64}$/.test(frame)) throw Error("Invalid frame ID");
      const file = join("images", frame + ".png");
      fs.copyFileSync(
        join(input, file),
        join(dir, file),
        fs.constants.COPYFILE_FICLONE,
      );
    }
    fs.writeFileSync(join(dir, "film.yaml"), YAML.stringify(plan));
    fs.writeFileSync(
      join(dir, "events.jsonl"),
      selected.map((e) => JSON.stringify(e)).join("\n") + "\n",
    );
    fs.writeFileSync(
      join(dir, "complete.json"),
      JSON.stringify({
        name: plan.capture.name,
        chapters: plan.scenes.map((s) => [s.chapter, s.title]),
      }),
    );
    return dir;
  } catch (error) {
    fs.rmSync(dir, { recursive: true, force: true });
    throw error;
  }
}
if (require.main === module) console.log(prepare(...process.argv.slice(2)));
module.exports = { catalog, scenario, selectEvents, prepare };
