(async () => {
  const studio = document.currentScript.hasAttribute("data-studio");
  const base = new URL(".", document.currentScript.src).href;
  const $ = (selector) => document.querySelector(selector);
  const all = (selector) => [...document.querySelectorAll(selector)];
  const reduce = matchMedia("(prefers-reduced-motion: reduce)");
  const gallery = document.currentScript.dataset.gallery === "true";
  const [{ createPrism, directions, effects, durations }, font] =
    await Promise.all([
      import(base + "prism.js"),
      fetch(base + "aide-dots.json").then((response) => response.json()),
    ]);
  const key = "aide-mark";
  const ink = "currentColor";
  const palette = studio
    ? [
        "#ff9852",
        "#ef82a4",
        "#ab96f7",
        "#68bfe8",
        "#e5c953",
        "#66c8b5",
        "#ef8165",
      ]
    : colours;
  const repeat = (n, fn) => Array.from({ length: n }, (_, i) => fn(i)).join("");
  const path = (d, c = ink) =>
    `<path fill="${c}" fill-rule="evenodd" d="${d}"/>`;
  const group = (transform, content) =>
    `<g transform="${transform}">${content}</g>`;
  const svg = (w, content) =>
    `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${w} 70" role="img" aria-label="AIDE">${content}</svg>`;
  const slab = (x, y, w, h, c) =>
    path(`M${x} ${y}h${w}l${-h * 0.4} ${h}h${-w}Z`, c);
  const dot = (x, y, c, size = 8) =>
    `<rect x="${x}" y="${y}" width="${size}" height="${size}" rx="${size * 0.19}" fill="${c}"/>`;
  const bits = {
    A: [14, 17, 17, 31, 17, 17, 17],
    I: [7, 2, 2, 2, 2, 2, 7],
    D: [30, 17, 17, 17, 17, 17, 30],
    E: [31, 16, 16, 30, 16, 16, 31],
  };
  function matrix(text, color, slant = 0) {
    let cursor = 0,
      content = "";
    for (const letter of text) {
      const width = letter === "I" ? 3 : 5;
      content += repeat(7, (y) =>
        repeat(width, (x) =>
          bits[letter][y] & (1 << (width - x - 1))
            ? dot(
                cursor + x * 10 + slant * (6 - y) + 1,
                1 + y * 10,
                color(letter, x, y),
              )
            : "",
        ),
      );
      cursor += (width + 1) * 10;
    }
    return content;
  }
  const stripes = (width = 49) =>
    repeat(7, (i) => slab(28 - i * 4, i * 10 + 1, width, 8, palette[i]));
  const left = repeat(7, (i) =>
    slab(28 - i * 4, i * 10 + 1, 12, 8, palette[i]),
  );
  const smallA = svg(
    78,
    left + path("M42 1H52L78 69H62L53 45H25L30 32H48Z", palette[6]),
  );
  const letterA = "M0 69L27 1H45L72 69H55L50 55H22L17 69ZM27 42H45L36 17Z";
  const ide = [
    "M0 1H15V69H0Z",
    "M25 1H52Q86 1 86 35T52 69H25ZM41 15V55H51Q70 55 70 35T51 15Z",
    "M96 1H148V15H112V28H143V41H112V55H148V69H96Z",
  ];
  const solidIDE = (color) => ide.map((d, i) => path(d, color(i))).join("");
  const slope = "translate(26 0) skewX(-21.8)";
  // Match the inset letters to the bottom three steps.
  const inset = group(
    "translate(25 43) skewX(-21.8) scale(.23 .37)",
    solidIDE((i) => palette[i + 4]),
  );
  const arch = path("M42 1H58L85 69H72L60 39H27L30 30H56L48 10H38Z");
  const stripedA =
    repeat(7, (i) =>
      slab(
        28 - i * 4,
        i * 10 + 1,
        [31, 15, 15, 42, 15, 15, 15][i],
        8,
        palette[i],
      ),
    ) + path("M46 11H59L82 69H68Z");
  const beads = repeat(
    7,
    (i) =>
      `<circle cx="${29 - i * 4}" cy="${5 + i * 10}" r="4.6" fill="${palette[i]}"/>`,
  );
  const roof = path("M36 1H55L83 69H71L58 38H22L25 29H54L46 10H32Z");
  const aligned = repeat(
    3,
    (i) =>
      `<clipPath id="slice${i}"><rect y="${41 + 10 * i}" width="90" height="8"/></clipPath><g clip-path="url(#slice${i})">${group(
        "translate(22 41) skewX(-21.8) scale(.24 .4)",
        solidIDE(() => palette[i + 4]),
      )}</g>`,
  );
  const steps = repeat(7, (i) => dot(25 - i * 4, 1 + i * 10, palette[i]));
  const wedge = path("M36 1H49L75 69H62L54 48H18L22 38H50Z");
  const designs = [
    [
      "In line",
      svg(84, beads + roof.replaceAll(ink, palette[2])),
      svg(84, beads + roof + aligned),
    ],
    [
      "Climb",
      svg(76, steps + wedge.replaceAll(ink, palette[3])),
      svg(
        205,
        steps +
          wedge +
          group(
            "translate(92 19) skewX(-21.8) scale(.73 .72)",
            solidIDE((i) => palette[i + 2]),
          ),
      ),
    ],
    [
      "Offset",
      svg(80, stripes(40)),
      svg(
        236,
        stripes(12) +
          group(
            "translate(48 0) scale(.83 1)",
            matrix("AIDE", () => ink, 4),
          ),
      ),
    ],
    ["Inset", smallA, svg(86, left + arch + inset)],
    [
      "Parallel",
      svg(80, stripes()),
      svg(
        262,
        stripes(13) +
          group(
            "translate(47 1) skewX(-21.8) scale(.94 .97)",
            path(letterA) +
              group(
                "translate(78 0)",
                solidIDE(() => ink),
              ),
          ),
      ),
    ],
    [
      "Seven rows",
      svg(
        77,
        matrix("A", (_, x, y) => palette[y], 4),
      ),
      svg(
        236,
        matrix("AIDE", (_, x, y) => (x === 0 || y === 0 ? palette[y] : ink), 4),
      ),
    ],
    [
      "Overhang",
      svg(84, stripedA.replaceAll(ink, palette[3])),
      svg(
        86,
        stripedA +
          group(
            "translate(28 43) skewX(-21.8) scale(.205 .37)",
            solidIDE(() => ink),
          ),
      ),
    ],
    [
      "Spectrum",
      svg(
        80,
        repeat(7, (i) =>
          slab(
            28 - i * 4,
            i * 10 + 1,
            [48, 47, 20, 46, 20, 20, 20][i],
            8,
            palette[i],
          ),
        ),
      ),
      svg(
        254,
        group(
          slope,
          repeat(
            7,
            (i) =>
              `<clipPath id="slice${i}"><rect y="${i * 10 + 1}" width="230" height="8"/></clipPath><g clip-path="url(#slice${i})">${path(letterA, palette[i])}${group(
                "translate(78 0)",
                solidIDE(() => palette[i]),
              )}</g>`,
          ),
        ),
      ),
    ],
    [
      "Signal",
      svg(
        76,
        repeat(7, (i) =>
          slab(
            28 - 4 * i,
            10 * i + 1,
            [22, 30, 38, 46, 54, 20, 20][i],
            8,
            palette[i],
          ),
        ),
      ),
      svg(
        300,
        left +
          path("M42 1H49L76 69H60L53 50H23L28 38H48L37 11Z") +
          group(
            "translate(87 1) scale(.99 .97)",
            matrix("IDE", (_, x, y) => (y === 6 ? palette[x] : ink), 4),
          ),
      ),
    ],
  ];
  // Match square-regular.svg, including the fifth-row crossbar and the
  // slightly shorter vertical dimension of each dot.
  function regular(text, paint, attributes) {
    let start = 0;
    return [...text]
      .map((letter, index) => {
        const width = letter === "I" ? 3 : 5;
        const rows =
          letter === "A" ? [14, 17, 17, 17, 31, 17, 17] : bits[letter];
        const result = repeat(7, (row) =>
          repeat(width, (column) => {
            if (!(rows[row] & (1 << (width - column - 1)))) return "";
            const x = start + column;
            const fill = paint(row, x, index);
            const pixel = path(
              `M${10 * x + 2.9} ${10 * row + 1.4}h4.2q.7 0 1.25 .5t.55 1.2v3.8q0 .7-.55 1.2t-1.25 .5h-4.2q-.7 0-1.25-.5t-.55-1.2v-3.8q0-.7.55-1.2t1.25-.5Z`,
              fill,
            );
            return attributes
              ? pixel.replace("<path ", `<path ${attributes(row, x)} `)
              : pixel;
          }),
        );
        start += width + 1;
        return result;
      })
      .join("");
  }
  const byRow = (row) => palette[row];
  const graphite = "#22201e";
  const plain = regular("AIDE", () => ink);
  const tile = (x, y, w, h, r, c) =>
    `<rect x="${x}" y="${y}" width="${w}" height="${h}" rx="${r}" fill="${c}"/>`;
  const badge = (content) =>
    svg(70, tile(0, 0, 70, 70, 12, graphite) + content);
  const rowA = regular("A", byRow);
  const prism = (i) => palette[[6, 0, 4, 5, 3, 2, 1][i]];
  const band = (width, paint) =>
    repeat(7, (i) => tile(0, 10 * i + 1, width, 8, 1.8, paint(i)));
  const channel = (row, x) =>
    x === [1, 4, 7, 10, 14, 16, 19][row] ? palette[row] : ink;
  const crest = repeat(7, (i) =>
    tile(1 + [0, 1, 2, 3, 2, 1, 0][i] * 10, 1 + i * 10, 28, 8, 2, palette[i]),
  );
  const keyColours = [palette[0], palette[2], palette[3], palette[5]];
  const keyRow = repeat(4, (i) => {
    const letter = "AIDE"[i];
    return (
      tile(i * 68, 6, 64, 63, 10, graphite) +
      tile(i * 68, 1, 64, 63, 10, keyColours[i]) +
      group(
        `translate(${i * 68 + (letter === "I" ? 21.5 : 14.5)} 8) scale(.7)`,
        regular(letter, () => graphite),
      )
    );
  });
  const grid = repeat(4, (i) =>
    tile((i % 2) * 37, Math.floor(i / 2) * 37, 33, 33, 6, keyColours[i]),
  );
  const eclipse = (text, width) => {
    const mask = regular(text, () => graphite);
    return band(width, byRow) + group("translate(5 0)", mask);
  };
  const stack = (text) =>
    repeat(7, (i) =>
      group(
        `translate(${6 - i} ${6 - i}) scale(.90)`,
        regular(text, () => palette[6 - i]),
      ),
    ) +
    group(
      "scale(.90)",
      regular(text, () => ink),
    );
  const flare = repeat(7, (i) =>
    group(`rotate(${(i * 360) / 7} 35 35)`, tile(30, 1, 10, 21, 2, palette[i])),
  );
  const ring = (row, x) =>
    palette[Math.min(6, Math.floor(Math.hypot(x - 10, row - 3) * 0.65))];
  const pulse = repeat(7, (i) =>
    tile(
      i * 10 + 1,
      35 - [11, 20, 30, 14, 34, 23, 9][i],
      8,
      2 * [11, 20, 30, 14, 34, 23, 9][i],
      2,
      palette[i],
    ),
  );
  const newStart = designs.length;
  designs.push(
    ["Key order", svg(50, rowA), svg(210, regular("AIDE", byRow))],
    ["Prism", svg(50, regular("A", prism)), svg(210, regular("AIDE", prism))],
    [
      "Night shift",
      badge(group("translate(15 7) scale(.8)", rowA)),
      svg(
        198,
        tile(0, 0, 198, 70, 10, graphite) +
          group("translate(15 7) scale(.8)", regular("AIDE", byRow)),
      ),
    ],
    ["Seven sparks", svg(58, crest), svg(210, regular("AIDE", channel))],
    ["Keycaps", svg(70, grid), svg(268, keyRow)],
    ["Punch tape", svg(60, eclipse("A", 60)), svg(220, eclipse("AIDE", 220))],
    [
      "Afterimage",
      svg(54, stack("A").replaceAll(ink, graphite)),
      svg(196, stack("AIDE")),
    ],
    ["Orbit", svg(70, flare), svg(210, regular("AIDE", ring))],
    [
      "Amplitude",
      svg(70, pulse),
      svg(296, pulse + group("translate(86 0)", plain)),
    ],
  );
  // Each row holds its colour until the wave reaches that column.
  // Embed the animation so the downloaded SVG also works on its own.
  const frames = repeat(
    7,
    (i) => `${(100 * i) / 7}%,${(100 * (i + 0.83)) / 7}%{fill:${prism(i)}}`,
  );
  const waveStyle = `<style>
    @keyframes aide-prism {${frames}100%{fill:${prism(0)}}}
    @media (prefers-reduced-motion: no-preference) {
      .prism-dot {animation:aide-prism 10.5s infinite;animation-delay:var(--phase);animation-play-state:var(--prism-state,running)}
    }
  </style>`;
  const wave =
    waveStyle +
    regular(
      "AIDE",
      prism,
      (row, x) => `class="prism-dot" style="--phase:${x * 42 - row * 1500}ms"`,
    );
  const motionIndex = designs.length;
  designs.push(["Prism wave", designs[newStart + 1][1], svg(210, wave)]);
  const pauseKey = "aide-prism-paused";
  function syncMotion() {
    const paused = sessionStorage.getItem(pauseKey) === "yes";
    document.documentElement.style.setProperty(
      "--prism-state",
      paused ? "paused" : "running",
    );
    const toggle = $("#pause-prism");
    if (toggle) toggle.textContent = paused ? "Play" : "Pause";
  }
  syncMotion();
  const slug = (name) => name.toLowerCase().replaceAll(" ", "-");
  const data = (source) =>
    "data:image/svg+xml;charset=utf-8," + encodeURIComponent(source);
  // Keep the grid coordinates independent of the SVG's rendered size.
  const pixelIndex = designs.length;
  designs.push(["Pixel Prism", designs[newStart + 1][1], svg(210, "")]);
  const settingsKey = "aide-prism-options";
  const defaults = () => ({
    text: "AIDE",
    cycleMs: 3500,
    hover: false,
    click: "replay",
    look: "soft",
    direction: "scatter",
    jitter: 0.75,
    seed: (Math.random() * 2 ** 32) >>> 0,
    durations: { ...durations },
    turns: 1.9,
    trail: true,
    strength: 1.4,
    palette: Array.from({ length: 7 }, (_, i) => prism(i)),
    paint: {},
  });
  const settings = Object.assign(
    defaults(),
    JSON.parse(sessionStorage.getItem(settingsKey) || "{}"),
  );
  settings.durations = { ...durations, ...settings.durations };
  if (settings.duration) {
    settings.durations.Swirl = settings.duration;
    delete settings.duration;
  }
  const save = () =>
    sessionStorage.setItem(settingsKey, JSON.stringify(settings));
  const effectKey = "aide-pixel-effect";
  const requestedEffect =
    new URLSearchParams(location.search).get("effect") ||
    sessionStorage.getItem(effectKey);
  let effect =
    effects.find((name) => slug(name) === requestedEffect) || "Ripple";
  if (requestedEffect) sessionStorage.setItem(effectKey, slug(effect));
  const looks = document.createElement("link");
  looks.rel = "stylesheet";
  looks.href = base + "prism.css";
  document.head.append(looks);
  const engine = createPrism(font, { ...settings, effect });
  let unmount;
  function motionOptions() {
    $(".colour-motion").hidden = effect === "Still";
    $(".motion-options").hidden = !durations[effect];
    for (const id of ["#turns", "#trail"])
      $(id).parentElement.hidden = effect !== "Swirl";
    $("#strength").parentElement.hidden = effect === "Swirl";
    const input = $("#travel");
    if (durations[effect]) {
      $("#motion-label").textContent = effect + " time";
      input.value = settings.durations[effect] / 1000;
      const display = () =>
        (input.nextElementSibling.value = input.value + " s");
      display();
      input.oninput = () => {
        settings.durations[effect] = Number(input.value) * 1000;
        display();
        save();
      };
      input.onchange = () => {
        engine.set({ durations: settings.durations });
        engine.replay();
      };
    }
    for (const b of all("button[data-effect]"))
      b.setAttribute("aria-pressed", b.dataset.effect === effect);
  }
  function updatePixels() {
    engine.set({ ...settings, effect });
    labelBrand();
    if (gallery) motionOptions();
  }
  const brand = $("#brand"),
    icon = $('link[rel="icon"]');
  const original = brand.innerHTML,
    originalIcon = icon.href;
  function labelBrand() {
    const replay =
      brand.querySelector("[data-pixel]") &&
      durations[effect] &&
      !reduce.matches &&
      (settings.click === "replay" ||
        (settings.click === "auto" &&
          document.body.classList.contains("home")));
    brand.setAttribute(
      "aria-label",
      replay ? "Replay AIDE animation" : "AIDE home",
    );
    brand.title = brand.getAttribute("aria-label");
  }
  reduce.addEventListener("change", labelBrand);
  function apply(index) {
    const design = designs[index];
    unmount?.();
    unmount = undefined;
    brand.classList.toggle(
      "prism-brand",
      index === pixelIndex || index === motionIndex || index === newStart + 1,
    );
    if (design) {
      brand.innerHTML = design[2].replaceAll("slice", "header-slice");
      brand.querySelector("svg").style.cssText =
        "height:var(--wordmark-height);max-width:24vw;width:auto;stroke:none";
      if (index === pixelIndex) {
        unmount = engine.mount(brand.querySelector("svg"), brand, {
          atDestination: document.body.classList.contains("home"),
        });
      }
      icon.href = data(design[1]);
      sessionStorage.setItem(key, index);
    } else {
      brand.innerHTML = original;
      icon.href = originalIcon;
      sessionStorage.removeItem(key);
    }
    labelBrand();
    all(".sample button[data-index]").forEach((b) => {
      const i = Number(b.dataset.index);
      b.setAttribute("aria-pressed", i === index);
      b.textContent = i === index ? "In use" : "Try in header";
    });
  }
  if (gallery) {
    document.title = "Logo studies · AIDE";
    document.body.classList.remove("home");
    document.body.classList.add("interior", "studies");
    document.querySelector(".back")?.remove();
    window.onpointermove =
      window.onscroll =
      window.onkeydown =
      window.onresize =
        null;
    document.documentElement.onpointerleave = null;
    const sheet = document.createElement("link");
    sheet.rel = "stylesheet";
    sheet.href = base + "marks.css";
    document.head.append(sheet);
    const samples = designs.map(([name, fav, word], i) => {
      const download = (label, svg) =>
        `<a download="aide-${slug(name)}-${label}.svg" href="${data(svg)}">${label} ↓</a>`;
      const proof = (t) =>
        i === motionIndex || i === pixelIndex
          ? word.replace("<svg ", '<svg class="word" ')
          : `<img class="word" src="${data(word.replaceAll(ink, t === "day" ? "#24251f" : "#fcf4e5"))}" alt="AIDE">`;
      return `<section class="sample" id="${slug(name)}">
    <div class="proof">${["day", "night"].map((t) => `<div class="${t}"><img width="64" height="64" src="${data(fav)}" alt="">${proof(t)}</div>`).join("")}</div>
    <div class="spec"><h2>${name}</h2>${i === motionIndex ? '<button id="pause-prism">Pause</button>' : ""}<div class="sizes">${[16, 24, 32].map((size) => `<img alt="${size}px" width="${size}" height="${size}" src="${data(fav)}">`).join("")}</div></div>
    <div class="save"><button data-index="${i}">Try in header</button>${download("Icon", fav)}${download("Wordmark", word)}</div></section>`;
    });
    const experiment = samples.pop();
    samples.splice(newStart + 2, 0, samples.pop());
    $("main").innerHTML =
      `<div class="intro"><div><h1>Logo studies</h1><p>Key order follows the seven Console buttons from top to bottom. Try any pairing in this tab.</p></div><div>${studio ? '<a href="./prism.html">Embed example ↗</a>' : `<a href="${base}">Home ↗</a>`}<button id="reset-mark">Restore original</button></div></div><div class="pixel-lab">${experiment}<div><h2>Move the dots</h2><p>Click either wordmark to replay the motion. Shuffle changes the wave’s starting point and angle. Variation shifts individual dots out of sync.</p><div class="effects">${effects.map((name) => `<button data-effect="${name}">${name}</button>`).join("")}</div><div class="pixel-controls">
    <label>Word <input type="text" maxlength="32" id="pixel-word" autocomplete="off" spellcheck="false"></label>
    <div class="palette-actions"><strong>Palette</strong><button id="palette-add">Add colour</button><button id="palette-remove">Remove last</button><button id="palette-flip">Reverse</button></div>
    <div id="pixel-colours"></div>
    <details><summary>Edit colour array</summary><textarea id="palette-array" rows="3" aria-label="Colour array" spellcheck="false"></textarea><button id="palette-apply">Apply array</button><span role="status" id="palette-status"></span></details>
    <div class="colour-motion">
    <label>Direction <select id="direction">${directions.map((d) => `<option value="${d}">${d[0].toUpperCase() + d.slice(1)}</option>`).join("")}</select><button id="shuffle">Shuffle</button></label>
    <label>Variation <input id="variation" type="range" min="0" max="1" step=".01"><output for="variation"></output></label>
    <label>Colour cycle <input id="cycle" type="range" min="2" max="30" step=".5"><output for="cycle"></output></label>
    </div>
    <div class="motion-options">
    <label><span id="motion-label"></span><input id="travel" type="range" min=".2" max="6" step=".1"><output for="travel"></output></label>
    <label>Movement <input id="strength" type="range" min=".1" max="2" step=".1"><output for="strength"></output></label>
    <label>Rotations <input id="turns" type="range" min=".5" max="4" step=".1"><output for="turns"></output></label>
    <label>Show trails <input id="trail" type="checkbox"></label>
    </div>
    <label>Dot styling <select id="dot-look"><option value="plain">Original</option><option value="soft">Soft shadow</option><option value="strong">Strong shadow</option><option value="raised">Raised</option><option value="round">Round lights</option><option value="outline">Outline</option></select></label>
    <label>Header click <select id="header-click"><option value="auto">Replay on home, link elsewhere</option><option value="follow">Always go home</option><option value="replay">Always replay</option></select></label>
    <label>Replay on hover <input type="checkbox" id="hover-play"></label>
    <div class="brush"><label><input type="checkbox" id="painting"> Paint dots</label><input id="brush" type="color" value="#ff7755" aria-label="Brush colour"><button id="clear-paint">Clear paint</button><button id="pixel-reset">Restore Ripple</button></div>
    <div class="prism-files"><a id="pixel-config" download="prism.json">Settings ↓</a><a href="${base}prism.js" download="prism.js">Engine ↓</a><a href="${base}aide-dots.json" download="aide-dots.json">Glyphs ↓</a><a href="${base}prism.css" download="prism.css">Styles ↓</a></div>
    </div><p class="export-note">The SVG saves a still frame. Link the optional stylesheet to keep your dot styling.</p><p class="motion-note">Motion follows your device’s reduced motion setting.</p></div></div><div class="samples">${samples.slice(newStart).join("")}</div><h2 class="earlier">Earlier studies</h2><div class="samples">${samples.slice(0, newStart).join("")}</div>`;
    all(".sample button[data-index]").forEach(
      (b) => (b.onclick = () => apply(Number(b.dataset.index))),
    );
    syncMotion();
    $("#pause-prism").onclick = () => {
      sessionStorage.setItem(
        pauseKey,
        sessionStorage.getItem(pauseKey) === "yes" ? "no" : "yes",
      );
      syncMotion();
    };
    all("#pixel-prism svg.word").forEach((node) => engine.mount(node));
    setupEditor();
    for (const b of all("button[data-effect]"))
      b.onclick = () => {
        if (effect === b.dataset.effect) {
          engine.replay();
          return;
        }
        effect = b.dataset.effect;
        sessionStorage.setItem(effectKey, slug(effect));
        updatePixels();
      };
    updatePixels();
    $("#reset-mark").onclick = () => apply(-1);
  }
  function setupEditor() {
    const lab = $(".pixel-lab"),
      word = $("#pixel-word"),
      brush = $("#brush"),
      painting = $("#painting");
    function recolour() {
      engine.set(settings);
      labelBrand();
      save();
    }
    word.value = settings.text;
    word.oninput = () => {
      settings.text = word.value.trim() || "AIDE";
      settings.paint = {};
      recolour();
    };
    const array = $("#palette-array");
    function paletteInputs() {
      array.value = JSON.stringify(settings.palette);
      $("#palette-remove").disabled = settings.palette.length === 1;
      $("#pixel-colours").replaceChildren(
        ...settings.palette.map((colour, i) => {
          const input = document.createElement("input");
          input.type = "color";
          input.value = colour;
          input.setAttribute("aria-label", "Palette colour " + (i + 1));
          input.oninput = () => {
            settings.palette[i] = input.value;
            array.value = JSON.stringify(settings.palette);
            recolour();
          };
          return input;
        }),
      );
    }
    function paletteChanged() {
      $("#palette-status").textContent = "";
      paletteInputs();
      recolour();
    }
    $("#palette-apply").onclick = () => {
      try {
        const values = JSON.parse(array.value);
        if (
          !Array.isArray(values) ||
          !values.length ||
          !values.every(
            (v) => typeof v === "string" && /^#[0-9a-f]{6}$/i.test(v),
          )
        )
          throw Error();
        settings.palette = values;
        paletteChanged();
      } catch {
        $("#palette-status").textContent =
          'Use an array like ["#ff9955","#1177aa"].';
      }
    };
    $("#palette-add").onclick = () => {
      settings.palette.push(brush.value);
      paletteChanged();
    };
    $("#palette-remove").onclick = () => {
      if (settings.palette.length > 1) settings.palette.pop();
      paletteChanged();
    };
    $("#palette-flip").onclick = () => {
      settings.palette.reverse();
      paletteChanged();
    };
    $("#pixel-config").onclick = (e) => {
      e.currentTarget.href =
        "data:application/json;charset=utf-8," +
        encodeURIComponent(JSON.stringify({ ...settings, effect }, null, 2));
    };
    const direction = $("#direction");
    direction.onchange = () => {
      settings.direction = direction.value;
      recolour();
    };
    $("#shuffle").onclick = () => {
      settings.seed = (Math.random() * 2 ** 32) >>> 0;
      direction.value = settings.direction = "random";
      recolour();
    };
    function slider(id, value, unit, change, replay = false) {
      const input = $(id);
      input.value = value;
      const display = () =>
        (input.nextElementSibling.value =
          unit === "%"
            ? Math.round(input.value * 100) + "%"
            : input.value + unit);
      display();
      input.oninput = () => {
        change(Number(input.value));
        display();
        recolour();
      };
      input.onchange = () => {
        if (replay) engine.replay();
      };
    }
    function controls() {
      paletteInputs();
      direction.value = settings.direction;
      $("#dot-look").value = settings.look;
      $("#dot-look").onchange = (e) => {
        settings.look = e.target.value;
        engine.set({ look: settings.look });
        save();
      };
      $("#header-click").value = settings.click;
      $("#header-click").onchange = (e) => {
        settings.click = e.target.value;
        recolour();
      };
      $("#hover-play").checked = settings.hover;
      $("#hover-play").onchange = (e) => {
        settings.hover = e.target.checked;
        recolour();
      };
      slider("#variation", settings.jitter, "%", (v) => (settings.jitter = v));
      slider(
        "#cycle",
        settings.cycleMs / 1000,
        " s",
        (v) => (settings.cycleMs = v * 1000),
      );
      slider(
        "#strength",
        settings.strength,
        "×",
        (v) => (settings.strength = v),
        true,
      );
      slider("#turns", settings.turns, "", (v) => (settings.turns = v), true);
      $("#trail").checked = settings.trail;
      $("#trail").onchange = (e) => {
        settings.trail = e.target.checked;
        recolour();
        engine.replay();
      };
      motionOptions();
    }
    controls();
    painting.onchange = () => {
      lab.classList.toggle("painting", painting.checked);
      engine.set({ interactive: !painting.checked });
      if (painting.checked) engine.cancel();
    };
    brush.oninput = () => {
      painting.checked = true;
      painting.onchange();
    };
    for (const node of all("#pixel-prism svg.word")) {
      node.onclick = (e) => {
        const i = e.target.dataset.pixel;
        if (!painting.checked || i === undefined) return;
        if (settings.paint[i] === brush.value) delete settings.paint[i];
        else settings.paint[i] = brush.value;
        recolour();
      };
    }
    $("#clear-paint").onclick = () => {
      settings.paint = {};
      recolour();
    };
    $("#pixel-reset").onclick = () => {
      Object.assign(settings, defaults());
      painting.checked = false;
      painting.onchange();
      word.value = settings.text;
      effect = "Ripple";
      controls();
      sessionStorage.removeItem(effectKey);
      save();
      updatePixels();
    };
    const download = $("#pixel-prism .save a:last-child");
    download.onclick = () => {
      const copy = $("#pixel-prism svg.word").cloneNode(true);
      copy.querySelector(".prism-trails")?.remove();
      copy.querySelectorAll("rect").forEach((el) => {
        el.removeAttribute("transform");
      });
      copy.classList.remove("word");
      download.href = data(copy.outerHTML);
    };
  }
  const requested = new URLSearchParams(location.search).get("mark");
  const match = designs.findIndex(([name]) => slug(name) === requested);
  apply(
    match >= 0
      ? match
      : Number(sessionStorage.getItem(key) ?? (studio ? pixelIndex : -1)),
  );
})();
