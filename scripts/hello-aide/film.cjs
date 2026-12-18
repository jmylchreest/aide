const { chromium } = require("playwright-core");
const { writeFileSync, readFileSync } = require("node:fs");
const { execFileSync } = require("node:child_process");
const { join } = require("node:path");

module.exports = async function film(
  home,
  out,
  env,
  turn,
  version,
  children,
  total,
  repoName = "hello-aide",
) {
  const label =
    repoName === "aide" ? "Joining an existing project" : "Hello AIDE";
  const browser = await chromium.launch({
    env,
    executablePath: process.env.CHROME,
  });
  children.push(() => browser.close());
  const stage = await browser.newPage({
    viewport: { width: 1920, height: 1080 },
  });
  const page = await browser.newPage({ viewport: { width: 926, height: 914 } });
  await stage.setContent(readFileSync(join(__dirname, "stage.html"), "utf8"));
  const fonts = await require("./theme.cjs")(stage, home);
  if (turn) {
    await stage.evaluate((repo) => {
      document.querySelector("article").innerHTML =
        "<nav><i></i>Codex CLI   /   " + repo + '</nav><img id="terminal">';
    }, repoName);
  }
  const chapters = [];
  const clips = [];
  let frames = [],
    captions = [],
    elapsed = 0,
    image;
  const stamp = (ms) => new Date(ms).toISOString().slice(11, 23);

  async function shot(
    title,
    route,
    question,
    command,
    result,
    takeaway,
    filter = "",
    guest,
  ) {
    const number = chapters.length + 1;
    if (!frames.length) {
      await stage.evaluate((args) => window.showChapter(args), {
        number,
        total,
      });
    }
    if (turn && number === 1 && !frames.length) {
      const text =
        "All terminal and browser footage was captured live in an isolated environment.";
      await stage.evaluate((text) => {
        const card = document.createElement("div");
        card.id = "opening";
        card.style.cssText =
          "position:fixed;inset:0;background:var(--bg);display:grid;place-content:center;text-align:center;font-size:50px;line-height:1.35;z-index:10";
        card.innerText = text.replace("live in", "\nlive in");
        document.body.append(card);
      }, text);
      await stage.screenshot({ path: join(home, "opening.png") });
      await stage.evaluate(() => document.querySelector("#opening").remove());
      frames.push("file 'opening.png'\nduration 4");
      captions.push(stamp(0) + " --> " + stamp(4000) + "\n" + text);
      elapsed = 4000;
    }
    console.log(number, title, question);
    const tail =
      turn && !guest && route.endsWith("/injections")
        ? await require("./tail.cjs")(page, route, version)
        : null;
    const { shots, revealAt } =
      guest ||
      (turn ? await turn(question, route.endsWith("/code"), tail) : {});
    if (tail) shots.at(-1)[2] = await tail.finish();
    if (route && !guest && !tail) {
      await page.goto(route, { waitUntil: "domcontentloaded" });
      await page
        .getByText("v" + version, { exact: true })
        .first()
        .waitFor({ timeout: 5000 });
      if (filter)
        await page
          .getByPlaceholder(/^Filter/)
          .first()
          .fill(filter, { timeout: 5000 });
      await page
        .getByText(filter || repoName, { exact: false })
        .first()
        .waitFor({ timeout: 5000 });
      await page.waitForTimeout(450);
      if (
        !(await page.locator("body").innerText()).includes(filter || repoName)
      )
        throw Error(
          "Unexpected dashboard page: " +
            (await page.locator("body").innerText()).slice(0, 500),
        );
      if (repoName === "aide" && route.endsWith("/code")) {
        const search = page.getByPlaceholder(/^Filter symbols/);
        if (await search.count()) {
          await search.fill("retry.go");
          await page.waitForTimeout(300);
          if (
            !(
              await page
                .locator("tbody")
                .innerText()
                .catch(() => "")
            ).includes("retry.go")
          )
            await search.fill("");
        }
      }
      if (
        shots &&
        repoName !== "aide" &&
        route.endsWith("/decisions") &&
        !filter
      ) {
        const frames = require("./decision-frames.cjs")(page);
        image = (await frames.next()).value;
        for await (const frame of frames)
          shots.push([shots.at(-1)[0], 1.84, frame]);
      } else {
        image = (await page.screenshot()).toString("base64");
      }
    }
    if (!route && !guest) image = (await page.screenshot()).toString("base64");

    if (shots) {
      const duration = Math.round(
        shots.reduce((n, [, seconds]) => n + seconds, 0) * 1000,
      );
      captions.push(
        `${stamp(elapsed)} --> ${stamp(elapsed + duration)}\n${takeaway}`,
      );
      elapsed += duration;
      for (const [
        position,
        [terminal, seconds, dashboard],
      ] of shots.entries()) {
        await stage.evaluate(
          async ({ terminal, image, title, route, takeaway }) => {
            const el = (s) => document.querySelector(s);
            el("h1").textContent = title;
            el("span").textContent = takeaway;
            if (route === "guest-injections")
              el("article nav").innerHTML = "<i></i>OpenCode   /   hello-aide";
            el("#terminal").src = "data:image/png;base64," + terminal;
            // Leave both the last screenshot and its route label untouched
            // until the terminal reaches the matching point in the turn.
            const pane = el("#location+img");
            if (image) {
              el("#location").textContent =
                route === "go-tests"
                  ? "Go tests   /   pkg/httputil"
                  : route === "guest-injections"
                    ? "aide-web   /   injections"
                    : route === "guest"
                      ? "OpenCode   /   hello-aide"
                      : route
                        ? "aide-web   /   " + route.split("/").pop()
                        : "localhost   /   hello-aide";
              pane.src = "data:image/png;base64," + image;
            }
            pane.parentElement.style.visibility = pane.src
              ? "visible"
              : "hidden";
            await Promise.all(
              [...document.images]
                .filter((img) => img.src)
                .map((img) => img.decode()),
            );
          },
          {
            terminal,
            image: dashboard || (position === revealAt ? image : null),
            title,
            route,
            takeaway,
          },
        );
        const name = `frame-${number}-${frames.length}.png`;
        await stage.screenshot({ path: join(home, name) });
        frames.push(`file '${name}'\nduration ${seconds}`);
      }
      return;
    }
    const duration = Math.max(
      5000,
      Math.ceil((question.length + takeaway.length + result.length / 2) / 18) *
        1000,
    );
    captions.push(
      `${stamp(elapsed)} --> ${stamp(elapsed + duration)}\n${question}\n${takeaway}`,
    );
    elapsed += duration;
    // Keep the previous browser view while the next question is being asked.
    const ask = Math.min(4, Math.ceil(question.length / 30));
    // Give commands a short typing animation without recording idle build time.
    const steps = 10;
    for (let tick = 0; tick <= steps; tick++) {
      const reveal = tick === steps;
      const typed = command.slice(
        0,
        Math.ceil((command.length * (tick + 1)) / steps),
      );
      await stage.evaluate(
        async ({
          number,
          title,
          question,
          command,
          result,
          takeaway,
          image,
          route,
          reveal,
        }) => {
          const el = (s) => document.querySelector(s);
          el("h1").textContent = title;
          el("label").textContent = number === 2 ? "DESIGN QUESTION" : "YOU";
          el("p").textContent = question;
          el("#cmd").textContent = command + (reveal ? "" : "▍");
          el("#result").textContent = reveal ? result : "";
          el("span").textContent = reveal ? takeaway : "";
          if (reveal) {
            el("img").src = "data:image/png;base64," + image;
            await el("img").decode();
            el("#location").textContent = route.includes("/instances/")
              ? "aide-web   /   " + route.split("/").pop()
              : "localhost   /   hello-aide";
          }
          el("img").parentElement.style.visibility = el("img").src
            ? "visible"
            : "hidden";
          if (el("aside").offsetHeight > 758)
            throw Error("Terminal overflow: " + question);
        },
        {
          number,
          title,
          question,
          command: typed,
          result,
          takeaway,
          image: reveal ? image : null,
          route,
          reveal,
        },
      );
      const name = `frame-${number}-${frames.length}.png`;
      await stage.screenshot({ path: join(home, name) });
      frames.push(
        `file '${name}'\nduration ${reveal ? duration / 1000 - ask : tick === steps - 1 ? ask - 0.72 : 0.08}`,
      );
    }
  }
  function finish(name, title) {
    if (!frames.length) throw Error("Cannot render an empty chapter: " + name);
    const file = join(out, name);
    writeFileSync(
      join(home, "shots.txt"),
      frames.join("\n") + "\n" + frames.at(-1).split("\n")[0],
    );
    execFileSync(
      "ffmpeg",
      [
        "-loglevel",
        "error",
        "-f",
        "concat",
        "-i",
        "shots.txt",
        "-stream_loop",
        "-1",
        "-framerate",
        "12",
        "-i",
        "logo-%d.png",
        "-filter_complex",
        "[0:v]fps=12[stage];[stage][1:v]overlay=24:12:shortest=1" +
          (turn && !chapters.length ? ":enable=gte(t\\,4)" : ""),
        "-t",
        String(elapsed / 1000),
        "-c:v",
        "libx264",
        "-threads",
        "4",
        "-preset",
        "veryfast",
        "-crf",
        "17",
        "-pix_fmt",
        "yuv420p",
        "-movflags",
        "+faststart",
        file + ".mp4",
      ],
      { cwd: home, env },
    );
    writeFileSync(file + ".vtt", "WEBVTT\n\n" + captions.join("\n\n") + "\n");
    chapters.push(
      `<h2>${title}</h2><video controls preload="metadata" src="${name}.mp4"><track kind="captions" srclang="en" src="${name}.vtt"></video>`,
    );
    writeFileSync(
      join(out, "index.html"),
      '<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>' +
        label +
        "</title><style>body{background:#1e1c1b;color:white;font:18px system-ui;max-width:1200px;margin:4% auto;padding:0 3%}video{width:100%}</style><h1>" +
        label +
        "</h1>" +
        '<a style="color:#ff9058" href="instance.json">Full instance info</a> &nbsp; ' +
        (chapters.length >= 2
          ? '<a style="color:#ff9058" href="decisions.html">Read the full decision log</a>'
          : "") +
        (chapters.length === total
          ? ' &nbsp; <a style="color:#ff9058" href="hello-aide.mp4">Watch the full demo</a>'
          : "") +
        chapters.join(""),
    );
    clips.push("file '" + name + ".mp4'");
    if (clips.length === total) {
      writeFileSync(join(out, "chapters.txt"), clips.join("\n"));
      execFileSync(
        "ffmpeg",
        [
          "-loglevel",
          "error",
          "-f",
          "concat",
          "-i",
          "chapters.txt",
          "-c",
          "copy",
          "-movflags",
          "+faststart",
          "hello-aide.mp4",
        ],
        { cwd: out, env },
      );
    }
    frames = [];
    captions = [];
    elapsed = 0;
  }
  return {
    terminal: () =>
      stage.locator("#terminal").evaluate((el) => el.src.split(",")[1]),
    fonts: () => fonts,
    shot,
    finish,
    page,
    close: () => browser.close(),
  };
};
