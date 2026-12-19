const { execFileSync } = require("node:child_process");
const { readFileSync, mkdtempSync, readdirSync } = require("node:fs");
const { join, resolve } = require("node:path");
const { render } = require("./slide.cjs");
const { interpolate } = require("./plan.cjs");

async function still(ctx, slide, size, bare, animate) {
  const { browser, plan, vars, data } = ctx;
  const page = await browser.newPage({ viewport: size });
  try {
    const theme = { ...plan.theme };
    if (bare) theme.surface = theme.background || "#161513";
    await render(
      page,
      interpolate(plan.slides[slide], vars),
      theme,
      data,
      plan.branding,
      ctx.take?.completed,
    );
    const snapshot = async () => (await page.screenshot()).toString("base64");
    if (animate) await animate(page, snapshot);
    return await snapshot();
  } finally {
    await page.close();
  }
}

async function staticPane(ctx, id) {
  let image, size;
  const spec = ctx.plan.panes[id];
  async function show(slide) {
    image = await still(ctx, slide, size, spec.frame !== true);
  }
  return {
    async resize(next) {
      size = next;
      await show(spec.slide);
    },
    perform: (step) => show(step.show),
    capture: () => image,
  };
}

// Decode with FFmpeg so browser codec availability and wall time do not affect playback.
function videoFrames(ctx, spec, { width, height }) {
  const dir = mkdtempSync(join(ctx.home, "video-"));
  const fps = ctx.plan.output.fps;
  const { crop } = spec;
  const filters = ["fps=" + fps];
  if (crop)
    filters.push(
      `crop=${crop.width}:${crop.height}:${crop.x}:${crop.y}:exact=1`,
    );
  filters.push(
    `scale=${width}:${height}:force_original_aspect_ratio=decrease`,
    `pad=${width}:${height}:(ow-iw)/2:(oh-ih)/2:color=${ctx.plan.theme?.background || "#161513"}`,
  );
  execFileSync(
    "ffmpeg",
    [
      "-v",
      "error",
      "-nostdin",
      "-ss",
      String(spec.start ?? 0),
      "-i",
      resolve(ctx.plan.base, spec.src),
      "-t",
      String(spec.duration),
      "-vf",
      filters.join(","),
      "-an",
      "%08d.png",
    ],
    { cwd: dir, env: ctx.env },
  );
  const files = readdirSync(dir).sort();
  if (!files.length) throw Error("No frames in requested video range");
  return files.map((file) => () => readFileSync(join(dir, file), "base64"));
}
module.exports = { still, staticPane, videoFrames };
