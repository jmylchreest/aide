#!/usr/bin/env node
// Exercise one checkpoint without launching the producer or sending a follow-up.
const { parseArgs } = require("node:util");
const { load } = require("./plan.cjs");
const { decide, follow } = require("./director.cjs");
async function main() {
  const { values, positionals } = parseArgs({
    allowPositionals: true,
    options: { model: { type: "string" } },
  });
  const [file, name] = positionals;
  if (positionals.length !== 2 || values.model?.trim() === "")
    throw Error(
      "Usage: node src/decide.cjs scenario.yaml checkpoint [--model NAME] < answer.txt",
    );
  const { director } = load(file);
  if (!director || !Object.hasOwn(director.checkpoints, name))
    throw Error("Unknown Director checkpoint");
  if (values.model) director.model = values.model;
  const point = director.checkpoints[name];
  process.stdin.setEncoding("utf8");
  let answer = "";
  for await (const chunk of process.stdin)
    answer = (answer + chunk).slice(-16384);
  const event = await decide(director, point, answer);
  console.log(
    JSON.stringify({
      provider: director.provider ?? "local",
      model: director.model,
      ...event,
      proposed: follow("guided", point, event),
    }),
  );
  if (event.status !== "ok") process.exitCode = 1;
}
main().catch((error) => {
  console.error(error.message);
  process.exitCode = 1;
});
