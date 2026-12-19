// Keep the dashboard chrome in its initial position. Scrolling the document
// triggers the app's smooth scrolling and can move sticky elements mid-frame.
module.exports = async function* decisionFrames(page) {
  const list = page
    .locator('main .flex-col:has(> div [title="Copy decision"])')
    .last();
  const offsets = await list.evaluate(async (element) => {
    await document.fonts.ready;
    window.scrollTo({ top: 0, behavior: "instant" });
    const top = element.getBoundingClientRect().top;
    const height = Math.floor(window.innerHeight - top);
    if (height <= 0) throw Error("Decision list is outside the viewport");
    for (const card of element.children) card.style.flexShrink = "0";
    element.style.maxHeight = height + "px";
    element.style.overflow = "hidden";

    // Start each frame at the first card that was cut off in the last one.
    const offsets = [0];
    for (const card of element.children) {
      const rect = card.getBoundingClientRect();
      if (rect.bottom - top <= offsets.at(-1) + height) continue;
      if (rect.height > height)
        throw Error("Decision card is taller than the viewport");
      offsets.push(Math.ceil(rect.top - top));
    }
    return offsets;
  });
  for (const offset of offsets) {
    await list.evaluate(
      (element, y) => element.scrollTo({ top: y, behavior: "instant" }),
      offset,
    );
    yield (await page.screenshot()).toString("base64");
  }
};
