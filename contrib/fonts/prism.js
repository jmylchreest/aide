// Coordinates are in AIDE Dots grid units. Keep the same baseline for
// accents, descenders and punctuation, trimming empty side bearings.
export function layout(text, { glyphs, offsets }) {
  let cursor = 0,
    top = 0,
    bottom = 6;
  const dots = [];
  for (const [letter, char] of [...text.normalize("NFC")].entries()) {
    const rows = (glyphs[char] ?? glyphs["?"])
      .match(/../g)
      .map((hex) => parseInt(hex, 16));
    const mask = rows.reduce((a, b) => a | b, 0);
    if (!mask) {
      cursor += 4;
      continue;
    }
    const left = 4 - Math.floor(Math.log2(mask));
    const right = 4 - Math.log2(mask & -mask);
    rows.forEach((bits, row) => {
      const y = row - (offsets[char] ?? 0);
      for (let column = left; column <= right; column++) {
        if (bits & (16 >> column)) {
          dots.push({
            letter,
            char,
            column,
            row,
            x: cursor + column - left,
            y,
          });
          top = Math.min(top, y);
          bottom = Math.max(bottom, y);
        }
      }
    });
    cursor += right - left + 2;
  }
  return {
    dots,
    width: Math.max(1, cursor - 1) * 10,
    height: (bottom - top + 1) * 10,
    top: top * 10,
  };
}

const ns = "http://www.w3.org/2000/svg";
function makeTile() {
  const tile = document.createElementNS(ns, "rect");
  for (const [name, value] of Object.entries({
    width: 7.8,
    height: 7.2,
    rx: 1.9,
    ry: 1.7,
  }))
    tile.setAttribute(name, value);

  tile.classList.add("prism-pixel");
  return tile;
}
export function draw(node, text, font) {
  const tile = makeTile();
  const { dots, width, height, top } = layout(text, font);
  node.setAttribute("viewBox", `0 ${top} ${width} ${height}`);
  node.setAttribute("aria-label", text);
  node.classList.add("prism-word");
  node.replaceChildren();
  let letter;
  for (const [i, dot] of dots.entries()) {
    if (letter?.dataset.letter !== String(dot.letter)) {
      letter = document.createElementNS(ns, "g");
      letter.classList.add("prism-letter");
      letter.dataset.letter = dot.letter;
      letter.dataset.char = dot.char;
      node.append(letter);
    }
    const el = tile.cloneNode();
    el.dataset.column = dot.column;
    el.dataset.row = dot.row;
    el.setAttribute("x", dot.x * 10 + 1.1);
    el.setAttribute("y", dot.y * 10 + 1.4);
    el.dataset.pixel = i;
    el.dataset.x = dot.x;
    el.dataset.y = dot.y;
    dot.el = el;
    letter.append(el);
  }
  return dots;
}

