const fs = require("node:fs");
const { join } = require("node:path");
const { execFileSync } = require("node:child_process");

function workspace(plan, { home, env }) {
  const project = join(home, "project");
  let source;
  if (plan.project) {
    source = require("./source.cjs").prepare(
      home,
      env,
      plan.project,
      plan.base,
    );
    execFileSync("git", ["clone", "-q", "team/project.git", "project"], {
      cwd: home,
      env,
      timeout: 120000,
    });
  } else fs.mkdirSync(project);
  for (const [file, contents] of Object.entries(plan.files || {})) {
    fs.writeFileSync(join(project, file), contents, { flag: "wx" });
  }
  const vars = Object.assign(Object.create(null), plan.variables);
  if (source) {
    vars.revision = source.revision;
    vars.shortRevision = source.revision.slice(0, 7);
  }
  const data = Object.create(null);
  for (const [
    name,
    {
      command: [program, ...args],
      format = "text",
    },
  ] of Object.entries(plan.data || {})) {
    const value = execFileSync(program, args, {
      env,
      cwd: project,
      encoding: "utf8",
      timeout: 30000,
      maxBuffer: 64 * 1024 * 1024,
    });
    if (format === "json") data[name] = JSON.parse(value);
    else if (format === "paths") {
      data[name] = value.split("\0").filter(Boolean);
      vars[name + "Count"] = data[name].length;
    } else vars[name] = value.trim();
  }
  return { project, source, vars, data };
}
module.exports = { workspace };
