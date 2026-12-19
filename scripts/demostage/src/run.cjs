#!/usr/bin/env node
const { chromium } = require("playwright-core");
const { runStep } = require("./actions.cjs");
const fs = require("node:fs");
const { join, resolve } = require("node:path");
const { tmpdir } = require("node:os");
const { parseArgs } = require("node:util");
const { load, interpolate } = require("./plan.cjs");
const { workspace } = require("./workspace.cjs");
const drivers = require("./panes.cjs");
const stage = require("./stage.cjs");
const encode = require("./encode.cjs");

const {
  pauseTime,
  wordCount,
  duration,
  reader,
  visibleWords,
} = require("./pacing.cjs");
const { openTake } = require("./take.cjs");
const { playChapter } = require("./tracks.cjs");
const { staticPane, videoFrames } = require("./media.cjs");

async function film(plan, ctx) {
  const { home, env, children } = ctx;
  const { project, source, vars, data } = workspace(plan, ctx);
  const { fps } = plan.output;
  const browser = await chromium.launch({
    env,
    executablePath: process.env.CHROME,
  });
  children.push(() => browser.close());
  const frames = [];
  const screen = await stage(browser, home, frames, plan);
  const panes = Object.create(null);
  const timings = [];
  let elapsed = 0; // Count video frames to avoid timing drift across short typing steps.
  const cues = [];
  const now = () => Number((elapsed / fps).toFixed(3));
  async function paint(images, ticks, transition, pane) {
    const before = frames.length;
    await screen.paint(images, ticks / fps, transition, pane);
    elapsed += ticks + frames.length - before - 1;
  }
  const common = {
    ...ctx,
    project,
    browser,
    vars,
    data,
    plan,
    screen,
    take: plan.take,
    paint,
    cues,
    now,
  };
  for (const [index, raw] of plan.scenes.entries()) {
    const scene = {
      ...raw,
      title: interpolate(raw.title, vars),
      caption: interpolate(raw.caption, vars),
    };
    console.log(index + 1, scene.title);
    const start = now();
    const sizes = await screen.layout(
      scene,
      plan.panes,
      index + 1,
      plan.scenes.length,
    );
    const ids = scene.layout.flat();
    const pacing =
      scene.pacing || plan.pacing
        ? { ...plan.pacing, ...scene.pacing }
        : undefined;
    if (scene.chapter) {
      const turns = await playChapter({ ...common, scene, sizes, pacing });
      timings.push({
        chapter: scene.chapter,
        turns,
        title: scene.title,
        start,
        end: now(),
      });
      continue;
    }
    const video = ids.find((id) => plan.panes[id].type === "video");
    for (const id of ids) {
      if (id === video) continue;
      const driver =
        plan.panes[id].type === "static" ? staticPane : drivers[plan.panes[id]];
      panes[id] ??= await driver(common, id);
      await panes[id].resize(sizes[id]);
    }
    let entering = true;
    if (video) {
      const images = {};
      for (const id of ids)
        if (id !== video) images["pane-" + id] = await panes[id].capture();
      for (const read of videoFrames(common, plan.panes[video], sizes[video])) {
        await paint(
          { ...(entering ? images : {}), ["pane-" + video]: read() },
          1,
          entering ? scene.transition : "cut",
        );
        entering = false;
      }
    }
    const recognize = reader((image) => image);
    let previous = {};
    async function snapshot(seconds, step = {}, outputRule) {
      const images = await Promise.all(
        ids.map(async (id) => ["pane-" + id, await panes[id].capture()]),
      );
      const current = Object.fromEntries(images);
      if (outputRule !== undefined) {
        const words =
          typeof outputRule === "object"
            ? visibleWords(previous, current, recognize)
            : 0;
        seconds = duration(outputRule, words);
      }
      previous = current;
      if (!Number.isFinite(seconds) || seconds < 0)
        throw Error("Invalid snapshot duration");
      await paint(
        current,
        Math.max(1, Math.round(seconds * fps)),
        entering ? scene.transition : step.transition,
        entering ? undefined : step.pane,
      );
      entering = false;
    }
    for (const [stepNumber, step] of scene.steps.entries()) {
      try {
        if (step.pause || step.read) {
          const seconds = pauseTime(interpolate(step, vars), pacing);
          if (entering) await snapshot(seconds);
          else {
            // Repeat the previous pixels without advancing any interactive pane.
            const ticks = Math.max(1, Math.round(seconds * fps));
            frames.push(
              frames.at(-1).split("\n")[0] + "\nduration " + ticks / fps,
            );
            elapsed += ticks;
          }
          continue;
        }
        const rule = { ...pacing, ...step.pacing };
        let typed = 0;
        const typing = async (seconds, prompt) => {
          if (prompt && rule.prompt !== undefined)
            seconds = duration(rule.prompt, wordCount(prompt), typed);
          await snapshot(seconds);
          typed += seconds;
        };
        if (!(await runStep(step, { panes, vars }, typing))) continue;
        const input = step.type ?? step.paste ?? step.fill?.[1];
        if (step.seconds !== undefined) await snapshot(step.seconds, step);
        else if (input !== undefined) {
          const seconds =
            rule.prompt === undefined
              ? 0.5
              : duration(
                  rule.prompt,
                  wordCount(interpolate(input, vars)),
                  typed,
                );
          await snapshot(seconds, step);
        } else await snapshot(0.5, step, rule.output);
      } catch (error) {
        throw Error(
          "Scene " +
            (index + 1) +
            ", step " +
            (stepNumber + 1) +
            " (" +
            (step.pane ?? "parallel") +
            "): " +
            error.message,
          { cause: error },
        );
      }
    }
    if (
      !video &&
      (entering || scene.hold || (!pacing && !scene.steps.at(-1)?.pacing))
    )
      await snapshot(scene.hold ?? 2);
    timings.push({
      title: scene.title,
      caption: scene.caption,
      start,
      end: now(),
    });
    cues.push(timings.at(-1));
  }
  const output = join(home, "output");
  fs.mkdirSync(output);
  if (plan.reveals?.length)
    fs.writeFileSync(
      join(output, "reveals.json"),
      JSON.stringify(plan.reveals, null, 2),
    );
  encode({
    home,
    env,
    overlay:
      plan.branding && require("./brand.cjs").preset(plan.branding).overlay,
    frames,
    elapsed: (elapsed * 1000) / fps,
    fps,
    file: join(output, "movie.mp4"),
  });
  fs.writeFileSync(
    join(output, "recording.json"),
    JSON.stringify(
      { name: plan.name, source, output: plan.output, scenes: timings },
      null,
      2,
    ),
  );
  const stamp = (s) =>
    new Date(Math.round(s * 1000)).toISOString().slice(11, 23);
  fs.writeFileSync(
    join(output, "movie.vtt"),
    "WEBVTT\n\n" +
      cues
        .map(
          (s) =>
            stamp(s.start) +
            " --> " +
            stamp(s.end) +
            "\n" +
            (s.caption || s.title),
        )
        .join("\n\n") +
      "\n",
  );
  const root = resolve(plan.destination);
  fs.mkdirSync(root, { recursive: true });
  const target = fs.mkdtempSync(join(root, "take-"));
  try {
    fs.cpSync(output, target, { recursive: true });
  } catch (error) {
    fs.rmSync(target, { recursive: true, force: true });
    throw error;
  }
  console.log("Saved", target);
}

