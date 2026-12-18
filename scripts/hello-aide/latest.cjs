const fs = require("node:fs");
const { join } = require("node:path");
const titles = new Map([
  ["demo-1", "Hello AIDE · Full walkthrough"],
  ["demo-2", "Joining an existing project · Investigate a retry bug"],
  ["hooks", "Live injections · Codex and OpenCode"],
  ["rehearsal", "Scripted rehearsal · No model calls"],
]);

function index(root, destination = join(root, "index.html")) {
  const links = [];
  for (const [name, title] of titles) {
    if (!fs.existsSync(join(root, name, "index.html"))) continue;
    links.push(
      `<section><h2>${title}</h2><a href="${name}/hello-aide.mp4">Watch video</a> <a href="${name}/">Browse chapters</a></section>`,
    );
  }
  fs.writeFileSync(
    destination,
    `<!doctype html><meta charset="utf-8">
<meta name="viewport" content="width=device-width"><title>AIDE recordings</title>
<style>body{background:#1e1c1b;color:#fcf4e5;font:18px/1.5 system-ui;max-width:44rem;margin:7vh auto;padding:0 5%}h2{font-size:1.25rem}section{border-top:1px solid #494642;padding:1rem 0 2rem}a{color:#ff9058;display:inline-block;margin-right:1.5rem}a+a{color:#7cfce4}</style>
<h1>AIDE recordings</h1>${links.join("")}`,
  );
}

function checkDirectory(folder) {
  for (const entry of fs.readdirSync(folder, { withFileTypes: true })) {
    if (
      !entry.isFile() ||
      !/^(?:index\.html|decisions\.html|instance\.json|chapters\.txt|hello-aide\.mp4|\d+-[a-z-]+\.(?:mp4|vtt))$/.test(
        entry.name,
      )
    )
      throw Error("Unexpected file in recording folder: " + entry.name);
  }
}

function validateRecording(next) {
  checkDirectory(next);
  const chapters = fs
    .readFileSync(join(next, "chapters.txt"), "utf8")
    .trim()
    .split("\n");
  const files = [
    "index.html",
    "hello-aide.mp4",
    "instance.json",
    "decisions.html",
  ];
  for (const chapter of chapters) {
    const match = /^file '(\d+-[a-z-]+)\.mp4'$/.exec(chapter);
    if (!match) throw Error("Invalid chapter manifest");
    files.push(match[1] + ".mp4", match[1] + ".vtt");
  }
  for (const f of files) {
    const stat = fs.lstatSync(join(next, f));
    if (!stat.isFile() || !stat.size) throw Error("Incomplete recording: " + f);
  }
}

// Stage on the destination filesystem. Keep the last successful take until
// the new render is complete and restore it if switching folders fails.
function publish(out, name, directory = __dirname) {
  if (!titles.has(name)) throw Error("Unknown recording");
  const root = join(directory, "hello-aide-preview");
  fs.mkdirSync(root, { recursive: true });
  const target = join(root, name);
  const temp = fs.mkdtempSync(join(directory, ".publish-"));
  const next = join(temp, "next");
  const previous = join(temp, "previous");
  try {
    fs.cpSync(out, next, { recursive: true });
    validateRecording(next);
    if (fs.existsSync(target)) {
      checkDirectory(target);
      fs.renameSync(target, previous);
    }
    try {
      fs.renameSync(next, target);
      // Leave the old library intact if writing the new index fails.
      const stagedIndex = join(temp, "index.html");
      index(root, stagedIndex);
      fs.renameSync(stagedIndex, join(root, "index.html"));
    } catch (error) {
      if (!fs.existsSync(next)) fs.renameSync(target, next);
      if (fs.existsSync(previous)) fs.renameSync(previous, target);
      throw error;
    }
    fs.rmSync(previous, { recursive: true, force: true });
    return target;
  } finally {
    if (!fs.existsSync(previous))
      fs.rmSync(temp, { recursive: true, force: true });
  }
}
module.exports = publish;

module.exports.index = index;
