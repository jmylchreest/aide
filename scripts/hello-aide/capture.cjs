// Keep only displayed pixels and the timeline. A renderer can recompose a
// successful live session without replaying model calls or retaining profiles.
const fs = require("node:fs");
const { join } = require("node:path");
const { createHash } = require("node:crypto");

module.exports = function capture(directory) {
  const images = join(directory, "images");
  fs.mkdirSync(images);
  const events = join(directory, "events.jsonl");
  const saved = new Set();
  function save(data) {
    if (!data) return null;
    const id = createHash("sha256").update(data).digest("hex");
    if (!saved.has(id)) {
      fs.writeFileSync(join(images, id + ".png"), data, "base64");
      saved.add(id);
    }
    return id;
  }
  let last;
  function write(event) {
    fs.appendFileSync(events, JSON.stringify(event) + "\n");
  }
  return {
    shot({ title, route, takeaway, shots, revealAt, reading, image, prompt }) {
      const frames = shots.map(([terminal, seconds, dashboard], position) => {
        last = terminal;
        return {
          left: save(terminal),
          seconds,
          right: save(dashboard || (position === revealAt ? image : null)),
        };
      });
      const view = route.split("/").at(-1) || "report";
      write({ title, view, takeaway, reading, frames, prompt });
    },
    terminal: () => last,
    finish: (chapter, title) => write({ chapter, title }),
  };
};