async function main() {
  process.umask(0o077);
  const { positionals, values } = parseArgs({
    allowPositionals: true,
    options: {
      repository: { type: "string" },
      ref: { type: "string" },
      out: { type: "string" },
      director: { type: "string" },
      "director-model": { type: "string" },
      live: { type: "boolean" },
      take: { type: "string" },
      validate: { type: "boolean" },
    },
  });
  if (positionals.length !== 1)
    throw Error(
      "Usage: demostage demo.yaml [--validate] [--live | --take directory] [--director shadow|guided] [--director-model name] [--out directory] [--repository path] [--ref revision]",
    );
  const plan = load(positionals[0], values);
  if (values["director-model"] !== undefined) {
    if (!plan.director || !values.director || !values["director-model"].trim())
      throw Error(
        "Use --director-model with an enabled Director and a model name",
      );
    plan.director.model = values["director-model"];
  }
  plan.destination = values.out || "renders";
  if (values.validate) {
    console.log("Validated", plan.scenes.length, "scenes");
    return;
  }
  if (
    values.director &&
    (!plan.director ||
      !plan.capture ||
      !["shadow", "guided"].includes(values.director))
  )
    throw Error("Choose shadow or guided for a configured capture");

  plan.take = await openTake(plan, values);
  if (values.director) {
    const shadow = values.director === "shadow";
    const review = shadow
      ? { ...plan, slides: structuredClone(plan.slides) }
      : plan;
    plan.reveals = await require("./evidence.cjs").assess(review);
    for (const r of plan.reveals)
      console.log("Reveal", r.chapter, r.slide, r.index, r.status);
    if (shadow && values.take) return require("./director.cjs").replay(plan);
    if (values.take && !plan.reveals.length)
      throw Error("Guided replay needs evidence rules");
  }
  const home = fs.mkdtempSync(join(tmpdir(), "demo-"));
  const env = {
    HOME: home,
    TMPDIR: home,
    PATH: process.env.PATH,
    LANG: "C.UTF-8",
    GIT_CONFIG_NOSYSTEM: "1",
  };
  const children = [];
  let closing;
  function close() {
    return (closing ??= (async () => {
      const results = await Promise.allSettled(
        children.reverse().map((fn) => fn()),
      );
      for (const result of results)
        if (result.status === "rejected")
          console.warn("Shutdown failed", result.reason);
      fs.rmSync(home, { recursive: true, force: true, maxRetries: 5 });
    })());
  }
  for (const sig of ["SIGINT", "SIGHUP", "SIGTERM"])
    process.once(sig, () => close().finally(() => process.exit(1)));
  try {
    await film(plan, { home, env, children });
  } finally {
    await close();
  }
}
main().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
