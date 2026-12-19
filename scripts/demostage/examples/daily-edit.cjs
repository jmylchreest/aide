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
const final = trace.findLast(
  (a) =>
    a.body.includes("Reported checks passed") &&
    a.body.includes("10 of 10 tasks done") &&
    (a.body.match(/On feature\/daily-report/g) || []).length === 2,
);
if (
  !final?.parent ||
  !final.body.includes(final.parent) ||
  !final.body.includes("bdce0a9") ||
  !final.t.includes("100.00")
)
  throw Error(
    "Review the new take and confirm both branches before selecting frames",
  );
function board(i) {
  const a = trace[i];
  if (a.parent !== final.parent || !a.body.includes(final.parent))
    throw Error("Session changed during recording");
  return a;
}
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
  cli(9, 6),
);
end(0);
for (const [i, t] of [
  [39, "Codex starts one worker for CSV validation and one for the report."],
  [
    44,
    "A duplicate and an invalid amount should leave £100 and €45 in net sales.",
  ],
]) {
  const { left, right } = board(i);
  scene(1, "pair", t, [{ left, right, seconds: 6 }]);
}
end(1);
for (const [i, t] of [
  [54, "Each worker is implementing its part of the report."],
  [63, "Both have reached verification."],
  [
    67,
    "Reporting moves on to documentation while validation finishes checking the CSV reader.",
  ],
  [72, "All ten tasks are done. Are both commits on the feature branch yet?"],
]) {
  const a = board(i);
  if (!a.wide) throw Error("Expected wide session view");
  scene(2, "web", t, [
    {
      left: frame(d + "images/" + a.right + ".png", "crop=1188:568:404:48"),
      seconds: 5,
    },
  ]);
}
end(2);
scene(
  3,
  "cli",
  "Codex checks both workers’ changes before integrating them.",
  cli(81, 6),
);
scene(
  3,
  "integration",
  "AIDE has both worker commits. Git has yet to confirm them on the branch.",
  [
    {
      left: frame(
        d + "images/" + board(84).right + ".png",
        "crop=1190:760:404:58",
      ),
      seconds: 6,
    },
  ],
);
scene(
  3,
  "proof",
  "Git shows both contributions on feature/daily-report. The combined tests pass.",
  [{ left: frame(d + "proof.png"), seconds: 8 }],
);
scene(
  3,
  "integration",
  "The same session now shows all ten tasks, both commits and the test result.",
  [
    {
      left: frame(d + "images/" + final.right + ".png", "crop=1190:760:404:58"),
      seconds: 9,
    },
  ],
);
end(3);
scene(4, "cli", "Codex reports the results on the feature branch.", cli(94, 5));
scene(
  4,
  "cli",
  "Four orders count. One duplicate and one invalid amount are skipped. Net sales are £100 and €45.",
  [{ left: final.left, seconds: 10 }],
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