// Precompute spatial phases and colour transitions once per configuration.
// Time always advances through the palette in the order supplied.
export const directions = [
  "random",
  "rows",
  "up",
  "down",
  "left",
  "right",
  "diagonal",
  "radial",
  "scatter",
];
export function createPainter(
  dots,
  {
    palette,
    cycleMs = 10500,
    direction = "rows",
    jitter = 0,
    angleDeg,
    origin,
    startIndex,
    seed = 0,
    paint = {},
    colourAt,
    blend = 0.17,
  },
) {
  if (
    !Array.isArray(palette) ||
    !palette.length ||
    palette.some((c) => typeof c !== "string" || !c.trim())
  )
    throw new TypeError("Expected a non-empty array of colours");
  if (!(cycleMs > 0 && Number.isFinite(cycleMs)))
    throw new RangeError("Invalid cycle duration");
  if (!directions.includes(direction))
    throw new RangeError("Unknown colour direction");
  let state = seed >>> 0;
  function random() {
    state = (Math.imul(1664525, state) + 1013904223) >>> 0;
    return state / 4294967296;
  }
  const n = palette.length;
  let width = 1;
  for (const dot of dots) width = Math.max(width, dot.x);
  const angle = ((angleDeg ?? random() * 360) * Math.PI) / 180;
  const originX = origin?.[0] ?? random() * width,
    originY = origin?.[1] ?? random() * 6;
  const start = startIndex ?? random() * n;
  const phases = dots.map(({ x, y }) => {
    let offset;
    switch (direction) {
      case "rows":
        offset = y - (0.56 * x) / width;
        break;
      case "up":
        offset = y;
        break;
      case "down":
        offset = -y;
        break;
      case "left":
        offset = x;
        break;
      case "right":
        offset = -x;
        break;
      case "diagonal":
        offset = (x + y) * 0.6;
        break;
      case "radial":
        offset = -Math.hypot(x - originX, y - originY);
        break;
      case "scatter":
        offset = random() * n;
        break;
      case "random":
        offset =
          start +
          ((x - originX) * Math.cos(angle) + (y - originY) * Math.sin(angle)) *
            0.72;
        break;
    }
    return (((offset + (random() - 0.5) * jitter * n) % n) + n) % n;
  });
  const shades = palette.map((a, i) => {
    const b = palette[(i + 1) % n];
    return Array.from({ length: 101 }, (_, percent) =>
      percent === 0
        ? a
        : percent === 100
          ? b
          : `color-mix(in srgb, ${a}, ${b} ${percent}%)`,
    );
  });
  const fade = Math.max(0, Math.min(1, blend));
  return function render(elapsed) {
    const phase = ((elapsed % cycleMs) * n) / cycleMs;
    for (let i = 0; i < dots.length; i++) {
      const dot = dots[i];
      const position = phases[i] + phase;
      const band = Math.floor(position);
      const row = band >= n ? band - n : band;
      const fraction = position - band;
      const fill =
        paint[i] ??
        colourAt?.(dot, elapsed, i) ??
        (fraction <= 1 - fade
          ? palette[row]
          : shades[row][Math.round((100 * (fraction + fade - 1)) / fade)]);
      if (dot.fill !== fill) {
        dot.fill = fill;
        dot.el.setAttribute("fill", fill);
      }
    }
  };
}

// Three translucent strokes sample successively older points along each
// orbit. Remove them altogether once the letters have settled.
function swirl(node, dots, duration, turns, trail, reduce) {
  const { width, height, y } = node.viewBox.baseVal;
  const cx = width / 2,
    cy = y + height / 2;
  const trails = document.createElementNS(ns, "g");
  trails.classList.add("prism-trails");
  trails.setAttribute("pointer-events", "none");
  trails.setAttribute("fill", "none");
  trails.setAttribute("stroke-linecap", "round");
  node.prepend(trails);
  const particles = dots.map(({ x, y, el }, i) => {
    const tail = (trail ? [0.48, 0.24, 0.09] : []).map((opacity, j) => {
      const line = document.createElementNS(ns, "path");
      line.classList.add("prism-trail");
      line.dataset.pixel = i;
      line.dataset.segment = j;
      line.setAttribute("opacity", opacity);
      line.setAttribute("stroke-width", 5 - j * 1.6);
      trails.append(line);
      return line;
    });
    const tx = x * 10 + 5,
      ty = y * 10 + 5;
    const seed = i * 2.39996;
    const radius = 0.42 + 0.56 * (((i * 37) % 67) / 67);
    function position(t) {
      const orbit = seed + Math.PI * 2 * turns * (1 - (1 - t) ** 1.55);
      const u = Math.max(0, Math.min(1, (t - 0.48) / 0.52));
      const lock = u * u * (3 - 2 * u);
      const r = radius * (0.4 + 0.6 * Math.sin(t * Math.PI));
      return [
        tx + (cx + Math.cos(orbit) * cx * r - tx) * (1 - lock),
        ty + (cy + Math.sin(orbit) * height * 0.48 * r - ty) * (1 - lock),
      ];
    }
    let colour;
    return (progress) => {
      const t = Math.min(1, progress * (1 + 0.09 * Math.sin(seed) ** 2));
      let point = position(t);
      el.setAttribute(
        "transform",
        `translate(${point[0] - tx} ${point[1] - ty})`,
      );
      if (colour !== el.getAttribute("fill")) {
        colour = el.getAttribute("fill");
        for (const line of tail) line.setAttribute("stroke", colour);
      }
      for (let j = 0; j < tail.length; j++) {
        const line = tail[j];
        const last = position(Math.max(0, t - (j + 1) * 0.018));

        line.setAttribute("d", `M${point} L${last}`);
        point = last;
      }
    };
  });
  let frame;
  const start = performance.now();
  function stop() {
    cancelAnimationFrame(frame);
    for (const { el } of dots) el.removeAttribute("transform");
    trails.remove();
  }
  function tick(now) {
    const progress = Math.max(0, (now - start) / duration);
    if (progress >= 1 || reduce.matches || document.hidden) return stop();
    for (const move of particles) move(progress);
    frame = requestAnimationFrame(tick);
  }
  tick(start);
  return stop;
}

