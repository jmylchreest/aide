const { join } = require("node:path");
const { chromium } = require("playwright-core");
const { createHash } = require("node:crypto");
const fs = require("node:fs");
const build = join(__dirname, "../../../../aide-web/internal/webdist/build");
// The edit includes measured figures and framing specific to this local take.
const report = fs.readFileSync("report.json");
if (
  createHash("sha256").update(report).digest("hex") !==
  "b3c16c966b5c35fdac91248ceb6862b3501d6cbb26e82e7e1e404facfb546c2e"
)
  throw Error(
    "Different report. Review the prompts, costs, framing and captions before updating this edit.",
  );
(async () => {
  const b = await chromium.launch({ executablePath: process.env.CHROME });
  try {
    const p = await b.newPage({
      viewport: { width: 1380, height: 920 },
      deviceScaleFactor: 1.6,
      timezoneId: "Europe/London",
    });
    p.setDefaultTimeout(5000);
    await p.route("**/*", (r) => {
      const { origin, pathname: path } = new URL(r.request().url());
      if (origin !== "http://localhost") return r.abort();
      if (path.startsWith("/api"))
        return r.fulfill({ json: { instances: [], events: [] } });
      return r.fulfill({
        path: build + (path.startsWith("/_astro/") ? path : "/index.html"),
      });
    });
    await p.goto("http://localhost/instances/usage/sessions");
    await p.locator("input[type=file]").setInputFiles({
      name: "report.json",
      mimeType: "application/json",
      buffer: report,
    });
    await p.locator(".session-row").first().waitFor();
    const panel = p
      .locator(".sessions")
      .filter({ has: p.locator(".session-row,.turn-notebook") });
    async function shot(n) {
      await p.evaluate(() => document.fonts.ready);

      await panel.screenshot({ path: n + ".png" });
    }
    await shot("all");
    for (const host of ["Codex", "OpenCode"]) {
      await p.locator(".session-row").filter({ hasText: host }).click();
      for (let i = 0; i < (host === "Codex" ? 3 : 2); i++) {
        await p.locator(".turn-notebook nav button").nth(i).click();
        const article = p.locator(".turn-notebook article");
        const parts = article.locator(".turn-breakdown");
        const prefix = host + i;
        await parts.first().screenshot({ path: prefix + "requests.png" });
        if (i === 0) {
          await parts.last().screenshot({ path: prefix + "tools.png" });
          if (host === "OpenCode") {
            await article.getByRole("spinbutton").fill("1");
            await parts.last().screenshot({ path: prefix + "estimate.png" });
            await article.getByRole("spinbutton").fill("");
            await panel
              .locator(".reconciliation")
              .screenshot({ path: "total.png" });
          }
        }
        await p
          .locator(".turn-notebook article")
          .screenshot({ path: host + i + "detail.png" });
      }
      await p.getByText("← Sessions", { exact: true }).click();
    }
  } finally {
    await b.close();
  }
})();
