(() => {
  const viewer = document.querySelector("#web-viewer");
  const stage = viewer.querySelector(".viewer-stage");
  const zoom = stage.querySelector("button");
  const image = stage.querySelector("img");
  const slides = [...document.querySelectorAll(".web-switch input")].map(
    (input) => ({
      input,
      link: document.querySelector(".web-" + input.value + " > a"),
      label: input.closest("label"),
    }),
  );
  let index = 0;
  function show(next) {
    index = (next + slides.length) % slides.length;
    const { link, label } = slides[index];
    zoom.setAttribute("aria-pressed", "false");
    image.src = link.href;
    image.alt = link.querySelector("img").alt;
    viewer.style.setProperty("--tone", label.style.getPropertyValue("--tone"));
    viewer.querySelector("[aria-live]").textContent =
      label.textContent + " · " + (index + 1) + " / " + slides.length;
  }
  slides.forEach(({ link }, i) => {
    link.setAttribute("aria-haspopup", "dialog");
    link.onclick = (event) => {
      if (event.ctrlKey || event.metaKey || event.shiftKey || event.altKey)
        return;
      event.preventDefault();
      show(i);
      viewer.showModal();
    };
  });
  for (const button of viewer.querySelectorAll("[data-step]"))
    button.onclick = () => show(index + Number(button.dataset.step));
  viewer.onkeydown = (event) => {
    event.stopPropagation();
    if (event.altKey || event.metaKey || event.ctrlKey) return;
    if (event.key === "ArrowLeft" || event.key === "ArrowRight") {
      event.preventDefault();
      show(index + (event.key === "ArrowRight" ? 1 : -1));
    }
  };
  viewer.querySelector(".viewer-close").onclick = () => viewer.close();
  viewer.onclose = () => {
    const { input, link } = slides[index];
    input.checked = true;
    link.focus({ preventScroll: true });
  };
  stage.onclick = (event) => {
    if (event.target === stage) viewer.close();
  };
  zoom.onclick = (event) => {
    const bounds = zoom.getBoundingClientRect();
    const expand = zoom.getAttribute("aria-pressed") === "false";
    zoom.setAttribute("aria-pressed", String(expand));
    if (!expand) return;
    const x = event.detail ? (event.clientX - bounds.left) / bounds.width : 0.5;
    const y = event.detail ? (event.clientY - bounds.top) / bounds.height : 0.5;
    stage.scrollLeft = x * zoom.clientWidth - stage.clientWidth / 2;
    stage.scrollTop = y * zoom.clientHeight - stage.clientHeight / 2;
  };
  // Leave native scrolling and pinch zoom alone while inspecting details.
  let start;
  stage.ontouchstart = (event) => {
    start =
      event.touches.length === 1 &&
      zoom.getAttribute("aria-pressed") === "false"
        ? event.touches[0]
        : null;
  };
  stage.ontouchend = (event) => {
    if (!start) return;
    const end = event.changedTouches[0];
    const dx = end.clientX - start.clientX;
    if (
      Math.abs(dx) > Math.max(48, 1.5 * Math.abs(end.clientY - start.clientY))
    ) {
      event.preventDefault();
      show(index + (dx < 0 ? 1 : -1));
    }
    start = null;
  };
})();
