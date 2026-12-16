const $ = (s) => document.querySelector(s),
  all = (s) => [...document.querySelectorAll(s)];
const { base, release } = document.documentElement.dataset;
const docs = base + "docs/v/" + release + "/";
const manifest = fetch(base + "docs/manifest.json").then((r) => r.json());
const reduce = matchMedia("(prefers-reduced-motion:reduce)");
let selected = 0;
const topics = [
  [
    "Code index",
    "Find the calls that need to change",
    "Before changing <code>getPluginRoot()</code>, your agent can query AIDE’s index and go straight to four calls in two files. Reading the lines around each call uses fewer tokens than loading both files in full.",
    "index",
    "features/code-indexing",
    "Code indexing",
    "features/survey",
    "Codebase survey",
    "reference/mcp-tools",
    "MCP tools",
  ],
  [
    "Blueprints",
    "Start with your team’s standards",
    "A blueprint gives your agent the same starting rules in each project where you import it. In this example, the agent knows to stream CSV rows, use UTC and omit email addresses unless requested.",
    "blueprint",
    "features/blueprints",
    "Import a blueprint",
    "features/decisions",
    "Record decisions",
    "getting-started/new-project",
    "New projects",
  ],
  [
    "Static analysis",
    "Catch problems before review",
    "AIDE flags <code>downloadAideBinary</code> with a complexity score of 25. Your agent can go straight to line 251, inspect the branches and suggest which ones to move into a helper.",
    "analysis",
    "features/static-analysis",
    "Run checks",
    "features/grammar",
    "Language support",
    "reference/cli#findings",
    "Review findings",
  ],
  [
    "Decisions",
    "Keep the reason behind the rule",
    "Why stream a CSV one row at a time? The worker has a 64 MB memory limit. With that decision on hand, your agent can reuse the streaming approach for the next report and explain why it fits.",
    "decisions",
    "features/decisions",
    "Record a decision",
    "features/scoring-and-ranking",
    "Precedence",
    "features/loom",
    "Sources",
  ],
  [
    "Token tracking",
    "Spot repeated reads",
    "Two reads of <code>report.ts</code> cover 12 of the same lines. AIDE estimates the token cost of recorded reads so you can spot repetition. Your agent can ask for a single function when that’s all it needs.",
    "tokens",
    "reference/cli#token-experimental",
    "Token statistics",
    "reference/model-usage",
    "Model usage",
    "reference/retrieval-experiments",
    "Compare reads",
  ],
  [
    "Memory",
    "Pick up where you left off",
    "AIDE ranks project memories and brings relevant facts into the session before your first request. When you ask for a date filter, your agent can use the UTC convention you settled on last time.",
    "memory",
    "features/memory",
    "Project memory",
    "features/memory-scoring",
    "Memory ageing",
    "features/scoring-and-ranking",
    "How recall works",
  ],
  [
    "Loom",
    "Separate team rules from preferences",
    "Your team requires a second reviewer for CSV changes. You prefer short summaries. Loom tells your agent where each instruction came from, so it can follow both without turning your writing preference into a team rule.",
    "loom",
    "features/loom",
    "Connect sources",
    "features/decisions",
    "Decision layers",
    "features/memory",
    "Memory",
  ],
];
// One colour per key, in visual order: Find, Import, Check, Decide, Tokens, Recall, Loom.
const defaultPalette = [
  "#9b78ff",
  "#7cfce4",
  "#ff5487",
  "#70bdf5",
  "#fff76a",
  "#a4d67b",
  "#f49022",
];
let colours = defaultPalette;
let wordmark;
function prismPalette() {
  // Follow the spectrum even when the keys are reassigned to different hues.
  function hue(hex) {
    const [r, g, b] = hex
      .slice(1)
      .match(/../g)
      .map((part) => parseInt(part, 16));
    const high = Math.max(r, g, b);
    const range = high - Math.min(r, g, b);
    if (!range) return 6;
    if (high === r) return ((g - b) / range + 6) % 6;
    return high === g ? (b - r) / range + 2 : (r - g) / range + 4;
  }
  return [...colours].sort((a, b) => hue(a) - hue(b));
}
function validPalette(palette) {
  return (
    Array.isArray(palette) &&
    palette.length === topics.length &&
    palette.every(
      (value) => typeof value === "string" && /^#[0-9a-f]{6}$/i.test(value),
    )
  );
}
function keyInk(hex) {
  const [r, g, b] = hex
    .slice(1)
    .match(/../g)
    .map((part) => (parseInt(part, 16) / 255) ** 2.2);
  return 0.2126 * r + 0.7152 * g + 0.0722 * b < 0.2 ? "#fff" : "#181512";
}
function activeColour() {
  document.body.style.setProperty("--active", colours[selected]);
  const ink = keyInk(colours[selected]);
  document.body.style.setProperty("--active-ink", ink);
  document.body.style.setProperty(
    "--display-tone",
    ink === "#fff"
      ? "color-mix(in srgb, var(--active) 44%, white)"
      : "var(--active)",
  );
  document.body.style.setProperty(
    "--title-tone",
    ink === "#fff"
      ? "color-mix(in srgb, var(--active) 44%, var(--ink))"
      : "var(--active)",
  );
}
function setPalette(palette) {
  if (!validPalette(palette))
    throw new TypeError("Expected seven #rrggbb colours");
  colours = [...palette];
  for (const key of all("[data-topic]")) {
    const colour = colours[Number(key.dataset.topic)];
    key.style.setProperty("--tone", colour);
    key.style.setProperty("--key-ink", keyInk(colour));
  }
  activeColour();
  wordmark?.set({ palette: prismPalette() });
}
function guide(ref) {
  const [slug, anchor] = ref.split("#");
  return (
    docs +
    (slug ? slug + "/" : "") +
    (anchor ? "#" + anchor : slug ? "" : "#introduction")
  );
}
function topicLinks(i) {
  const t = topics[i];
  return [4, 6, 8]
    .map(
      (n) =>
        `<a href="${guide(t[n])}">${t[n + 1]} <span aria-hidden="true">↗</span></a>`,
    )
    .join("");
}

