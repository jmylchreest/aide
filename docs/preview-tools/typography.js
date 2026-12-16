// This module is loaded only by the two local Colophon previews.
const dots = ["Square", "Round", "Soft", "Crisp", "Split", "Chisel", "Flare"];
const dotFaces = dots.map((name) => "AIDE Dots " + name);
for (const name of dots) {
  if (name === "Soft") continue;
  const url = new URL("AIDEDots" + name + "-Bold.woff2", import.meta.url);
  document.fonts.add(
    new FontFace("AIDE Dots " + name, 'url("' + url + '")', {
      weight: "700",
      display: "swap",
    }),
  );
}
const sheet = document.createElement("link");
sheet.rel = "stylesheet";
sheet.href = new URL("typography.css", import.meta.url);
document.head.append(sheet);

const mono = "JetBrains Mono";
const families = {
  "Sans serif": [
    "Inter",
    "DM Sans",
    "IBM Plex Sans",
    "Syne",
    "Archivo",
    "Bricolage Grotesque",
    "Figtree",
    "Geist",
    "Manrope",
    "Nunito Sans",
    "Outfit",
    "Plus Jakarta Sans",
    "Rubik",
    "Source Sans 3",
    "Space Grotesk",
    "Work Sans",
  ],
  Serif: [
    "Fraunces",
    "DM Serif Display",
    "Libre Baskerville",
    "Bitter",
    "Bodoni Moda",
    "Crimson Pro",
    "Instrument Serif",
    "Lora",
    "Newsreader",
    "Playfair Display",
    "Source Serif 4",
    "Vollkorn",
  ],
  Condensed: [
    "Anton",
    "Archivo Narrow",
    "Barlow Condensed",
    "Bebas Neue",
    "Oswald",
  ],
  Display: ["Abril Fatface", "Doto", "Righteous", "Silkscreen", "Unbounded"],
  Monospace: [
    mono,
    "Fira Code",
    "Geist Mono",
    "IBM Plex Mono",
    "Red Hat Mono",
    "Source Code Pro",
    "Space Mono",
  ],
  "AIDE Dots": dotFaces,
};
const headings = Object.values(families).flat();
const bodies = [
  ...families["Sans serif"],
  ...families.Serif,
  ...families.Monospace,
  "AIDE Dots Square",
];
const code = [...families.Monospace, ...dotFaces, "monospace"];
const preferred = ["AIDE Dots Soft", "Source Sans 3", "Red Hat Mono"];
const groups = [
  ["Favourites", [preferred, ["AIDE Dots Soft", "Outfit", "Red Hat Mono"]]],
  [
    "Sans serif",
    [
      ["DM Sans", "Inter"],
      ["IBM Plex Sans", "DM Sans"],
      ["Inter", "IBM Plex Sans"],
      ["Syne", "Inter"],
      ["Syne", "DM Sans"],
      ["DM Sans", "IBM Plex Sans"],
    ],
  ],
  [
    "Serif",
    [
      ["Fraunces", "DM Sans"],
      ["DM Serif Display", "Inter"],
      ["Libre Baskerville", "IBM Plex Sans"],
      ["Fraunces", "Libre Baskerville"],
      ["DM Serif Display", "DM Sans"],
      ["Libre Baskerville", "Inter"],
    ],
  ],
  [
    "Mixed",
    [
      ["Inter", "Libre Baskerville"],
      ["Syne", "Libre Baskerville"],
      ["IBM Plex Sans", "Fraunces"],
      [mono, "IBM Plex Sans"],
      ["Inter", "DM Sans", "AIDE Dots Square"],
    ],
  ],
  [
    "AIDE Dots",
    dotFaces.map((face, i) => [
      face,
      ["Inter", "DM Sans", "IBM Plex Sans"][i % 3],
    ]),
  ],
  [
    "Geometric",
    [
      ["Space Grotesk", "Geist"],
      ["Outfit", "DM Sans"],
      ["Manrope", "Inter"],
      ["Plus Jakarta Sans", "Source Sans 3"],
      ["Geist", "Geist", "Geist Mono"],
      ["Rubik", "Nunito Sans"],
      ["Figtree", "Work Sans"],
      ["Bricolage Grotesque", "Manrope"],
      ["Archivo", "IBM Plex Sans"],
      ["Nunito Sans", "Figtree"],
      ["Work Sans", "Source Sans 3"],
      ["Source Sans 3", "Source Serif 4"],
    ],
  ],
  [
    "Editorial",
    [
      ["Newsreader", "Geist"],
      ["Instrument Serif", "DM Sans"],
      ["Bodoni Moda", "Work Sans"],
      ["Playfair Display", "Source Sans 3"],
      ["Crimson Pro", "Figtree"],
      ["Lora", "Inter"],
      ["Bitter", "IBM Plex Sans"],
      ["Vollkorn", "Manrope"],
      ["Source Serif 4", "Source Sans 3"],
      ["Abril Fatface", "Lora"],
      ["Bricolage Grotesque", "Newsreader"],
    ],
  ],
  [
    "Condensed",
    [
      ["Anton", "Inter"],
      ["Archivo Narrow", "Archivo"],
      ["Barlow Condensed", "Work Sans"],
      ["Bebas Neue", "DM Sans"],
      ["Oswald", "Source Sans 3"],
    ],
  ],
  [
    "Display",
    [
      ["Unbounded", "Geist"],
      ["Righteous", "Nunito Sans"],
      ["Doto", "Space Grotesk"],
      ["Silkscreen", "IBM Plex Sans"],
      ["AIDE Dots Square", "Geist", "Geist Mono"],
      ["AIDE Dots Flare", "Space Grotesk", "Space Mono"],
      ["AIDE Dots Chisel", "Manrope", "Fira Code"],
    ],
  ],
  [
    "Monospace",
    [
      ["IBM Plex Mono", "IBM Plex Sans", "IBM Plex Mono"],
      ["Space Mono", "Space Grotesk", "Space Mono"],
      ["Fira Code", "Figtree", "Fira Code"],
      ["Geist Mono", "Geist", "Geist Mono"],
      ["Source Code Pro", "Source Sans 3", "Source Code Pro"],
      ["Red Hat Mono", "Inter", "Red Hat Mono"],
    ],
  ],
];
const presets = [[], ...groups.flatMap(([, list]) => list)];
const storageKey = "aide-preview-type";
const menu = document.querySelector("#desk-menu");
const trigger = document.createElement("button");
trigger.id = "type-trigger";
trigger.innerHTML = "Typography <span>Aa</span>";
menu.append(trigger);
const panel = document.createElement("section");
panel.id = "type-panel";
panel.popover = "auto";
panel.setAttribute("aria-label", "Typography");
panel.innerHTML = `
  <div class="type-row"><strong>Typography</strong><button id="type-reset">Reset</button><button id="type-close" aria-label="Close typography">×</button></div>
  <div class="type-row"><button id="type-prev" aria-label="Previous pairing">←</button><select id="type-preset" aria-label="Font pairing"><option value="0">Original Inter</option></select><button id="type-next" aria-label="Next pairing">→</button></div>
  <div class="type-sample"><b>Give agents direction.</b><p>See what a change will affect.</p><code>aide dashboard</code></div>
  <label>Headings<select id="type-heading"></select></label>
  <label>Body<select id="type-body"></select></label>
  <label>Code<select id="type-code"></select></label>`;
