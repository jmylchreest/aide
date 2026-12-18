const assert = require("node:assert/strict");
module.exports = async function tail(page, route, version) {
  await page.goto(route, { waitUntil: "domcontentloaded" });
  await page
    .getByText("v" + version, { exact: true })
    .first()
    .waitFor({ timeout: 8000 });
  await page
    .getByText("Loading...", { exact: true })
    .first()
    .waitFor({ state: "hidden" });
  const heading = page.locator("h2").filter({ hasText: "Injections" }).first();
  const count = async () =>
    Number((await heading.innerText()).match(/(\d+) events/)[1]);
  await page.getByRole("button", { name: "Tail", exact: true }).click();
  await heading.getByText(/stream: open/).waitFor({ timeout: 12000 });
  const initial = await count();
  const frame = async () => (await page.screenshot()).toString("base64");
  return {
    frame,
    async finish() {
      for (let i = 0; i < 24 && (await count()) <= initial; i++)
        await page.waitForTimeout(250);
      const latest = await count();
      console.log("Live injection stream", initial, "→", latest);
      assert(
        latest > initial,
        "No new AIDE Web injection events during this turn",
      );
      return frame();
    },
  };
};
