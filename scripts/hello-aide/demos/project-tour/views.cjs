const { execFileSync } = require("node:child_process");
const { extname } = require("node:path");

// Draw both summaries from the checkout. No repository-specific build or web server is needed.
function summary(title, group) {
  return async function ({ pane, project, env }) {
    const files = execFileSync("git", ["ls-files", "-z"], {
      cwd: project,
      env,
      encoding: "utf8",
      maxBuffer: 64 * 1024 * 1024,
    })
      .split("\0")
      .filter(Boolean);
    const counts = new Map();
    for (const file of files) {
      const key = group(file);
      counts.set(key, (counts.get(key) || 0) + 1);
    }
    const entries = [...counts].sort((a, b) => b[1] - a[1]).slice(0, 12);
    await pane.page.setContent(`<!doctype html>
 <style>
 body{background:#171918;color:#fcf4e5;font:20px system-ui;margin:24px 30px}
 header{display:flex;align-items:center;justify-content:space-between;margin-bottom:21px}
 h1{margin:0;font-size:28px;font-weight:600}
 span{color:#abc0cd;font:17px monospace}
 div{display:grid;grid-template-columns:22% 1fr 12%;gap:15px;align-items:center;height:48px}
 label,strong{font:18px monospace;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
 strong{text-align:right}meter{width:100%;height:20px}
 meter::-webkit-meter-bar{border:none;background:#353936;border-radius:3px}
 meter::-webkit-meter-optimum-value{background:#7cfce4;border-radius:3px}
 </style>
 <header><h1></h1><span></span></header>`);
    await pane.page.evaluate(
      ({ entries, title, total }) => {
        document.querySelector("h1").textContent = title;
        document.querySelector("span").textContent = total + " tracked files";
        for (const [key, count] of entries) {
          const row = document.createElement("div");
          const label = document.createElement("label");
          label.textContent = key;
          const bar = document.createElement("meter");
          bar.max = entries[0][1];
          bar.value = count;
          const value = document.createElement("strong");
          value.textContent = count;
          row.append(label, bar, value);
          document.body.append(row);
        }
      },
      { entries, title, total: files.length },
    );
  };
}

module.exports = {
  folders: summary("Files by directory", (file) =>
    file.includes("/") ? file.split("/")[0] + "/" : "Root",
  ),
  extensions: summary(
    "Files by extension",
    (file) => extname(file) || "No extension",
  ),
};