function outcome(i) {
  selected = i;
  const t = topics[i];
  activeColour();
  all("[data-topic]").forEach((e) => {
    const on = +e.dataset.topic === i;
    e.classList.toggle("on", on);
    e.setAttribute("aria-pressed", on);
  });
  $(".outcome").innerHTML =
    `<h2>${t[1]}</h2><p>${t[2]}</p><div>${topicLinks(i)}</div>`;
}
const appearanceKey = "aide-appearance";
const systemTheme = matchMedia("(prefers-color-scheme: dark)");
let mode = "system";
function setAppearance(choice) {
  mode = ["light", "dark"].includes(choice) ? choice : "system";
  document.body.classList.toggle(
    "dark",
    mode === "dark" || (mode === "system" && systemTheme.matches),
  );
  all("#theme button").forEach((button) =>
    button.setAttribute("aria-pressed", button.dataset.mode === mode),
  );
}
try {
  mode = localStorage.getItem(appearanceKey);
} catch {}
setAppearance(mode);
for (const button of all("#theme button"))
  button.onclick = () => {
    setAppearance(button.dataset.mode);
    try {
      if (mode === "system") localStorage.removeItem(appearanceKey);
      else localStorage.setItem(appearanceKey, mode);
    } catch {}
  };
systemTheme.addEventListener("change", () => setAppearance(mode));
window.addEventListener("storage", (event) => {
  if (event.key === appearanceKey) setAppearance(event.newValue);
});
const slug = location.pathname.startsWith(docs)
  ? location.pathname.slice(docs.length).replace(/\/$/, "")
  : "";
function syncEdition() {
  manifest.then(({ versions, latest }) => {
    const badge = $("#version"),
      panel = $("#editions");
    badge.textContent = release === "next" ? "Next" : "v" + release;
    badge.title = "Change documentation version";
    panel.replaceChildren();
    for (const v of [
      "next",
      ...versions.filter((x) => x !== "next").reverse(),
    ]) {
      if (!versions.includes(v)) continue;
      const button = document.createElement("button");
      button.textContent = v === "next" ? "Development" : "v" + v;
      if (v === latest)
        button.append(
          Object.assign(document.createElement("small"), {
            textContent: "Latest",
          }),
        );
      button.setAttribute("aria-pressed", v === release);
      button.onclick = async () => {
        panel.hidePopover();
        if (v === release) return;
        const target = base + "docs/v/" + v + "/";
        if (!slug) {
          location.assign(target);
          return;
        }
        const pages = await fetch(target + "manifest.json").then((r) =>
          r.json(),
        );
        location.assign(
          pages.some((p) => p.slug === slug)
            ? target + slug + "/" + location.hash
            : target,
        );
      };
      panel.append(button);
    }
  });
}
const editions = document.getElementById("editions");
editions.ontoggle = () => {
  if (editions.matches(":popover-open")) {
    editions.style.left =
      document.getElementById("version").getBoundingClientRect().left + "px";
    editions.querySelector("[aria-pressed=true]")?.focus();
  }
};
editions.onkeydown = (e) => {
  const direction = { ArrowUp: -1, ArrowDown: 1 }[e.key];
  if (direction) {
    e.preventDefault();
    (direction < 0
      ? e.target.previousElementSibling
      : e.target.nextElementSibling
    )?.focus();
  }
};

const searchPanel = document.getElementById("search-panel");
const query = document.getElementById("query");
let activeReader,
  searchTicket = 0,
  delay;
