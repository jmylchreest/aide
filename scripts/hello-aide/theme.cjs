const { readFileSync } = require("node:fs");
const { join } = require("node:path");
const root = join(__dirname, "../..");
const shared = join(root, "docs/themes/shared");
const fonts = join(root, "contrib/fonts");

// Use the website's own glyphs and painter. Encode one cycle independently
// so the wordmark keeps moving while a terminal frame is held for reading.
module.exports = async function theme(stage, home) {
  const css = readFileSync(join(shared, "site-fonts.css"), "utf8").replace(
    /url\("([^"]+)"\)/g,
    (_, file) => {
      const path = file.startsWith("AIDE")
        ? join(fonts, "woff2", file)
        : join(shared, file);
      return (
        "url(data:font/woff2;base64," +
        readFileSync(path).toString("base64") +
        ")"
      );
    },
  );
  await stage.addStyleTag({
    path: join(root, "docs/themes/console/style.css"),
  });
  await stage.addStyleTag({
    content:
      css +
      `
  body {background:var(--bg);color:var(--ink)}
  body nav,body label {font-family:var(--code-face)}
  body nav {background:var(--surface);color:var(--ink)}
  body article {border-color:var(--case)}
  body footer {color:var(--ink)}
  body i {background:var(--accent)}
  body header {border-color:var(--case)}
  header::before {content:"";width:84px}
  `,
  });
  await stage.evaluate(async () => {
    document.body.className = "console dark site-type type-dots";
    await Promise.all(
      ["AIDE Dots Soft", "Source Sans 3", "Red Hat Mono"].map((name) =>
        document.fonts.load('700 35px "' + name + '"'),
      ),
    );
  });
  const logo = await stage.context().browser().newPage();
  await logo.setViewportSize({ width: 84, height: 36 });
  await logo.setContent(
    '<style>body{margin:0;display:grid;place-items:center;height:100vh;background:#1e1c1b}svg{width:80px}</style><svg data-look="soft"></svg>',
  );
  await logo.addStyleTag({ path: join(fonts, "prism.css") });
  await logo.evaluate(
    async ({ src, font }) => {
      const { draw, createPainter } = await import(src);
      const dots = draw(document.querySelector("svg"), "AIDE", font);
      window.paint = createPainter(dots, {
        palette: [
          "#f49022",
          "#fff76a",
          "#a4d67b",
          "#7cfce4",
          "#70bdf5",
          "#9b78ff",
          "#ff5487",
        ],
        cycleMs: 3500,
        direction: "scatter",
        jitter: 0.75,
      });
    },
    {
      src:
        "data:text/javascript;base64," +
        readFileSync(join(fonts, "prism.js")).toString("base64"),
      font: JSON.parse(readFileSync(join(fonts, "aide-dots.json"))),
    },
  );
  for (let n = 0; n < 42; n++) {
    await logo.evaluate((n) => window.paint((n * 1000) / 12), n);
    await logo.screenshot({ path: join(home, "logo-" + n + ".png") });
  }
  await logo.close();
  return css;
};
