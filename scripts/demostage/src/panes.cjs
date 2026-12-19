const fs = require("node:fs");
const { join } = require("node:path");
const { pathToFileURL } = require("node:url");
const { setTimeout: delay } = require("node:timers/promises");
const display = require("./display.cjs");

const { keystrokes } = require("./typing.cjs");

async function typeText(text, interval, fps, send, snapshot, prompt) {
  for (const { segment, seconds, last } of keystrokes(text, interval, fps)) {
    await send(segment);
    await snapshot(seconds, last ? prompt : undefined);
  }
}

async function browserPane({ browser, project, plan }) {
  const page = await browser.newPage();
  const local = pathToFileURL(project + "/");
  return {
    page,
    resize: (size) => page.setViewportSize(size),
    async capture() {
      await page.evaluate(() => document.fonts.ready);
      return (await page.screenshot({ animations: "disabled" })).toString(
        "base64",
      );
    },
    async perform(step, snapshot) {
      page.setDefaultTimeout((step.timeout ?? 30) * 1000);
      if (step.goto) {
        const url = new URL(step.goto, local);
        if (
          !["http:", "https:"].includes(url.protocol) &&
          !(url.protocol === "file:" && url.href.startsWith(local.href))
        )
          throw Error("Expected an HTTP URL or project file");
        const response = await page.goto(url.href, {
          waitUntil: "domcontentloaded",
        });
        if (response && !response.ok())
          throw Error("Navigation failed with HTTP " + response.status());
      } else if (step.click) await page.locator(step.click).click();
      else if (step.fill) {
        const [selector, text] = step.fill;
        const field = page.locator(selector);
        // Date, number and similar controls may reject partial values.
        const editable = await field.evaluate(
          (el) =>
            el.isContentEditable ||
            el.tagName === "TEXTAREA" ||
            (el.tagName === "INPUT" &&
              ["text", "email", "search", "url", "tel"].includes(el.type)),
        );
        if (!editable) return field.fill(text);
        await field.fill("");
        await typeText(
          text,
          step.typing,
          plan?.output.fps,
          (letter) => field.pressSequentially(letter),
          snapshot,
        );
      } else if (step.press)
        await page.locator(step.press[0]).press(step.press[1]);
      else if (step.waitFor)
        await page.locator(step.waitFor).waitFor({ state: "visible" });
      else
        await page.evaluate(
          (y) => window.scrollBy({ top: y, behavior: "instant" }),
          step.scroll,
        );
    },
  };
}

async function until(test, label, timeout = 30) {
  const deadline = Date.now() + timeout * 1000;
  while (Date.now() < deadline) {
    if (test()) return;
    await delay(100);
  }
  throw Error("Timed out waiting for " + label);
}

async function terminalPane({ home, env, children, project, plan }, id) {
  const dir = join(home, "pane-" + id);
  fs.mkdirSync(dir);
  const { remote, capture } = await display(
    dir,
    env,
    children,
    project,
    plan.output,
  );
  const status = join(dir, ".status");
  const ready = () => fs.existsSync(status) && fs.statSync(status).size > 0;
  await until(ready, "Bash prompt");
  let size;
  const text = () => remote("get-text");
  return {
    text,
    async resize(next) {
      if (size?.width === next.width && size.height === next.height) return;
      size = next;
      remote(
        "resize-os-window",
        "--unit=pixels",
        "--width=" + size.width,
        "--height=" + size.height,
      );
      await delay(180);
    },
    capture: () => capture(size),
    async perform(step, snapshot) {
      if (step.waitFor)
        return until(
          () => text().includes(step.waitFor),
          "terminal text",
          step.timeout,
        );
      if (step.paste) {
        remote("send-text", step.paste);
        await delay(100);
        return;
      }
      if (step.key) {
        remote("send-key", step.key);
        await delay(120);
        return;
      }
      await typeText(
        step.run ?? step.type,
        step.typing,
        plan.output.fps,
        async (letter) => {
          remote("send-text", letter);
          await delay(50);
        },
        snapshot,
        step.run,
      );
      if (step.run) {
        // A prompt marker also occurs in ordinary output. Bash writes the exit status
        // out of band so neither the marker nor the check appears in the recording.
        fs.rmSync(status, { force: true });
        remote("send-key", "enter");
        await until(ready, "command completion", step.timeout);
        const code = fs.readFileSync(status, "utf8");
        if (code !== "0")
          throw Error(id + " command exited with status " + code);
        await delay(100);
      }
    },
  };
}
async function slidePane(ctx) {
  const pane = await browserPane(ctx);
  return {
    ...pane,
    async perform(step) {
      if (!step.show) return pane.perform(step);
      const slide = require("./plan.cjs").interpolate(
        ctx.plan.slides[step.show],
        ctx.vars,
      );
      await require("./slide.cjs").render(
        pane.page,
        slide,
        ctx.plan.theme,
        ctx.data,
        ctx.plan.branding,
      );
    },
  };
}
module.exports = {
  terminal: terminalPane,
  browser: browserPane,
  slide: slidePane,
};
