const { chromium } = require("playwright-core");
const { execFileSync } = require("node:child_process");
const fs = require("node:fs");
const { join, resolve } = require("node:path");
const { tmpdir } = require("node:os");
const { parseArgs } = require("node:util");
const { load } = require("./plan.cjs");
const { prepare } = require("./source.cjs");
const drivers = require("./panes.cjs");
const stage = require("./stage.cjs");
const encode = require("./encode.cjs");

async function film(plan, ctx) {
  const { home, env, children } = ctx;
  const source = prepare(home, env, plan.project, plan.base);
  const project = join(home, "project");
  execFileSync("git", ["clone", "-q", "team/project.git", "project"], {
    cwd: home,
    env,
  });
  const browser = await chromium.launch({
    env,
    executablePath: process.env.CHROME,
  });
  children.push(() => browser.close());
  const frames = [];
  const screen = await stage(browser, home, frames);
  const panes = Object.create(null);
  const timings = [];
  let elapsed = 0; // Count video frames to avoid timing drift across short typing steps.
  for (const [index, scene] of plan.scenes.entries()) {
    console.log(index + 1, scene.title);
    const start = Number((elapsed / 12).toFixed(3));
    const sizes = await screen.layout(
      scene,
      plan.panes,
      index + 1,
      plan.scenes.length,
    );
    const ids = scene.layout.flat();
    for (const id of ids) {
      panes[id] ??= await drivers[plan.panes[id]](
        { ...ctx, project, browser },
        id,
      );
      await panes[id].resize(sizes[id]);
    }
    let entering = true;
    async function snapshot(seconds, step = {}) {
      if (!Number.isFinite(seconds) || seconds <= 0)
        throw Error("A snapshot needs a positive duration");
      const images = await Promise.all(
        ids.map(async (id) => ["pane-" + id, await panes[id].capture()]),
      );
      const before = frames.length;
      const ticks = Math.max(1, Math.round(seconds * 12));
      await screen.paint(
        Object.fromEntries(images),
        ticks / 12,
        entering ? scene.transition : step.transition,
        entering ? undefined : step.pane,
      );
      elapsed += ticks + (frames.length - before - 1);
      entering = false;
    }
    for (const step of scene.steps) {
      if (step.check) {
        const result = await plan.checks[step.check]({
          project,
          env,
          source,
          panes,
        });
        if (result === false) throw Error("Check failed: " + step.check);
      } else {
        if (step.script)
          await step.script({
            pane: panes[step.pane],
            project,
            env,
            source,
            snapshot,
          });
        else await panes[step.pane].perform(step, snapshot);
        await snapshot(step.seconds ?? 0.5, step);
      }
    }
    await snapshot(scene.hold ?? 2);
    timings.push({
      title: scene.title,
      caption: scene.caption,
      start,
      end: Number((elapsed / 12).toFixed(3)),
    });
  }
  const output = join(home, "output");
  fs.mkdirSync(output);
  encode({
    home,
    env,
    frames,
    elapsed: (elapsed * 1000) / 12,
    file: join(output, "movie.mp4"),
  });
  fs.writeFileSync(
    join(output, "recording.json"),
    JSON.stringify({ source, scenes: timings }, null, 2),
  );
  const stamp = (s) =>
    new Date(Math.round(s * 1000)).toISOString().slice(11, 23);
  fs.writeFileSync(
    join(output, "movie.vtt"),
    "WEBVTT\n\n" +
      timings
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
  const root = resolve(__dirname, "../renders");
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
      validate: { type: "boolean" },
    },
  });
  if (positionals.length !== 1) throw Error("Supply a demo directory");
  const plan = load(positionals[0], values);
  if (values.validate) {
    console.log("Validated", plan.scenes.length, "scenes");
    return;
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
