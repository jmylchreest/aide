const fs = require("fs"),
  { execFileSync } = require("child_process"),
  yaml = require("yaml");
const d = process.env.OUT + "/04-natural/";
// Fixed edit decisions for the published take. Never use them to direct the workers.
const trace = fs
  .readFileSync(d + "trace.jsonl", "utf8")
  .trim()
  .split("\n")
  .map(JSON.parse);
if (
  !trace[86]?.t.includes("1794d1b") ||
  !trace[62]?.body.includes("10 of 10 tasks done")
)
  throw Error(
    "This cut list is specific to the reviewed December take. Review the new trace and update the frame selections first.",
  );
const intro = JSON.parse(fs.readFileSync(d + "intro.json"));
const plan = yaml.parse(
  fs.readFileSync(__dirname + "/daily-report.yaml", "utf8"),
);
const titles = plan.scenes.map((s) => s.title);
const events = [];
plan.scenes[1].columns = [2, 1];
function frame(name, filter) {
  let buf = execFileSync("ffmpeg", [
    "-loglevel",
    "error",
    "-i",
    name,
    ...(filter ? ["-vf", filter] : []),
    "-f",
    "image2pipe",
    "-vcodec",
    "png",
    "-",
  ]);
  let id = require("crypto").createHash("sha256").update(buf).digest("hex");
  fs.writeFileSync(d + "images/" + id + ".png", buf);
  return id;
}
function scene(i, view, takeaway, frames) {
  plan.scenes[i].title = titles[i];
  events.push({ view, title: titles[i], takeaway, frames });
}
function end(i) {
  events.push({ chapter: plan.scenes[i].chapter, title: titles[i] });
}
const cli = (i, seconds) => [{ left: trace[i].left, seconds }];
scene(0, "cli", "Ask Codex to use AIDE Swarm for one day of orders.", intro);
scene(
  0,
  "cli",
  "One worker checks the rows. The other calculates net sales by currency.",
  cli(10, 6),
);
end(0);
for (const [i, t] of [
  [
    23,
    "The validation worker starts testing while the totals worker is still designing.",
  ],
  [39, "Validation moves into development. Totals is writing tests."],
]) {
  const { left, right } = trace[i];
  scene(1, "pair", t, [{ left, right, seconds: 5 }]);
}
end(1);
for (const [i, t] of [
  [43, "Both workers now have tests."],
  [46, "Totals moves ahead to verification."],
  [53, "Totals finishes first. Validation is still checking its code."],
  [62, "All ten tasks are complete. The branches still need to be merged."],
]) {
  scene(2, "web", t, [
    {
      left: frame(
        d + "images/" + trace[i].right + ".png",
        "crop=712:350:200:326",
      ),
      seconds: 4.5,
    },
  ]);
}
end(2);
scene(3, "cli", "Codex checks both branches before merging them.", cli(71, 5));
scene(
  3,
  "proof",
  "Git shows both merges on feature/daily-report. All nine tests pass.",
  [{ left: frame(d + "proof.png"), seconds: 8 }],
);
scene(
  3,
  "integration",
  "AIDE verifies both worker commits against the feature branch.",
  [{ left: frame(d + "integration.png", "crop=1130:550:404:232"), seconds: 7 }],
);
end(3);
scene(
  4,
  "cli",
  "Codex confirms the local merge and the test result.",
  cli(81, 4.5),
);
scene(
  4,
  "cli",
  "Four orders count. One duplicate and one invalid amount are skipped. Net sales are £100 and €45.",
  cli(86, 10),
);
end(4);
fs.writeFileSync(d + "film.yaml", yaml.stringify(plan));
fs.writeFileSync(
  d + "events.jsonl",
  events.map((e) => JSON.stringify(e)).join("\n") + "\n",
);
fs.writeFileSync(
  d + "complete.json",
  JSON.stringify({
    name: plan.capture.name,
    chapters: plan.scenes.map((s) => [s.chapter, s.title]),
  }),
);
