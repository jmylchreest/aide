# Pixel Prism

Run the simulator from the repository root with Python 3.

```sh
python3 -m http.server 8490 --bind 127.0.0.1 --directory contrib/fonts
```

Open [Logo studies](http://127.0.0.1:8490/studio.html). The simulator uses local files and needs HTTP for module and glyph loading. It works independently of Colophon.

Select an effect or click a preview to replay it. Punch tape stamps one column at a time. Typewriter strikes a whole letter and lets it recoil. Choose **Restore Ripple** to recover the original palette, timing and dot style. Settings last for the tab session. Download **Settings** to keep a configuration. For direct links, append a slug such as `?effect=punch-tape` to the page URL.

## Embed a wordmark

Serve [prism.html](prism.html), [prism.js](prism.js) and [aide-dots.json](aide-dots.json) together over HTTP. Include [prism.css](prism.css) for the optional presets. The module uses browser APIs and has no package dependencies. Running the font builder also refreshes the glyph JSON.

To reuse the settings downloaded from Logo studies, put `prism.json` beside those files. Use an inline SVG so your page CSS can reach its contents.

```html
<link rel="stylesheet" href="./prism.css">
<a href="/" aria-label="Home">
  <svg id="logo" width="120" height="40" viewBox="0 0 210 70">
    <text x="0" y="54" font-size="56">AIDE</text>
  </svg>
</a>
<script type="module">
  import { createPrism } from "./prism.js";
  const font = await fetch("./aide-dots.json").then(r => r.json());
  const settings = await fetch("./prism.json").then(r => r.json());
  const logo = document.querySelector("#logo");
  const prism = createPrism(font, settings);
  prism.mount(logo, logo.closest("a"));
</script>
```

Use `prism.set({palette: ["red", "gold", "teal"], direction: "radial"})` to change options. Call `prism.replay()` to restart movement, `prism.cancel()` to end movement, or `prism.destroy()` when removing the component. Each `mount` returns a function to detach that view. Multiple views share a clock.

| Setting | Behaviour |
| --- | --- |
| `text` | Uses 260 glyphs. Unsupported characters use the question mark. |
| `palette`, `cycleMs` | Each dot follows the supplied CSS colour array in order. One complete cycle defaults to 10500 ms. The gallery array editor expects six-digit hex colours. |
| `direction` | Choose random, rows, up, down, left, right, diagonal, radial or scatter. For the original pattern choose rows with zero jitter. |
| `seed`, `jitter`, `blend` | Reuse a numeric seed to repeat a pattern. Jitter spreads starting phases by a fraction of a cycle. Blend controls the fraction of each step spent fading. Both accept 0 to 1. |
| `origin`, `angleDeg`, `startIndex` | Set [x, y] grid coordinates for radial or random patterns. Override the random angle and starting palette index. |
| `effect` | Swirl, Wave, Rattle, Ripple, Matrix rain, Block drop, Punch tape, Typewriter, Weave, Flip, Colour only or Still. |
| `durations` | Milliseconds per movement, e.g. `{Swirl: 2200, Ripple: 1200}`. This leaves the colour clock alone. |
| `turns`, `trail`, `strength` | Swirl uses turns and a boolean trail switch. Strength scales the other movements. |
| `autoplay`, `hover`, `click` | Play on first appearance, replay on pointer entry, and choose link behaviour. Auto follows links and replays at their destination. Use `"follow"` or `"replay"` to override `"auto"`. A router can pass `{atDestination: true}` as the third mount argument. |
| `fps` | Target colour updates per second, default 30. The browser controls movement frames. Hidden views and reduced motion suspend the colour loop. |
| `paint`, `colourAt` | A map of pixel indices to fixed colours takes priority over the optional JS callback `(dot, elapsedMs, index) => colour`. Return undefined to use the palette. |
| `look` | Sets `data-look` for CSS. The stylesheet includes soft, strong, round, raised and outline. Plain leaves the original dots alone. |

### Styling hooks

```css
.prism-word { overflow: visible; }
.prism-pixel { filter: drop-shadow(0 1px 1.5px #34180099); }
.prism-letter[data-char="A"] .prism-pixel { rx: 4px; ry: 4px; }
.prism-pixel[data-y="0"] { stroke: white; stroke-width: .4px; }
.prism-pixel[data-painted] { opacity: .9; }
.prism-trail[data-segment="2"] { opacity: .05; }
```

All indices start at zero. Target a letter by `data-letter` or `data-char`. Each pixel has `data-pixel`, word coordinates `data-x` and `data-y`, and glyph coordinates `data-column` and `data-row`. The temporary `.prism-trails` group contains three segments per pixel with matching `data-pixel` values. CSS fill overrides the animated colour. Use the letter group for transforms so the engine can move individual pixels. For long words, one filter on the word is cheaper than a filter per dot.
