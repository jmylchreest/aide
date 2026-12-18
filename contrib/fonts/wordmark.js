import { createPrism } from "./prism.js";

function prismPalette(colours) {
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

export function mountAideWordmark(brand, font, home, colours) {
  const logo = document.createElementNS("http://www.w3.org/2000/svg", "svg");
  logo.setAttribute("aria-hidden", "true");
  const prism = createPrism(font, {
    effect: home ? "Block drop" : "Colour only",
    palette: prismPalette(colours),
    cycleMs: 3500,
    direction: "scatter",
    jitter: 0.75,
    strength: 1.4,
    look: "soft",
  });
  prism.mount(logo, brand, { atDestination: home });
  brand.classList.add("prism-brand");
  brand.replaceChildren(logo);
  return {
    setPalette(next) {
      prism.set({ palette: prismPalette(next) });
    },
    destroy() {
      prism.destroy();
      logo.remove();
      brand.classList.remove("prism-brand");
    },
  };
}
