const { interpolate } = require("./plan.cjs");

async function runStep(step, ctx, snapshot) {
  const { panes, vars } = ctx;
  if (step.when) {
    if (!Object.hasOwn(vars, step.when.variable))
      throw Error("Unknown condition variable " + step.when.variable);
    if (vars[step.when.variable] !== step.when.equals) return false;
  }
  if (step.parallel) {
    // Only photograph the settled group. Parallel typing must not interleave frame writes.
    await Promise.all(
      step.parallel.map((action) => runStep(action, ctx, async () => {})),
    );
    return true;
  }
  const action = interpolate(step, vars);
  const pane = panes[action.pane];
  if (action.expect || action.capture) {
    const spec = action.capture;
    const text = pane.text
      ? pane.text()
      : await pane.page
          .locator(spec?.selector || "body")
          .innerText({ timeout: (action.timeout ?? 30) * 1000 });
    if (spec) {
      const match = new RegExp(spec.pattern, "m").exec(text);
      if (!match)
        throw Error("Capture failed on " + action.pane + ": " + spec.as);
      vars[spec.as] = match[1] ?? match[0];
    } else if (!text.includes(action.expect))
      throw Error("Missing expected text on " + action.pane);
    return false;
  }
  await pane.perform(action, snapshot);
  return true;
}
module.exports = { runStep };