export const durations = {
  Swirl: 2200,
  Wave: 1600,
  Rattle: 680,
  Ripple: 1600,
  "Matrix rain": 1700,
  "Block drop": 1850,
  "Punch tape": 1350,
  Typewriter: 1250,
  Weave: 1400,
  Flip: 1100,
};
export const effects = [...Object.keys(durations), "Colour only", "Still"];

// Normalise each sequence so the last strike settles at the requested time,
// even for words with narrow letters, spaces or accented characters.
function assemble(node, dots, effect, duration, strength, motions) {
  const sequence = (targets, rank, fraction, frames) => {
    const positions = targets.map(rank);
    const first = Math.min(...positions),
      span = Math.max(...positions) - first;
    const travel = span ? duration * fraction : duration;
    targets.forEach((target, i) => {
      const el = target.el ?? target;
      el.style.transformBox = "fill-box";
      const delay = span
        ? ((positions[i] - first) / span) * (duration - travel)
        : 0;
      motions.push(
        el.animate(frames(target), {
          id: "prism-motion",
          delay,
          duration: travel,
          fill: "backwards",
        }),
      );
    });
  };
  const frame = (x, y, opacity = 1, scale = 1) => ({
    opacity,
    transform: `translate(${x * strength}px,${y * strength}px) scaleY(${scale})`,
    transformOrigin: "center",
  });
  const rest = frame(0, 0);
  switch (effect) {
    case "Typewriter": {
      const letters = [...node.querySelectorAll(".prism-letter")];
      sequence(
        letters,
        (el) => Number(el.dataset.letter),
        Math.min(0.55, 1.35 / letters.length),
        () => [
          frame(-1, -9, 0, 1.18),
          frame(0, 1.6, 1, 0.8),
          frame(1, -0.7, 1, 1.04),
          frame(-0.7, 0.4),
          frame(0.3, 0),
          rest,
        ],
      );
      break;
    }
    case "Punch tape":
      sequence(
        dots,
        (d) => d.x,
        0.12,
        () => [
          frame(0, -3, 0, 0.1),
          frame(0, 0.8, 1, 1.13),
          frame(0, -0.3, 1, 0.95),
          rest,
        ],
      );
      break;
    case "Matrix rain":
      sequence(
        dots,
        (d) => d.y + ((d.x * 17 + 3) % 11),
        0.34,
        () => [
          frame(0, -27, 0),
          frame(0, -12, 0.25),
          { ...frame(0, 0), filter: "brightness(2.2)" },
          rest,
        ],
      );
      break;
    case "Block drop":
      sequence(
        dots,
        (d) => -Math.floor(d.y / 2) * 3 + (Math.floor(d.x / 3) % 3),
        0.36,
        (d) => {
          const side = Math.floor(d.x / 3) % 2 ? 10 : -10;
          return [
            frame(side, -40, 0),
            frame(side, -30, 0.7),
            frame(0, -20),
            frame(0, -10),
            frame(0, 0),
            frame(0, -1),
            rest,
          ].map((f) => ({ ...f, easing: "steps(1,end)" }));
        },
      );
      break;
    case "Weave":
      sequence(
        dots,
        (d) => (d.y % 2 ? -d.x : d.x),
        0.48,
        (d) => {
          const side = d.y % 2 ? 1 : -1;
          return [
            frame(side * 32, 0, 0),
            frame(side * 14, side * 4, 0.6),
            frame(-side * 2, -side * 2),
            rest,
          ];
        },
      );
      break;
    case "Flip":
      sequence(
        dots,
        (d) => d.x + d.y,
        0.32,
        () => [
          frame(0, 0, 0, 0),
          frame(0, 0, 1, -1),
          frame(0, 0, 1, 0),
          frame(0, 0, 1, 1 + 0.15 * strength),
          rest,
        ],
      );
      break;
    default:
      return false;
  }
  return true;
}

