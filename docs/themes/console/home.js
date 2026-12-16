// Keep shortcut numbers in the same order as the physical keys.
const channels = [
  "Find",
  "Import",
  "Check",
  "Decide",
  "Tokens",
  "Recall",
  "Loom",
];
const symbols = [
  "M20 13a7 7 0 1 1-14 0 7 7 0 1 1 14 0M18 18l8 8",
  "M4 10l12-6 12 6-12 6zM4 16l12 6 12-6M4 22l12 6 12-6",
  "M5 16l7 7L27 8",
  "M6 27V6m0 0h20l-4 7 4 7H6",
  "M5 25v-7m7 7V7m7 18V12m7 13V4",
  "M6 10A12 12 0 1 1 4 19M5 3v8h8M16 9v8l5 3",
  "M16 16C0-9 0 41 16 16S32 41 16 16Z",
];
const outputs = [
  ["getPluginRoot()", "4 calls across 2 files", "61 · 427 · 598 · 201"],
  ["exports.json", "3 decisions imported", "Stream CSV rows"],
  ["downloadAideBinary", "Complexity 25", "Review line 251"],
  ["ADR 014", "Stream CSV rows", "Keep memory below 64 MB"],
  ["report.ts", "12 lines read twice", "Read just the symbol"],
  ["Session start", "Dates use UTC", "Recalled before the first request"],
  ["Writing preferences", "Personal only", "Team rules unchanged"],
];
function keypad(palette) {
  const keys = topics.map(
    ([title], i) =>
      `<button class="key" type="button" aria-label="${channels[i]} · ${title}" aria-keyshortcuts="${i + 1}" data-topic="${i}" style="--tone:${palette[i]};--key-ink:${keyInk(palette[i])}"><span><small>${i + 1}</small><svg viewBox="0 0 32 32" aria-hidden="true"><path d="${symbols[i]}"/></svg>${channels[i]}</span></button>`,
  );
  return `<div class="deck">${keys.join("")}<button class="dial" title="Click to advance or drag up and down" aria-label="Next capability"><span></span></button></div>`;
}
function device(palette = defaultPalette) {
  if (!validPalette(palette))
    throw new TypeError("Expected seven #rrggbb colours");
  return `<div class="instrument">
   <div class="screen"><div class="readout"></div><div class="pixels" aria-hidden="true"></div></div>
   ${keypad(palette)}
   <div class="footline"><i></i><div></div><i></i></div>
 </div>`;
}
function tune(i) {
  const dial = $(".dial");
  dial.style.setProperty("--angle", (i - 3) * 41 + "deg");
  const screen = $(".readout");
  if (!screen || screen.dataset.key === String(i)) return;
  screen.dataset.key = i;
  const [label, value, note] = outputs[i];
  screen.innerHTML = `<small><b>${i + 1} ${channels[i]}</b> · ${label}</small><strong>${value}</strong><small>${note}</small>`;
  // The luminous plots correspond to callers, stacked rules, a warning,
  // a flag, overlapping reads, recall and separate guidance sources.
  const patterns = [
    [
      256, 256, 256, 8064, 8448, 8448, 8448, 8064, 256, 4094, 2050, 2050, 2050,
      7175, 7175,
    ],
    [
      0, 256, 1984, 8184, 32766, 8184, 1984, 256, 16386, 12294, 3096, 864, 256,
      0, 0,
    ],
    [
      256, 640, 1088, 2080, 4368, 8456, 16644, 33026, 65793, 0, 256, 256,
      131071, 0, 0,
    ],
    [
      16384, 32766, 32764, 32760, 32752, 32760, 32764, 32766, 16384, 16384,
      16384, 16384, 16384, 0, 0,
    ],
    [
      0, 130944, 65664, 65664, 66559, 66433, 66433, 131071, 1023, 513, 513, 513,
      1023, 0, 0,
    ],
    [
      1984, 2080, 4112, 8448, 16644, 16644, 16644, 16580, 16436, 8194, 4100,
      2056, 1040, 992, 0,
    ],
    [
      0, 0, 65536, 32768, 16384, 8192, 4096, 2048, 1024, 512, 256, 128, 64, 32,
      16,
    ],
  ];
  const pixels = $(".pixels");
  const dots = [];
  for (let y = 0; y < 15; y++)
    for (let x = 0; x < 17; x++) {
      const on =
        i === 6
          ? [2, 7, 12].some(
              (a, j) =>
                (y === a && x < 16 - j * 3) ||
                (Math.abs(y - a) === 1 && x === 15 - j * 3),
            )
          : patterns[i][y] & (1 << (16 - x));
      dots.push("<i" + (on ? ' class="lit"' : "") + "></i>");
    }
  pixels.innerHTML = dots.join("");
  if (!reduce.matches)
    screen.animate(
      [
        { opacity: 0.3, transform: "translateY(5px)" },
        { opacity: 1, transform: "none" },
      ],
      { duration: 230 },
    );
}
function wireDeck(choose) {
  const step = (delta) =>
    choose((selected + delta + topics.length) % topics.length);
  const dial = $(".dial");
  let lastY,
    turned = false;
  dial.onpointerdown = (e) => {
    if (!e.isPrimary) return;
    lastY = e.clientY;
    turned = false;
    dial.setPointerCapture(e.pointerId);
  };
  dial.onpointermove = (e) => {
    if (!dial.hasPointerCapture(e.pointerId)) return;
    const delta = Math.trunc((lastY - e.clientY) / 22);
    if (!delta) return;
    lastY -= delta * 22;
    turned = true;
    step(delta % topics.length);
  };
  dial.onclick = (e) => {
    if (!turned || !e.detail) step(1);
  };
  dial.onkeydown = (e) => {
    if (["ArrowLeft", "ArrowDown", "ArrowUp", "ArrowRight"].includes(e.key)) {
      e.preventDefault();
      step(["ArrowLeft", "ArrowDown"].includes(e.key) ? -1 : 1);
    }
  };
  window.onkeydown = (e) => {
    if (
      e.altKey ||
      e.ctrlKey ||
      e.metaKey ||
      e.repeat ||
      e.target.closest("input,select,textarea,dialog")
    )
      return;
    if (/^[1-7]$/.test(e.key)) choose(Number(e.key) - 1);
  };
}

$(".parking").innerHTML = device(colours);
function choose(i) {
  selected = i;
  tune(i);
  outcome(i);
}
all(".key").forEach((el, i) => (el.onclick = () => choose(i)));
wireDeck(choose);
choose(0);
