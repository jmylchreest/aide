const { pacedFrames, visibleWords, reader } = require("./pacing.cjs");
const { still } = require("./media.cjs");

// A turn may contain hundreds of terminal updates. Preserve the previous web
// view until its matching frame arrives and animate only changes of view.
async function playChapter(ctx) {
  const { take, scene, screen, plan, sizes, paint, now, cues } = ctx;
  const [left, right] = scene.layout.flat();
  const fps = plan.output.fps;
  let target = 0,
    held = 0,
    first = true;
  const panel = (name, animate) =>
    still(
      ctx,
      name,
      {
        width: sizes[right].width + 2,
        height: sizes[right].height + (plan.branding ? 42 : 40),
      },
      true,
      animate,
    );
  let secondary = scene.aside ? await panel(scene.aside) : null;
  const state = (take.state ??= {});
  const timings = [];
  let leftLabel = left;
  const recognize = reader(take.image);
  for (const [index, shot] of take.tracks.get(scene.chapter).entries()) {
    const start = now();
    const { labels = {}, transition = "swap" } = plan.capture;
    const names = {
      left,
      right: shot.view,
      ...labels.default,
      ...labels[shot.view],
    };
    leftLabel = names.left;
    let dirty = true;
    const pacing = { ...ctx.pacing, ...scene.turns?.[index + 1] };
    const { frames, reading } = shot;
    const prompt = reading ? frames[reading.submitted - 1] : null;
    const latest = {
      left: frames.at(-1).left,
      right: right
        ? (frames.findLast((f) => f.right)?.right ?? state.image)
        : undefined,
    };
    const previous = { left: prompt?.left ?? state.left, right: state.image };
    const words =
      typeof pacing.output === "object"
        ? visibleWords(previous, latest, recognize)
        : undefined;
    const timed = pacedFrames(
      shot,
      right || !pacing ? pacing : { ...pacing, revealDelay: 0 },
      words,
    );
    timings.push({
      turn: index + 1,
      view: shot.view,
      start,
      promptWords: reading?.words,
      outputWords: words,
      promptHold: reading ? timed[reading.submitted - 1].seconds : undefined,
      outputHold: timed.at(-1).seconds,
    });
    state.left = latest.left;
    for (const frame of timed) {
      const changed = right && frame.right && state.view !== shot.view;
      if (right && frame.right) {
        state.image = frame.right;
        state.label = names.right;
        state.view = shot.view;
        secondary = null;
      }
      if (dirty || changed) {
        await screen.describe(shot.takeaway, {
          [left]: names.left,
          ...(right ? { [right]: secondary ? null : state.label } : {}),
        });
        dirty = false;
      }
      const images = { ["pane-" + left]: take.image(frame.left) };
      if (right && (first || frame.right))
        images["pane-" + right] = secondary || take.image(state.image);
      target += Math.max(1, frame.seconds * fps);
      const ticks = Math.max(1, Math.round(target) - held);
      held += ticks;
      const swap = first ? scene.transition : changed ? transition : "cut";
      await paint(images, ticks, swap, first ? undefined : right);
      first = false;
    }
    cues.push({ start, end: now(), caption: shot.takeaway });
  }
  (take.completed ??= new Set()).add(scene.chapter);
  if (scene.recap) {
    const start = now();
    const caption = scene.caption || scene.title;
    await screen.describe(caption, { [left]: leftLabel, [right]: null });
    await paintRecap(scene, fps, panel, paint, right);
    cues.push({ start, end: now(), caption });
  }
  return timings;
}
// Capture the stroke at video-frame intervals. A CSS timer would run at
// screenshot speed, which varies with the load on the recording machine.
async function paintRecap(scene, fps, panel, paint, right) {
  let remaining = Math.max(1, Math.round(scene.recap.seconds * fps));
  let transition = "swap";
  async function emit(image, ticks) {
    await paint({ ["pane-" + right]: image }, ticks, transition, right);
    transition = "cut";
    remaining -= ticks;
  }
  const final = await panel(scene.recap.slide, async (page, snapshot) => {
    const marks = page.locator('svg[data-after="' + scene.chapter + '"]');
    const count = await marks.count();
    if (!count) return;
    const pause = Math.max(1, Math.round(fps * 0.18));
    const frames = Math.min(
      Math.round(fps * 0.4),
      Math.floor((remaining - pause - 1) / count),
    );
    if (frames < 2) return;
    for (let step = 0; step < frames * count; step++) {
      await marks.evaluateAll((nodes, progress) => {
        nodes.forEach((svg, index) => {
          // Slow at the bend, then flick the pen upwards.
          const t = Math.max(0, Math.min(1, progress - index));
          const amount =
            t < 0.4
              ? 0.34 * (1 - (1 - t / 0.4) ** 1.5)
              : 0.34 + 0.66 * ((t - 0.4) / 0.6) ** 1.3;
          svg.querySelector("mask path").style.strokeDashoffset = String(
            1 - amount,
          );
        });
      }, step / frames);
      await emit(await snapshot(), step === 0 ? pause : 1);
    }
    await marks.evaluateAll((nodes) =>
      nodes.forEach((svg) =>
        svg.querySelector("mask path").removeAttribute("style"),
      ),
    );
  });
  await emit(final, remaining);
}
module.exports = { playChapter, paintRecap };
