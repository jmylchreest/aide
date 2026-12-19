const { execFileSync } = require("node:child_process");
const { join, isAbsolute } = require("node:path");

module.exports = function resolveRelease(home) {
  const release =
    process.env.AIDE_RELEASE ||
    execFileSync("bash", [join(__dirname, "release.sh")], {
      cwd: home,
      encoding: "utf8",
    }).trim();
  if (!isAbsolute(release))
    throw Error("Expected an absolute AIDE_RELEASE path");
  return release;
};