function renderSegments(node, segments) {
  for (const part of segments) {
    if (part.mark)
      node.append(
        Object.assign(document.createElement("mark"), {
          textContent: part.text,
        }),
      );
    else node.append(part.text);
  }
}
async function searchManual() {
  const ticket = ++searchTicket;
  clearTimeout(delay);
  const q = query.value.trim(),
    v = release;
  const scope = $("#scope"),
    hits = $("#hits");
  const edition = v === "next" ? "Development" : "v" + v;
  hits.replaceChildren();
  hits.scrollTop = 0;
  scope.textContent = "Documentation · " + edition;
  if (!q) {
    hits.innerHTML = '<a href="' + docs + '#chapters">Browse chapters</a>';
    return;
  }
  delay = setTimeout(async () => {
    try {
      const { editions } = await manifest;
      const url = editions.find((e) => e.version === v).search_manifest;
      const lib = await import(base + "_search/search.js");
      if (ticket !== searchTicket) return;
      if (activeReader?.url !== url) {
        const cut = url.lastIndexOf("/") + 1;
        activeReader = {
          url,
          reader: lib.createReader({
            base: url.slice(0, cut),
            manifest: url.slice(cut),
          }),
        };
      }
      const matches = await activeReader.reader.query(q, 18);
      if (ticket !== searchTicket) return;
      // Colophon indexes each heading separately. Keep the chapter context
      // visible and link to the underlying manual ID, including its anchor.
      const groups = new Map();
      // An exact heading should beat a mention in the chapter introduction.
      const exact = (hit) =>
        hit.title.split(" · ").at(-1).toLowerCase() === q.toLowerCase();
      matches.sort((a, b) => Number(exact(b)) - Number(exact(a)));
      for (const hit of matches) {
        if (!hit.id.startsWith("manual:")) continue;
        const ref = hit.id.slice(7),
          slug = ref.split("#")[0];
        const [chapter, ...rest] = hit.title.split(" · ");
        if (!groups.has(slug)) groups.set(slug, { chapter, sections: [] });
        const group = groups.get(slug);
        const item = {
          ref,
          title: rest.join(" · ") || chapter,
          text: hit.text || hit.excerpt,
        };
        group.sections.push(item);
      }
      scope.textContent +=
        " · " +
        (groups.size
          ? groups.size + " chapter" + (groups.size === 1 ? "" : "s")
          : "No matches");
      for (const { chapter, sections } of groups.values()) {
        const block = document.createElement("section");
        block.append(
          Object.assign(document.createElement("h2"), { textContent: chapter }),
        );
        for (const item of sections) {
          const link = document.createElement("a");
          link.href = guide(item.ref);
          const title = document.createElement("strong"),
            excerpt = document.createElement("span");
          renderSegments(
            title,
            lib.highlight(item.title === chapter ? "Overview" : item.title, q),
          );
          renderSegments(excerpt, lib.snippet(item.text, q));
          link.append(title, excerpt);
          block.append(link);
        }
        hits.append(block);
      }
    } catch (error) {
      if (ticket !== searchTicket) return;
      activeReader = null;
      scope.textContent = "Search unavailable for " + edition;
      hits.innerHTML = '<a href="' + docs + '#chapters">Browse chapters</a>';
    }
  }, 145);
}
searchPanel.ontoggle = () => {
  query.value = "";
  if (searchPanel.matches(":popover-open")) {
    query.focus();
    searchManual();
  } else {
    clearTimeout(delay);
    searchTicket++;
  }
};
query.oninput = searchManual;
searchPanel.onclick = (e) => {
  const a = e.target.closest("a");
  if (!a) return;
  searchPanel.hidePopover();
};
document.addEventListener("keydown", (e) => {
  if (
    e.key === "/" &&
    !e.ctrlKey &&
    !e.metaKey &&
    !e.altKey &&
    !e.target.closest("input,textarea,select,[contenteditable]")
  ) {
    e.preventDefault();
    searchPanel.showPopover();
    query.focus();
  }
  if (!searchPanel.matches(":popover-open")) return;
  const links = all("#hits a"),
    i = links.indexOf(e.target);
  if (e.key === "Enter" && e.target === query) links[0]?.click();
  if (e.key === "ArrowDown" || e.key === "ArrowUp") {
    e.preventDefault();
    (links[i + (e.key === "ArrowDown" ? 1 : -1)] || query).focus();
  }
});

syncEdition();

async function mountWordmark() {
  const [{ createPrism }, font] = await Promise.all([
    import(base + "prism.js"),
    fetch(base + "aide-dots.json").then((response) => response.json()),
  ]);
  const brand = $("#brand");
  const logo = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  logo.setAttribute("aria-hidden", "true");
  const home = document.body.classList.contains("home");
  const prism = createPrism(font, {
    effect: home ? "Block drop" : "Colour only",
    palette: prismPalette(),
    cycleMs: 3500,
    direction: "scatter",
    jitter: 0.75,
    strength: 1.4,
    look: "soft",
  });
  wordmark = prism;
  prism.mount(logo, brand, { atDestination: home });
  brand.classList.add("prism-brand");
  brand.replaceChildren(logo);
  if (home) {
    const label = () =>
      brand.setAttribute(
        "aria-label",
        reduce.matches ? "AIDE home" : "Replay AIDE animation",
      );
    label();
    reduce.addEventListener("change", label);
  }
}

function startWordmark() {
  mountWordmark().catch((error) =>
    console.warn("AIDE wordmark unavailable", error),
  );
}
if (document.documentElement.hasAttribute("data-preview"))
  import(base + "preview.js");
else startWordmark();
