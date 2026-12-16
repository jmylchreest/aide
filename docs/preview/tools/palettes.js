// Only preview pages expose the editor. Presets follow the same order as device().
const palettes = {
  Arcade: defaultPalette,
  Leaf: [
    "#91d86b",
    "#ef82a4",
    "#ab96f7",
    "#68bfe8",
    "#e5c953",
    "#66c8b5",
    "#ef8165",
  ],
  Lagoon: [
    "#58dce2",
    "#bea4ff",
    "#fc899a",
    "#88abff",
    "#ffd46b",
    "#92dfad",
    "#faa67f",
  ],
  Classic: [
    "#a895ff",
    "#51dfca",
    "#ff8496",
    "#69c6ff",
    "#ffda54",
    "#b5e35e",
    "#ffac60",
  ],
  Pastel: [
    "#94bcff",
    "#f6bace",
    "#bfaaec",
    "#8cddc6",
    "#f4d77b",
    "#bed88e",
    "#f6a78b",
  ],
  Mineral: [
    "#70bda2",
    "#d6ad83",
    "#a7a1c9",
    "#8cb5cb",
    "#d8bf74",
    "#b7c48b",
    "#d98475",
  ],
  Original: [
    "#ff9852",
    "#ef82a4",
    "#ab96f7",
    "#68bfe8",
    "#e5c953",
    "#66c8b5",
    "#ef8165",
  ],
};
const storage = "aide-preview-palette";
const requested = new URL(location.href).searchParams.get("palette");
let initial = Object.entries(palettes).find(
  ([name]) => name.toLowerCase() === requested,
)?.[1];
if (!initial) {
  try {
    initial = JSON.parse(sessionStorage.getItem(storage));
  } catch {}
}
const menu = $("#desk-menu");
const trigger = document.createElement("button");
trigger.id = "palette-trigger";
trigger.innerHTML = "Palette <span></span>";
menu.append(trigger);
const panel = document.createElement("section");
panel.id = "palette-panel";
panel.popover = "auto";
panel.setAttribute("aria-label", "Feature colours");
panel.innerHTML = `
  <div class="palette-row"><strong>Feature colours</strong><button type="button" id="palette-reset">Reset</button><button aria-label="Close palette" popovertarget="palette-panel" popovertargetaction="hide">×</button></div>
  <div class="palette-options"></div>
  <div class="key-swatches"></div>
  <details><summary>Edit colour array</summary>
    <textarea aria-label="Seven colours in key order" rows="3" spellcheck="false"></textarea>
    <div class="palette-row"><button id="apply-palette">Apply</button><button id="copy-palette">Copy array</button><small role="status"></small></div>
  </details>`;
document.body.append(panel);
trigger.popoverTargetElement = panel;
trigger.onclick = () => menu.hidePopover();
const editor = panel.querySelector("textarea");
const status = panel.querySelector('[role="status"]');
const chips = (values) =>
  values.map((c) => `<i style="background:${c}"></i>`).join("");
const buttons = Object.entries(palettes).map(([name, values]) => {
  const button = document.createElement("button");
  button.innerHTML = `<span>${name === "Classic" ? "Arcade classic" : name}</span>${chips(values)}`;
  button.onclick = () => change(values);
  panel.querySelector(".palette-options").append(button);
  return { button, values, name };
});
const fields = [
  "Find",
  "Import",
  "Check",
  "Decide",
  "Tokens",
  "Recall",
  "Loom",
].map((name, i) => {
  const label = document.createElement("label");
  const input = document.createElement("input");
  input.type = "color";
  input.oninput = () => {
    const next = [...colours];
    next[i] = input.value;
    change(next);
  };
  label.append(input, name);
  panel.querySelector(".key-swatches").append(label);
  return input;
});
function change(values, updateUrl = true) {
  setPalette(values);
  status.textContent = "";
  trigger.querySelector("span").innerHTML = chips(colours);
  fields.forEach((field, i) => (field.value = colours[i]));
  let active;
  for (const { button, values, name } of buttons) {
    const selected = values.join() === colours.join();
    button.setAttribute("aria-pressed", selected);
    if (selected) active = name;
  }
  editor.value = JSON.stringify(colours);
  try {
    sessionStorage.setItem(storage, editor.value);
  } catch {}
  if (updateUrl) {
    const url = new URL(location.href);
    if (active) url.searchParams.set("palette", active.toLowerCase());
    else url.searchParams.delete("palette");
    history.replaceState(history.state, "", url);
  }
}
$("#apply-palette").onclick = () => {
  let values;
  try {
    values = JSON.parse(editor.value);
  } catch {}
  if (!validPalette(values)) {
    status.textContent = "Enter seven #rrggbb colours.";
    return;
  }
  change(values.map((c) => c.toLowerCase()));
};
$("#copy-palette").onclick = async () => {
  try {
    await navigator.clipboard.writeText(JSON.stringify(colours));
    status.textContent = "Copied";
  } catch {
    editor.select();
    status.textContent = "Copy the selected text";
  }
};
$("#palette-reset").onclick = () => change(defaultPalette);
change(validPalette(initial) ? initial : defaultPalette, false);