document.body.append(panel);
trigger.popoverTargetElement = panel;
trigger.onclick = () => menu.hidePopover();
panel.querySelector("#type-close").onclick = () => panel.hidePopover();
const picker = panel.querySelector("#type-preset");
let count = 0;
for (const [label, list] of groups) {
  const group = document.createElement("optgroup");
  group.label = label;
  for (const [title, body, sample] of list) {
    group.append(
      new Option(
        title + " + " + body + (sample ? " · " + sample : ""),
        ++count,
      ),
    );
  }
  picker.append(group);
}
const custom = new Option("Custom pairing", "-1");
custom.disabled = true;
picker.append(custom);
const choices = [headings, bodies, code];
const fields = [...panel.querySelectorAll("label select")];
fields.forEach((field, i) => {
  for (const [label, names] of Object.entries(families)) {
    const group = document.createElement("optgroup");
    group.label = label;
    for (const name of names) {
      if (choices[i].includes(name)) group.append(new Option(name, name));
    }
    if (group.children.length) field.append(group);
  }
  if (field.id === "type-code")
    field.add(new Option("System monospace", "monospace"));
  field.onchange = () => apply(fields.map((field) => field.value));
});
const format = ([heading = "Inter", body = "Inter", source = mono]) => [
  heading,
  body,
  source,
];
function apply(pair) {
  const [heading, body, source] = format(pair);
  const active = pair.length > 0;
  const index = active
    ? presets.findIndex(
        (p, i) => i && format(p).join() === [heading, body, source].join(),
      )
    : 0;
  picker.value = String(index);
  fields.forEach((field, i) => (field.value = [heading, body, source][i]));
  const page = document.body;
  page.classList.toggle("site-type", active);
  page.classList.toggle("type-dots", active && dotFaces.includes(heading));
  if (active) {
    // Numeric family names such as Source Serif 4 need quoting in font shorthands.
    const wide =
      dotFaces.includes(heading) ||
      families.Monospace.includes(heading) ||
      ["Libre Baskerville", "Bodoni Moda", "Righteous", "Doto"].includes(
        heading,
      );
    const extraWide = ["Unbounded", "Syne", "Silkscreen"].includes(heading);
    const narrow = families.Condensed.includes(heading);
    const regular = [
      "DM Serif Display",
      "Instrument Serif",
      "Abril Fatface",
      "Anton",
      "Bebas Neue",
      "Righteous",
      "Silkscreen",
      "Space Mono",
      "IBM Plex Mono",
    ];
    const weight = regular.includes(heading)
      ? 400
      : heading === "Syne" || heading === "Doto"
        ? 800
        : dotFaces.includes(heading) || heading === "Barlow Condensed"
          ? 700
          : 600;
    page.style.setProperty("--type", JSON.stringify(heading));
    page.style.setProperty("--weight", weight);
    page.style.setProperty(
      "--spacing",
      wide || narrow ? "-0.025em" : "-0.05em",
    );
    page.style.setProperty(
      "--hero-size",
      extraWide ? "8.6cqw" : wide ? "12cqw" : narrow ? "16cqw" : "14cqw",
    );
    page.style.setProperty(
      "--dashboard-size",
      extraWide
        ? "max(3.45vw, 34px)"
        : wide
          ? "max(4.7vw, 40px)"
          : "max(5.5vw, 44px)",
    );
    page.style.setProperty("--body-face", JSON.stringify(body));
    page.style.setProperty(
      "--code-face",
      source === "monospace" ? source : JSON.stringify(source),
    );
  } else {
    for (const key of [
      "type",
      "weight",
      "spacing",
      "hero-size",
      "dashboard-size",
      "body-face",
      "code-face",
    ])
      page.style.removeProperty("--" + key);
  }
  try {
    sessionStorage.setItem(storageKey, JSON.stringify(pair));
  } catch {}
}
picker.onchange = () => apply(presets[Number(picker.value)]);
function step(delta) {
  const index = Math.max(0, Number(picker.value));
  apply(presets[(index + delta + presets.length) % presets.length]);
}
panel.querySelector("#type-prev").onclick = () => step(-1);
panel.querySelector("#type-next").onclick = () => step(1);
panel.querySelector("#type-reset").onclick = () => apply(preferred);
let initial = preferred;
try {
  const saved = JSON.parse(sessionStorage.getItem(storageKey));
  if (
    Array.isArray(saved) &&
    format(saved).every((name, i) => choices[i].includes(name))
  )
    initial = saved;
} catch {}
apply(initial);