// All mounted copies share a single colour clock. No timers run for hidden
// or static marks. Positional effects only run on entry or explicit replay.
export function createPrism(font, options = {}) {
  const reduce = matchMedia("(prefers-reduced-motion: reduce)");
  const views = new Map();
  let config = {
    text: "AIDE",
    palette: ["currentColor"],
    cycleMs: 10500,
    seed: Math.random() * 2 ** 32,
    direction: "random",
    jitter: 0.08,
    effect: "Colour only",
    durations: {},
    turns: 1.9,
    trail: true,
    strength: 1,
    fps: 30,
    hover: false,
    click: "auto",
    autoplay: true,
    ...options,
  };
  let frame = 0,
    last = 0,
    elapsed = 0;
  function schedule() {
    if (
      !frame &&
      !document.hidden &&
      !reduce.matches &&
      config.effect !== "Still" &&
      (config.palette.length > 1 || config.colourAt)
    ) {
      for (const view of views.values())
        if (view.visible) {
          frame = requestAnimationFrame(tick);
          break;
        }
    }
  }
  function tick(now) {
    frame = 0;
    if (reduce.matches || document.hidden || config.effect === "Still") return;
    if (now - last >= 1000 / config.fps - 1) {
      elapsed += last ? now - last : 0;
      last = now;
      for (const view of views.values()) if (view.visible) view.paint(elapsed);
    }
    schedule();
  }
  function mount(node, trigger = node, { atDestination } = {}) {
    views.get(node)?.dispose();
    let dots = draw(node, config.text, font);
    let stopSwirl,
      entered = false;
    const motions = [];
    function cancel() {
      stopSwirl?.();
      stopSwirl = null;
      for (const motion of motions) motion.cancel();
      motions.length = 0;
    }
    function play(event) {
      cancel();
      const { effect, strength } = config;
      if (
        !view.visible ||
        reduce.matches ||
        document.hidden ||
        !durations[effect]
      )
        return;
      const duration = config.durations[effect] ?? durations[effect];
      if (effect === "Swirl") {
        stopSwirl = swirl(
          node,
          dots,
          duration,
          config.turns,
          config.trail,
          reduce,
        );
        return;
      }
      if (assemble(node, dots, effect, duration, strength, motions)) return;
      const box = node.viewBox.baseVal;
      const origin =
        event?.type === "pointerenter" ||
        (event?.type === "click" && event.detail)
          ? new DOMPoint(event.clientX, event.clientY).matrixTransform(
              node.getScreenCTM().inverse(),
            )
          : new DOMPoint(box.width / 2, box.y + box.height / 2);
      const reach = Math.max(
        1,
        Math.hypot(
          Math.max(origin.x, box.width - origin.x),
          Math.max(origin.y - box.y, box.height + box.y - origin.y),
        ) / 10,
      );
      for (const { el, x, y } of dots) {
        const dx = x + 0.5 - origin.x / 10,
          dy = y + 0.5 - origin.y / 10;
        const distance = Math.hypot(dx, dy);
        let stagger = (x * 10) / box.width,
          offsets = [
            [0, -6],
            [0, -10],
            [0, 3],
            [0, 1],
          ];
        if (effect === "Rattle") {
          stagger = distance / reach;
          const angle = Math.random() * 2 * Math.PI;
          offsets = [6, -5, 3, -2].map((k) => [
            k * Math.cos(angle),
            k * Math.sin(angle),
          ]);
        } else if (effect === "Ripple") {
          stagger = distance / reach;
          offsets = [2, 9, -3, 1].map((k) => [
            (k * dx) / (distance + 1),
            (k * dy) / (distance + 1),
          ]);
        }
        const frames = [[0, 0], ...offsets, [0, 0]].map(([x, y]) => ({
          transform: `translate(${x * strength}px,${y * strength}px)`,
        }));
        motions.push(
          el.animate(frames, {
            id: "prism-motion",
            delay: stagger * duration * 0.45,
            duration: duration * 0.55,
            easing: "ease-in-out",
          }),
        );
      }
    }
    const observer = new IntersectionObserver(([entry]) => {
      view.visible = entry.isIntersecting;
      if (view.visible) {
        view.paint(elapsed);
        if (!entered && config.autoplay) play();
        entered = true;
        schedule();
      } else cancel();
    });
    function interact(event) {
      if (
        config.interactive === false ||
        reduce.matches ||
        event.defaultPrevented ||
        !durations[config.effect]
      )
        return;
      if (event.type === "pointerenter") {
        if (config.hover && event.pointerType !== "touch") play(event);
        return;
      }
      // Keep modified clicks, downloads, other tabs and fragment links native.
      if (
        event.button !== 0 ||
        event.metaKey ||
        event.ctrlKey ||
        event.shiftKey ||
        event.altKey
      )
        return;
      const link = trigger.closest("a[href]");
      if (link) {
        if (
          config.click === "follow" ||
          link.hasAttribute("download") ||
          (link.target && link.target !== "_self")
        )
          return;
        if (
          config.click !== "replay" &&
          !(atDestination ?? link.href === location.href)
        )
          return;
        event.preventDefault();
      }
      play(event);
    }
    const view = {
      visible: false,
      play,
      cancel,
      refresh(redraw) {
        if (redraw) {
          cancel();
          dots = draw(node, config.text, font);
        }
        node.dataset.look = config.look ?? "plain";
        node.dataset.effect = config.effect.toLowerCase().replaceAll(" ", "-");
        for (let i = 0; i < dots.length; i++)
          dots[i].el.toggleAttribute("data-painted", config.paint?.[i] != null);
        view.paint = createPainter(dots, config);
        view.paint(elapsed);
      },
      dispose() {
        cancel();
        observer.disconnect();
        trigger.removeEventListener("pointerenter", interact);
        trigger.removeEventListener("click", interact);
        views.delete(node);
      },
    };
    view.refresh(false);
    views.set(node, view);
    trigger.addEventListener("pointerenter", interact);
    trigger.addEventListener("click", interact);
    observer.observe(node);
    return view.dispose;
  }
  function replay() {
    for (const view of views.values()) view.play();
  }
  function cancel() {
    for (const view of views.values()) view.cancel();
  }
  function set(patch) {
    const previous = config;
    config = {
      ...config,
      ...patch,
      durations: { ...previous.durations, ...patch.durations },
    };
    const redraw = previous.text !== config.text;
    if (redraw && !patch.paint) config.paint = {};
    if (config.cycleMs !== previous.cycleMs)
      elapsed *= config.cycleMs / previous.cycleMs;
    if (config.effect === "Still" || reduce.matches) elapsed = 0;
    for (const view of views.values()) view.refresh(redraw);
    if (redraw || previous.effect !== config.effect) replay();
    schedule();
  }
  function visibility() {
    if (document.hidden || reduce.matches) {
      cancelAnimationFrame(frame);
      frame = last = 0;
      cancel();
      if (reduce.matches) set({});
    } else schedule();
  }
  document.addEventListener("visibilitychange", visibility);
  reduce.addEventListener("change", visibility);
  function destroy() {
    for (const view of views.values()) view.dispose();
    cancelAnimationFrame(frame);
    frame = 0;
    document.removeEventListener("visibilitychange", visibility);
    reduce.removeEventListener("change", visibility);
  }
  return { mount, set, replay, cancel, destroy };
}
