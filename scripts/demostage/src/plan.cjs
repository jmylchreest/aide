const { readFileSync } = require("node:fs");
const { resolve, dirname } = require("node:path");
const YAML = require("yaml");
const Ajv = require("ajv");
const { repositoryPath, validateRef } = require("./source.cjs");
const validate = new Ajv({ allowUnionTypes: true }).compile(
  require("./schema.cjs"),
);
const actions = {
  terminal: ["run", "type", "paste", "key", "waitFor", "capture", "expect"],
  browser: [
    "goto",
    "fill",
    "press",
    "click",
    "scroll",
    "waitFor",
    "capture",
    "expect",
  ],
  static: ["show"],
  slide: ["show", "scroll", "expect", "capture", "waitFor"],
};
function checkPacing(pacing) {
  for (const key of ["prompt", "output"]) {
    const rule = pacing?.[key];
    if (typeof rule === "object" && (rule.min ?? 0) > (rule.max ?? 6))
      throw Error("Minimum reading time exceeds maximum");
  }
}
function parse(yaml) {
  const plan = YAML.parse(yaml, { maxAliasCount: 50 });
  if (!validate(plan))
    throw Error(
      validate.errors
        .slice(0, 3)
        .map(
          (e) =>
            (e.instancePath || "/") +
            " " +
            e.message +
            (e.params.additionalProperty
              ? " " + e.params.additionalProperty
              : ""),
        )
        .join("\n"),
    );
  for (const [key, slide] of Object.entries(plan.slides || {})) {
    for (const { box, values, groupBy } of slide.components) {
      if (
        box &&
        (!box.width ||
          !box.height ||
          box.x + box.width > 100 ||
          box.y + box.height > 100)
      )
        throw Error("Invalid component placement in " + key);
      if (typeof values === "string") {
        const format = plan.data?.[values]?.format;
        if (!format) throw Error("Unknown dataset " + values);
        if (format !== (groupBy ? "paths" : "json"))
          throw Error("Wrong dataset format for " + values);
      } else if (groupBy) throw Error("Grouping needs a paths dataset");
    }
  }
  checkPacing(plan.pacing);
  for (const pane of Object.values(plan.panes)) {
    if (pane.type === "static" && !Object.hasOwn(plan.slides || {}, pane.slide))
      throw Error("Unknown static slide " + pane.slide);
  }
  const chapters = plan.scenes
    .filter((scene) => scene.chapter)
    .map((scene) => scene.chapter);
  if (
    plan.capture &&
    (!chapters.length || new Set(chapters).size !== chapters.length)
  )
    throw Error("A capture needs unique chapters");
  for (const [name, slide] of Object.entries(plan.slides ?? {})) {
    for (const part of slide.components) {
      for (const item of part.items ?? []) {
        if (item.evidence && (!plan.director || !item.after))
          throw Error("Evidence needs a Director and an after chapter");
        if (!item.after) continue;
        if (!plan.capture || !chapters.includes(item.after))
          throw Error("Unknown reveal chapter " + item.after);
        if (
          item.evidence &&
          !plan.scenes.some(
            (s) => s.chapter === item.after && s.recap?.slide === name,
          )
        )
          throw Error("Evidence needs a known slide recap in " + item.after);
        if (item.done !== undefined)
          throw Error("Choose done or after for a checklist item");
      }
    }
  }
  for (const scene of plan.scenes) {
    checkPacing(scene.pacing);
    if (scene.turns && !scene.chapter)
      throw Error("Turn overrides require a captured chapter");
    for (const turn of Object.values(scene.turns || {})) checkPacing(turn);

    if (
      scene.columns &&
      scene.layout.some((row) => row.length !== scene.columns.length)
    )
      throw Error("Column weights must match every row");
    const ids = scene.layout.flat();
    if (
      new Set(ids).size !== ids.length ||
      ids.some((k) => !Object.hasOwn(plan.panes, k))
    )
      throw Error(scene.title + ": repeated or unknown pane");
    const tracks = ids.filter((id) => plan.panes[id] === "track");
    if (
      scene.recap &&
      (!scene.chapter || !Object.hasOwn(plan.slides ?? {}, scene.recap.slide))
    )
      throw Error("A recap needs a captured chapter and a known slide");
    if (scene.aside && !scene.chapter)
      throw Error("An aside requires a captured chapter");
    if (scene.chapter || tracks.length) {
      if (
        !scene.chapter ||
        !plan.capture ||
        tracks.length !== ids.length ||
        ![1, 2].includes(ids.length) ||
        scene.steps.length
      )
        throw Error(
          "A captured chapter needs one or two track panes and no manual steps",
        );
      if (ids.length === 1 && (scene.aside || scene.recap))
        throw Error("Side panels need a second track");
      if (scene.aside && !Object.hasOwn(plan.slides || {}, scene.aside))
        throw Error("Unknown aside slide");
    }
    const videos = ids.filter((id) => plan.panes[id].type === "video");
    if (
      videos.length &&
      (videos.length !== 1 ||
        scene.steps.length ||
        ids.some((id) => !["static", "video"].includes(plan.panes[id].type)))
    )
      throw Error("Use one video with static panels and no steps");
    for (const step of scene.steps) {
      checkPacing(step.pacing);
      if (step.parallel && step.pacing?.prompt !== undefined)
        throw Error(
          "Set output timing on parallel groups. Split prompts into sequential steps to pause before submission.",
        );
      if (step.pause || step.read) continue;
      const group = step.parallel || [step];
      if (new Set(group.map((a) => a.pane)).size !== group.length)
        throw Error("Parallel actions require distinct panes");
      for (const a of group) {
        if (!ids.includes(a.pane))
          throw Error("Pane is not visible: " + a.pane);
        const type = plan.panes[a.pane].type ?? plan.panes[a.pane];
        if (!actions[type]?.some((k) => Object.hasOwn(a, k)))
          throw Error("Incompatible action for " + a.pane);
        if (a.show && !Object.hasOwn(plan.slides || {}, a.show))
          throw Error("Unknown slide " + a.show);
        if (a.typing && ((!a.type && !a.run && !a.fill) || step.parallel))
          throw Error(
            "Typing duration requires a sequential run, type or fill step",
          );
        if (a.capture) {
          if (a.capture.selector && type === "terminal")
            throw Error("Terminal captures have no selector");
          new RegExp(a.capture.pattern, "m");
        }
        if (
          step.parallel &&
          (a.seconds || a.transition || a.capture || a.pacing)
        )
          throw Error(
            "Put timing on the parallel group and capture afterwards",
          );
      }
    }
  }
  return plan;
}

