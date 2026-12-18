const { join } = require("node:path");
const { existsSync } = require("node:fs");

// Only load installed presets. A scenario cannot name arbitrary JS files.
function presetPath(name) {
  if (!/^[a-z][a-z0-9-]*$/.test(name)) throw Error("Invalid branding preset");
  const path = join(__dirname, "../brands", name + ".cjs");
  if (!existsSync(path)) throw Error("Missing branding preset: " + name);
  return path;
}
function preset(name) {
  return require(presetPath(name));
}

async function applyBrand(page, name, surface) {
  const brand = preset(name);
  await page.addStyleTag({ content: brand.styles(surface) });
  await page.evaluate(() => document.body.classList.add("branded"));
  return brand;
}
module.exports = { applyBrand, preset, presetPath };
