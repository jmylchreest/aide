const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const { join } = require("node:path");
const { tmpdir } = require("node:os");
const { load, parse } = require("../src/plan.cjs");
const { openTake, splitChapters } = require("../src/take.cjs");
const { playChapter } = require("../src/tracks.cjs");

const example = (name) =>
  load(join(__dirname, "../examples/" + name + ".yaml"));
test("live commands require an explicit choice", async () => {
  const plan = example("live-new");
  await assert.rejects(openTake(plan, {}), /Select --live/);
  await assert.rejects(
    openTake(plan, { live: true, take: "prior" }),
    /Select --live/,
  );
  await assert.rejects(
    openTake(example("workshop"), { live: true }),
    /no live producer/,
  );
});

test("load a completed take only for its expected chapters", async (t) => {
  const take = fs.mkdtempSync(join(tmpdir(), "demostage-test-"));
  t.after(() => fs.rmSync(take, { recursive: true, force: true }));
  const plan = example("live-existing");
  const chapters = plan.scenes.map((s) => [s.chapter, s.title]);
  fs.writeFileSync(
    join(take, "complete.json"),
    JSON.stringify({ name: plan.capture.name, chapters }),
  );
  const events = chapters.flatMap(([chapter]) => [
    { frames: [{ seconds: 1 }] },
    { chapter },
  ]);
  fs.writeFileSync(
    join(take, "events.jsonl"),
    events.map((e) => JSON.stringify(e)).join("\n"),
  );
  const result = await openTake(plan, { take });
  assert.equal(result.tracks.size, 5);
  assert.throws(() => result.image("../file"), /Invalid capture/);
  await assert.rejects(
    openTake(example("live-new"), { take }),
    /Wrong recording/,
  );
  plan.scenes.reverse();
  await assert.rejects(openTake(plan, { take }), /expected chapters/);
  assert.throws(() => splitChapters(events.slice(0, -1)), /Incomplete/);
  assert.throws(
    () => splitChapters([{ frames: [{ seconds: -1 }] }]),
    /duration/,
  );
});
test("only changes of view animate, and the second pane persists until revealed", async () => {
  const plan = example("live-existing");
  const scene = {
    chapter: "02-view",
    layout: [["developer", "screen"]],
    transition: "fade",
  };
  const frame = (right) => ({ left: "shell", right, seconds: 0.25 });
  const tracks = splitChapters([
    { view: "code", frames: [frame("a"), frame("b")] },
    { view: "decisions", frames: [frame(null), frame("c")] },
    { chapter: scene.chapter },
  ]);
  const paints = [],
    cues = [];
  let elapsed = 0;
  await playChapter({
    plan,
    scene,
    take: { tracks, image: (id) => id },
    screen: { describe: () => {} },
    now: () => elapsed,
    cues,
    paint: (images, ticks, transition, pane) => {
      paints.push([images["pane-screen"], transition, pane]);
      elapsed += ticks / plan.output.fps;
    },
  });
  assert.deepEqual(paints, [
    ["a", "fade", undefined],
    ["b", "cut", "screen"],
    [undefined, "cut", "screen"],
    ["c", "swap", "screen"],
  ]);
  assert.equal(cues[1].end, 1);
});
test("reject invalid static and video panel layouts", () => {
  for (const change of [
    (p) => (p.panes.notes.slide = "missing"),
    (p) => (p.scenes[0].columns = [1]),
    (p) => (p.panes.clip.duration = 0),
    (p) => p.scenes[0].steps.push({ pane: "notes", scroll: 9 }),
  ]) {
    const plan = example("video-checklist");
    delete plan.base;
    change(plan);
    assert.throws(() => parse(JSON.stringify(plan)));
  }
});

test("live producer receives a fresh destination and can be replayed", async (t) => {
  const destination = fs.mkdtempSync(join(tmpdir(), "producer-"));
  t.after(() => fs.rmSync(destination, { recursive: true, force: true }));
  const plan = example("live-new");
  plan.destination = destination;
  plan.base = destination;
  plan.scenes = plan.scenes.slice(0, 1);
  plan.capture.command = [process.execPath, "producer.cjs"];
  fs.writeFileSync(
    join(destination, "producer.cjs"),
    `
 const fs=require("node:fs");
 const [flag,dir]=process.argv.slice(2);
 if(flag!=="--capture") process.exit(1);
 fs.mkdirSync(dir);
 fs.writeFileSync(dir+"/events.jsonl",[{frames:[{seconds:1}]},{chapter:"01-start"}].map(x=>JSON.stringify(x)).join("\\n"));
 fs.writeFileSync(dir+"/complete.json",JSON.stringify({name:"demo-1",chapters:[["01-start","Start"]]}));`,
  );
  const live = await openTake(plan, { live: true });
  plan.capture.command = ["no-such-program"];
  const replay = await openTake(plan, { take: live.directory });
  assert.deepEqual(replay.tracks, live.tracks);
});

test("comparison aligns common chapters by ID and preserves both start times", () => {
  const { align } = require("../src/compare.cjs");
  const current = [
    { chapter: "02-test", title: "Test", start: 22 },
    { chapter: "03-extra", start: 41 },
  ];
  const old = [
    { chapter: "01-start", start: 0 },
    { chapter: "02-test", start: 30 },
  ];
  assert.deepEqual(align(current, old), [
    { title: "Test", original: 30, current: 22 },
  ]);
});
