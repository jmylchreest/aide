const { join } = require("node:path");
const { readFileSync } = require("node:fs");

module.exports = async function stage(
  browser,
  home,
  frames,
  { output, theme },
) {
  const page = await browser.newPage({
    viewport: { width: output.width, height: output.height },
  });
  await page.setContent(readFileSync(join(__dirname, "stage.html"), "utf8"));
  await require("./slide.cjs").applyTheme(page, theme);
  let last;
  async function layout(scene, types, number, total) {
    return page.evaluate(
      ({ scene, types, number, total }) => {
        document.querySelector("small").textContent =
          String(number).padStart(2, "0") +
          " / " +
          String(total).padStart(2, "0");
        document.querySelector("span").textContent = scene.title;
        document.querySelector("footer").textContent = scene.caption || "";
        const section = document.querySelector("section");
        section.replaceChildren();
        for (const row of scene.layout) {
          const group = document.createElement("div");
          section.append(group);
          for (const name of row) {
            const pane = document.createElement("article");
            const label = document.createElement("nav");
            label.textContent = name;
            label.className = types[name];
            const image = document.createElement("img");
            image.id = "pane-" + name;
            pane.append(label, image);
            group.append(pane);
          }
        }
        return Object.fromEntries(
          [...section.querySelectorAll("img")].map((img) => [
            img.id.slice(5),
            { width: img.clientWidth, height: img.clientHeight },
          ]),
        );
      },
      {
        scene: {
          layout: scene.layout,
          title: scene.title,
          caption: scene.caption,
        },
        types,
        number,
        total,
      },
    );
  }
  async function save(seconds) {
    const name = "frame-" + frames.length + ".png";
    last = await page.screenshot({ path: join(home, name) });
    frames.push("file '" + name + "'\nduration " + seconds);
  }
  async function paint(images, seconds, transition = "cut", pane) {
    const previous =
      last && transition !== "cut" ? last.toString("base64") : null;
    await page.evaluate(
      async ({ images, previous }) => {
        if (previous) images.previous = previous;
        await Promise.all(
          Object.entries(images).map(async ([id, data]) => {
            const img = document.getElementById(id);
            img.src = "data:image/png;base64," + data;
            await img.decode();
          }),
        );
      },
      { images, previous },
    );
    if (previous) {
      for (let i = 1; i <= 5; i++) {
        await page.evaluate(
          ({ transition, t, pane }) => {
            const style = document.getElementById("previous").style;
            style.display = "block";
            style.opacity = transition === "fade" ? 1 - t : 1;
            // Crop the old frame to the moving pane, keeping neighbours unobscured.
            const target = pane
              ? document.getElementById("pane-" + pane)
              : document.body;
            const { width, top, right, bottom, left } =
              target.getBoundingClientRect();
            const dx = transition === "slide" ? width * t : 0;
            style.clipPath =
              "inset(" +
              [
                top,
                window.innerWidth - right,
                window.innerHeight - bottom,
                left + dx,
              ]
                .map((n) => n + "px")
                .join(" ") +
              ")";
            style.transform = "translateX(" + -dx + "px)";
          },
          { transition, t: i / 6, pane },
        );
        await save(1 / output.fps);
      }
      await page
        .locator("#previous")
        .evaluate((img) => (img.style.display = "none"));
    }
    await save(seconds);
  }

  return { layout, paint };
};
