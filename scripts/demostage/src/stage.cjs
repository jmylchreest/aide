const { join } = require("node:path");
const { readFileSync } = require("node:fs");

module.exports = async function stage(
  browser,
  home,
  frames,
  { output, theme, branding },
) {
  const page = await browser.newPage({
    viewport: { width: output.width, height: output.height },
  });
  await page.setContent(readFileSync(join(__dirname, "stage.html"), "utf8"));
  await require("./slide.cjs").applyTheme(page, theme);
  if (branding) {
    const brand = await require("./brand.cjs").applyBrand(
      page,
      branding,
      "stage",
    );
    await brand.install?.(page, home, output, theme?.background);
  }
  let last;
  async function layout(scene, types, number, total) {
    return page.evaluate(
      async ({ scene, types, number, total }) => {
        document.querySelector("small").textContent =
          String(number).padStart(2, "0") +
          " / " +
          String(total).padStart(2, "0");
        document.querySelector("span").textContent = scene.title;
        document.querySelector("footer").textContent = scene.caption || "";
        if (document.body.classList.contains("branded")) {
          const progress = document.querySelector("small");
          for (let i = 1; i <= total; i++) {
            const dot = document.createElement("i");
            dot.className = i === number ? "current" : i < number ? "past" : "";
            progress.append(dot);
          }
          await document.fonts.ready;
          const title = document.querySelector("header span");
          title.style.fontSize = "";
          for (
            let size = 40;
            size > 18 && title.scrollWidth > title.clientWidth;
            size--
          )
            title.style.fontSize = size - 1 + "px";
          if (title.scrollWidth > title.clientWidth)
            throw Error("Chapter title too long");
        }
        const section = document.querySelector("section");
        section.replaceChildren();
        for (const row of scene.layout) {
          const group = document.createElement("div");
          section.append(group);
          if (scene.columns)
            group.style.gridTemplateColumns = scene.columns
              .map((n) => "minmax(0," + n + "fr)")
              .join(" ");
          for (const name of row) {
            const pane = document.createElement("article");
            const label = document.createElement("nav");
            const spec = types[name];
            label.textContent = spec.label || name;
            label.className = spec.type || spec;
            pane.classList.toggle(
              "bare",
              spec.frame === false ||
                (spec.type === "static" && spec.frame !== true),
            );
            const image = document.createElement("img");
            image.id = "pane-" + name;
            if (spec === "track" && (scene.columns || row.length === 1))
              image.style.objectFit = "contain";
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
          columns: scene.columns,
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
      const count = Math.max(2, Math.round(output.fps * 0.42));
      for (let i = 1; i < count; i++) {
        await page.evaluate(
          ({ transition, t, pane }) => {
            const style = document.getElementById("previous").style;
            style.display = "block";
            t = t * t * (3 - 2 * t);
            style.opacity = transition === "slide" ? 1 : 1 - t;
            // Crop the old frame to the moving pane, keeping neighbours unobscured.
            const target = pane
              ? document.getElementById("pane-" + pane).parentElement
              : document.body;
            const { width, top, right, bottom, left } =
              target.getBoundingClientRect();
            const dy = transition === "swap" ? Math.round(26 * t) : 0;
            const dx = transition === "slide" ? width * t : 0;
            style.clipPath =
              "inset(" +
              [
                top + dy,
                window.innerWidth - right,
                window.innerHeight - bottom,
                left + dx,
              ]
                .map((n) => n + "px")
                .join(" ") +
              ")";
            style.transform = "translate(" + -dx + "px," + -dy + "px)";
          },
          { transition, t: i / count, pane },
        );
        await save(1 / output.fps);
      }
      await page
        .locator("#previous")
        .evaluate((img) => (img.style.display = "none"));
    }
    await save(seconds);
  }

  async function describe(caption, panels) {
    return page.evaluate(
      ({ caption, panels }) => {
        const footer = document.querySelector("footer");
        footer.textContent = caption;
        footer.style.fontSize = "";
        for (
          let size = 28;
          size > 18 && footer.scrollWidth > footer.clientWidth;
          size--
        )
          footer.style.fontSize = size - 1 + "px";
        if (footer.scrollWidth > footer.clientWidth)
          throw Error("Caption too long: " + caption);
        for (const [id, label] of Object.entries(panels)) {
          const pane = document.getElementById("pane-" + id).parentElement;
          pane.classList.toggle("bare", !label);
          pane.querySelector("nav").textContent = label || "";
        }
      },
      { caption, panels },
    );
  }
  return { layout, paint, describe };
};