function load(file, options = {}) {
  const base = dirname(resolve(file));
  const plan = parse(readFileSync(file, "utf8"));
  if (plan.branding) require("./brand.cjs").presetPath(plan.branding);
  if (options.repository)
    plan.project = {
      repository: repositoryPath(options.repository, process.cwd()),
    };
  if (options.ref) {
    if (!plan.project) throw Error("--ref requires a repository");
    plan.project.ref = options.ref;
    delete plan.project.commit;
  }
  if (plan.project) {
    validateRef(plan.project);
    repositoryPath(plan.project.repository, base);
  }
  return {
    ...plan,
    base,
    output: { width: 1920, height: 1080, fps: 12, ...plan.output },
  };
}

function interpolate(value, vars) {
  if (typeof value === "string")
    return value.replace(/{{\s*([a-zA-Z][\w-]*)\s*}}/g, (_, name) => {
      if (!Object.hasOwn(vars, name)) throw Error("Unknown variable " + name);
      return String(vars[name]);
    });
  if (Array.isArray(value)) return value.map((item) => interpolate(item, vars));
  if (value && typeof value === "object")
    return Object.fromEntries(
      Object.entries(value).map(([k, v]) => [k, interpolate(v, vars)]),
    );
  return value;
}
module.exports = { parse, load, interpolate };
