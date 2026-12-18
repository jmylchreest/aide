const { readFileSync } = require("node:fs");
const { join, extname } = require("node:path");
const markup = readFileSync(join(__dirname, "slide.html"), "utf8");

async function applyTheme(page, theme = {}) {
  await page.evaluate((tokens) => {
    for (const [key, value] of Object.entries(tokens)) {
      document.documentElement.style.setProperty(
        "--" + key,
        typeof value === "number" ? value + "px" : value,
      );
    }
  }, theme);
}

// Derive a fresh slide so later chapters cannot reveal answers in earlier ones.
function reveal(part, completed) {
  if (part.type !== "checklist" && part.type !== "questions") return part;
  return {
    ...part,
    items: part.items.map((item) => {
      if (!item.after) return item;
      const done = !item.pending && completed.has(item.after);
      return part.type === "checklist"
        ? { ...item, done }
        : { question: item.question, answer: done ? item.answer : "" };
    }),
  };
}

async function render(
  page,
  slide,
  theme,
  data,
  branding,
  completed = new Set(),
) {
  const components = slide.components.map((component) => {
    if (component.type !== "bars") return reveal(component, completed);
    const values =
      typeof component.values === "string"
        ? data[component.values]
        : component.values;
    if (component.groupBy) {
      if (!Array.isArray(values)) throw Error("Grouping requires a path list");
      const counts = new Map();
      for (const file of values) {
        const key =
          component.groupBy === "directory"
            ? file.includes("/")
              ? file.split("/")[0] + "/"
              : "Root"
            : extname(file) || "No extension";
        counts.set(key, (counts.get(key) || 0) + 1);
      }
      return {
        ...component,
        entries: [...counts]
          .sort((a, b) => b[1] - a[1])
          .slice(0, component.limit ?? 12),
      };
    }
    if (
      !values ||
      typeof values !== "object" ||
      Object.values(values).some((n) => !Number.isFinite(n) || n < 0)
    )
      throw Error("Bars require a mapping of labels to nonnegative numbers");
    return {
      ...component,
      entries: Object.entries(values)
        .sort((a, b) => b[1] - a[1])
        .slice(0, component.limit ?? 12),
    };
  });
  await page.setContent(markup);
  if (branding === "aide") {
    await page.addStyleTag({ content: require("./brand.cjs").faces() });
    await page.evaluate(() => document.body.classList.add("branded"));
  }
  await applyTheme(page, { ...theme, ...slide.theme });
  await page.evaluate((parts) => {
    function add(parent, tag, text) {
      const node = document.createElement(tag);
      if (text !== undefined) node.textContent = String(text);
      parent.append(node);
      return node;
    }
    function drawTick(box, item, index) {
      // Seed each gesture from its row so an earlier tick never moves on a later slide.
      let seed = index + 1;
      for (const char of item.text)
        seed = Math.imul(seed ^ char.codePointAt(0), 16777619);
      const vary = (n, range) => {
        seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0;
        return n + (seed / 2147483648 - 1) * range;
      };
      const svg = document.createElementNS("http://www.w3.org/2000/svg", "svg");
      svg.setAttribute("viewBox", "0 0 32 32");
      svg.setAttribute("aria-hidden", "true");
      if (item.after) svg.dataset.after = item.after;
      // Reveal the nib outline along a single pen path. The upstroke
      // tapers as it sweeps past the corner of the box.
      const x = vary(12, 2),
        y = vary(26, 2);
      const start = vary(10, 3),
        end = vary(44, 4),
        top = vary(-10, 4);
      const pressure = vary(3, 0.45);
      const id = "ink-" + document.querySelectorAll(".checklist svg").length;
      function shape(parent, tag, attrs) {
        const node = document.createElementNS(svg.namespaceURI, tag);
        for (const [key, value] of Object.entries(attrs))
          node.setAttribute(key, value);
        parent.append(node);
        return node;
      }
      const mask = shape(svg, "mask", {
        id,
        maskUnits: "userSpaceOnUse",
        x: -12,
        y: -24,
        width: 72,
        height: 72,
      });
      shape(mask, "path", {
        d: `M -5 ${start - 4} Q 6 ${start} ${x} ${y} Q ${x + 9} 5 ${end + 6} ${top - 4}`,
        pathLength: 1,
        stroke: "white",
        "stroke-width": 16,
        fill: "none",
        "stroke-dasharray": "1 1",
      });
      shape(svg, "path", {
        d: `M 0 ${start} Q 2 ${start - pressure} 5 ${start - 1}
        Q 9 ${start + 2} ${x} ${y - 6}
        Q ${x + 13} 1 ${end} ${top}
        Q ${end + 2} ${top - 0.5} ${end - 1} ${top + 2}
        Q ${x + 12} 9 ${x + pressure} ${y + 1}
        Q ${x} ${y + 6} ${x - pressure} ${y + 1}
        Q 4 ${start + 4} 0 ${start + 2} Z`,
        mask: "url(#" + id + ")",
      });
      box.append(svg);
    }
    const main = document.querySelector("main");
    for (const part of parts) {
      const node = add(main, "article");
      node.className = part.type;
      if (part.box) {
        const { x, y, width, height } = part.box;
        node.classList.add("placed");
        Object.assign(node.style, {
          left: x + "%",
          top: y + "%",
          width: width + "%",
          height: height + "%",
        });
      }
      if (part.background) {
        node.classList.add("card");
        node.style.background = part.background;
      }
      if (part.color) node.style.color = part.color;
      if (part.size) node.style.fontSize = part.size + "px";
      if (part.align) node.style.textAlign = part.align;
      switch (part.type) {
        case "title":
          if (part.eyebrow) add(node, "small", part.eyebrow);
          add(node, "b", part.text);
          if (part.subtitle) add(node, "p", part.subtitle);
          break;
        case "metric":
          add(node, "small", part.label);
          add(node, "b", part.value);
          break;
        case "questions": {
          const rows = add(node, "dl");
          for (const item of part.items) {
            add(rows, "dt", item.question);
            add(rows, "dd", item.answer || "…");
          }
          break;
        }
        case "checklist": {
          const list = add(node, "ul");
          for (const item of part.items) {
            const li = add(list, "li");
            li.classList.toggle("done", !!item.done);
            const box = add(li, "i");
            if (item.done) drawTick(box, item, list.childElementCount);
            add(li, "b", item.text);
          }
          break;
        }
        case "list": {
          const list = add(node, "ul");
          for (const item of part.items) add(list, "li", item);
          break;
        }
        case "bars": {
          const header = add(node, "header");
          add(header, "h1", part.title);
          if (part.note) add(header, "span", part.note);
          for (const [label, count] of part.entries) {
            const row = add(node, "div");
            add(row, "label", label);
            const bar = add(row, "meter");
            bar.max = part.entries[0][1] || 1;
            bar.value = count;
            add(row, "strong", count);
          }
          break;
        }
        default:
          node.textContent = part.text;
      }
    }
    window.scrollTo(0, 0);
  }, components);
  await page.evaluate(async () => {
    await document.fonts.ready;
    if (!document.body.classList.contains("branded")) return;
    // Keep explicit boxes intact when a dotted heading wraps onto another line.
    for (const title of document.querySelectorAll(".placed.title")) {
      const size = parseFloat(getComputedStyle(title).fontSize);
      for (
        let px = size;
        px > 20 && title.scrollHeight > title.clientHeight;
        px--
      )
        title.style.fontSize = px - 1 + "px";
    }
  });
}
module.exports = { applyTheme, render, reveal };
