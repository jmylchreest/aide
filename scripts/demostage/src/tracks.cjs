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
  let secondary = scene.aside
    ? await still(
        ctx,
        scene.aside,
        {
          width: sizes[right].width + 2,
          height: sizes[right].height + (plan.branding ? 42 : 40),
        },
        true,
      )
    : null;
  const state = (take.state ??= {});
  const timings = [];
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
    let dirty = true;
    const pacing = { ...ctx.pacing, ...scene.turns?.[index + 1] };
    const { frames, reading } = shot;
    const prompt = reading ? frames[reading.submitted - 1] : null;
    const latest = {
      left: frames.at(-1).left,
      right: frames.findLast((f) => f.right)?.right ?? state.image,
    };
    const previous = { left: prompt?.left ?? state.left, right: state.image };
    const words =
      typeof pacing.output === "object"
        ? visibleWords(previous, latest, recognize)
        : undefined;
    const timed = pacedFrames(shot, pacing, words);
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
      const changed = frame.right && state.view !== shot.view;
      if (frame.right) {
        state.image = frame.right;
        state.label = names.right;
        state.view = shot.view;
        secondary = null;
      }
      if (dirty || changed) {
        await screen.describe(shot.takeaway, {
          [left]: names.left,
          [right]: secondary ? null : state.label,
        });
        dirty = false;
      }
      const images = { ["pane-" + left]: take.image(frame.left) };
      if (first || frame.right)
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
  return timings;
}
module.exports = { playChapter };
