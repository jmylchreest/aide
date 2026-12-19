const assert = require("node:assert/strict");
const { join, resolve } = require("node:path");
const { repositoryPath, validateRef } = require("./source.cjs");

const transitions = new Set(["cut", "fade", "slide"]);
const actions = {
  terminal: ["script", "run", "type", "key", "waitFor"],
  browser: ["script", "goto", "click", "fill", "press", "scroll", "waitFor"],
};
const positive = (n) => Number.isFinite(n) && n > 0;
const text = (value) => typeof value === "string" && value.trim().length > 0;

function validate({ panes, scenes, checks }) {
  assert(Array.isArray(scenes) && scenes.length, "Expected at least one scene");
  for (const [id, type] of Object.entries(panes)) {
    assert(
      /^[a-z][\w-]*$/i.test(id) && Object.hasOwn(actions, type),
      "Invalid pane " + id,
    );
  }
  for (const scene of scenes) {
    const { title, layout, steps, transition = "cut", hold = 2 } = scene;
    assert(
      text(title) && positive(hold),
      "Each scene needs a title and a positive hold",
    );
    assert(transitions.has(transition), "Unknown transition in " + title);
    assert(
      Array.isArray(layout) &&
        layout.length &&
        layout.every((row) => Array.isArray(row) && row.length),
      "Use rows of pane names in " + title,
    );
    const ids = layout.flat();
    assert(
      ids.length === new Set(ids).size &&
        ids.every((id) => Object.hasOwn(panes, id)),
      "Repeated or unknown pane in " + title,
    );
    assert(Array.isArray(steps), "Missing steps in " + title);
    for (const step of steps) {
      if (Object.hasOwn(step, "check")) {
        assert(
          Object.keys(step).length === 1 &&
            Object.hasOwn(checks, step.check) &&
            typeof checks[step.check] === "function",
          "Unknown check " + step.check,
        );
        continue;
      }
      const {
        pane,
        seconds = 0.5,
        transition: effect = "cut",
        ...command
      } = step;
      assert(transitions.has(effect), "Unknown pane transition for " + pane);
      assert(
        ids.includes(pane),
        "Pane is not visible in " + title + ": " + pane,
      );
      const [[action, value] = []] = Object.entries(command);
      assert(
        Object.keys(command).length === 1 &&
          actions[panes[pane]].includes(action),
        "Invalid action for " + pane,
      );
      assert(positive(seconds), "Invalid frame duration");
      if (action === "script")
        assert(typeof value === "function", "A pane script must be a function");
      else if (action === "fill" || action === "press")
        assert(
          Array.isArray(value) &&
            value.length === 2 &&
            text(value[0]) &&
            typeof value[1] === "string",
          "Expected [selector, value]",
        );
      else if (action === "scroll")
        assert(Number.isFinite(value), "Expected scroll distance in pixels");
      else assert(text(value), "Missing value for " + action);
    }
  }
}

function load(directory, overrides = {}) {
  const base = resolve(directory);
  const config = require(join(base, "config.json"));
  const project = { ...config.project };
  if (overrides.repository) {
    project.repository = repositoryPath(overrides.repository, process.cwd());
    project.ref = "main";
  }
  if (overrides.repository || overrides.ref) delete project.commit;
  if (overrides.ref) project.ref = overrides.ref;
  const plan = {
    ...config,
    project,
    base,
    scenes: require(join(base, "scenario.cjs")),
    checks: require(join(base, "checks.cjs")),
  };
  validate(plan);
  repositoryPath(project.repository, base);
  validateRef(project);
  return plan;
}

module.exports = { validate, load };
