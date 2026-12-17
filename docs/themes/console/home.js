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
   <div class="screen"><div class="readout"></div><div class="pixels" aria-hidden="true">${"<i></i>".repeat(19 * 17)}</div></div>
   ${keypad(palette)}
   <div class="footline"><i></i><div></div><i></i></div>
 </div>`;
}
// A character maps to one LED. Keep the drawings legible at tab-sized scales.
const ledIcons = [
  // Find
  `...................
...###.............
..#...#......###...
..#...#.....#...#..
..#...#.....#...#..
...###......#...#..
....#........###...
....#.........#....
....#.........#....
....#........#.....
....#.....###......
...###..##.........
..#...##...........
..#...#............
..#...#............
...###.............
...................`,
  // Import
  `...................
........###........
......#######......
....###########....
..###############..
..###############..
....###########....
......#######......
..##....###....##..
....##.......##....
......##...##......
..##....###....##..
....##.......##....
......##...##......
........###........
...................
...................`,
  // Check
  `...................
.........#.........
........###........
.......##.##.......
.......##.##.......
......##...##......
......##...##......
.....##..#..##.....
.....##..#..##.....
....##...#...##....
...##.........##...
...##.........##...
..##.....#.....##..
..##.....#.....##..
.##.............##.
.#################.
...................`,
  // Decide
  `...................
...##..............
...##############..
...#############...
...############....
...###########.....
...###########.....
...############....
...#############...
...##############..
...##..............
...##..............
...##..............
...##..............
...##..............
...##..............
...................`,
  // Tokens
  `...................
...................
..............###..
..............###..
..............###..
..............###..
......###.....###..
......###.....###..
......###.###.###..
......###.###.###..
..###.###.###.###..
..###.###.###.###..
..###.###.###.###..
..###.###.###.###..
...................
.#################.
...................`,
  // Recall
  `...................
.......#####.......
.....##.....##.....
....#.........#....
...#.....#.....#...
...#.....#.....#...
..#......#......#..
..#......#......#..
..#......##.....#..
..#........##...#..
..#..........#..#..
...#...........#...
...#...........#...
....#.........#....
.....##.....##.....
.......#####.......
...................`,
  // Loom
  `...................
...................
...................
...................
...###.......###...
..##.##.....##.##..
.##...##...##...##.
.##....##.##....##.
.##.....###.....##.
.##....##.##....##.
.##...##...##...##.
..##.##.....##.##..
...###.......###...
...................
...................
...................
...................`,
].map((icon) => icon.replaceAll("\n", ""));
function tune(i) {
  const dial = $(".dial");
  dial.style.setProperty("--angle", (i - 3) * 41 + "deg");
  const screen = $(".readout");
  if (!screen || screen.dataset.key === String(i)) return;
  screen.dataset.key = i;
  const [label, value, note] = outputs[i];
  screen.innerHTML = `<small><b>${i + 1} ${channels[i]}</b> · ${label}</small><strong>${value}</strong><small>${note}</small>`;
  const cells = $(".pixels").children;
  const icon = ledIcons[i];
  for (let n = 0; n < cells.length; n++)
    cells[n].classList.toggle("lit", icon[n] === "#");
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
  const demos = document.getElementById("watch-demos");
  const scene = [
    "existing/trace",
    "new/start",
    "new/review",
    "new/design",
    null,
    "existing/recall",
    null,
  ][i];
  if (demos && scene) {
    const link = document.createElement("a");
    link.href = demos.href + "#" + scene;
    link.textContent = "▶ Watch chapter";
    $(".outcome div").prepend(link);
  }
}
all(".key").forEach((el, i) => (el.onclick = () => choose(i)));
wireDeck(choose);
choose(0);
