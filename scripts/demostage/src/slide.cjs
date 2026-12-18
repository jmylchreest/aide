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

async function render(page, slide, theme, data) {
  const components = slide.components.map((component) => {
    if (component.type !== "bars") return component;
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
  await applyTheme(page, { ...theme, ...slide.theme });
  await page.evaluate((parts) => {
    function add(parent, tag, text) {
      const node = document.createElement(tag);
      if (text !== undefined) node.textContent = String(text);
      parent.append(node);
      return node;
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
        case "checklist": {
          const list = add(node, "ul");
          for (const item of part.items) {
            const li = add(list, "li");
            li.classList.toggle("done", !!item.done);
            add(li, "i", item.done ? "✓" : "");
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
}
module.exports = { applyTheme, render };
