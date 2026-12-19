const { readFileSync } = require("node:fs");
const { join } = require("node:path");
const root = join(__dirname, "../../..");
const fonts = join(root, "contrib/fonts");
const shared = join(root, "docs/themes/shared");
function faces() {
  return [
    ["AIDE Dots Soft", join(fonts, "woff2/AIDEDotsSoft-Bold.woff2"), "700"],
    [
      "Source Sans 3",
      join(shared, "source-sans-3-latin-wght-normal.woff2"),
      "200 900",
    ],
    [
      "Red Hat Mono",
      join(shared, "red-hat-mono-latin-wght-normal.woff2"),
      "300 700",
    ],
  ]
    .map(
      ([name, path, weight]) =>
        '@font-face{font-family:"' +
        name +
        '";font-weight:' +
        weight +
        ";src:url(data:font/woff2;base64," +
        readFileSync(path).toString("base64") +
        ")}",
    )
    .join("\n");
}
function styles(surface) {
  return (
    faces() + readFileSync(join(__dirname, "aide-" + surface + ".css"), "utf8")
  );
}
async function install(stage, home, output, background) {
  await stage.evaluate(async () => {
    await Promise.all(
      ["AIDE Dots Soft", "Source Sans 3", "Red Hat Mono"].map((f) =>
        document.fonts.load('700 40px "' + f + '"'),
      ),
    );
  });
  await require("../../hello-aide/theme.cjs").wordmark(stage, home, {
    width: 106,
    height: 46,
    glyphWidth: 100,
    fps: output.fps,
    background,
  });
}
module.exports = { install, styles, overlay: { x: 24, y: 17 } };
