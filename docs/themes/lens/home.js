function phoneControls(choose) {
  const bar = document.createElement("div");
  bar.className = "phone-topics";
  bar.innerHTML = `<button aria-label="Previous topic">←</button><label><i></i><select aria-label="Choose capability">${topics.map((t, i) => `<option value="${i}">${t[0]}</option>`).join("")}</select></label><button aria-label="Next topic">→</button>`;
  $(".right").prepend(bar);
  const step = (n) => choose((selected + n + topics.length) % topics.length);
  bar.firstChild.onclick = () => step(-1);
  bar.lastChild.onclick = () => step(1);
  bar.querySelector("select").onchange = (e) => choose(+e.target.value);
  const pad = $(".parking");
  let start;
  pad.onpointerdown = (e) => {
    if (innerWidth >= 850 || !e.isPrimary) return;
    start = [e.clientX, e.clientY];
    pad.setPointerCapture(e.pointerId);
  };
  pad.onpointercancel = () => (start = null);
  pad.onpointerup = (e) => {
    if (!start) return;
    const dx = e.clientX - start[0],
      dy = e.clientY - start[1];
    start = null;
    if (Math.abs(dx) > 42 && Math.abs(dx) > Math.abs(dy) * 1.4)
      step(dx < 0 ? 1 : -1);
  };
}

let locked = -1,
  raf,
  homeX,
  homeY,
  px,
  py,
  tx,
  ty;
function stops() {
  return topics
    .map(
      (t, i) =>
        `<button data-topic="${i}" style="--tone:${colours[i]}"><b></b><span>${t[0]}</span><i>+</i><strong>${t[1]}</strong></button>`,
    )
    .join("");
}
function optics() {
  const b = $(".back");
  b.innerHTML =
    '<div class="paper"></div><div class="glass"><div class="zoom"></div></div><div class="rim"><div></div></div>';
  b.classList.toggle(
    "unframed",
    new URL(location.href).searchParams.get("lens") !== "on",
  );
  const field = seekField(b);
  const parking = $(".parking");
  function size(reset = true) {
    const rect = parking.getBoundingClientRect();
    homeX = rect.left + rect.width / 2;
    homeY = rect.top + rect.height / 2;
    b.style.setProperty("--end", rect.bottom + 30 + "px");
    px = tx = homeX;
    py = ty = homeY;
    b.style.setProperty("--homeX", homeX + "px");
    b.style.setProperty("--homeY", homeY + "px");
    if (reset) field.layout();
    draw();
  }
  function draw() {
    // Ease the gutter along when the lens crosses the left margin.
    const past = Math.max(0, homeX - px - 55);
    b.style.setProperty("--gutter", (-0.9 * past * past) / (past + 65) + "px");
    b.style.setProperty("--x", px + "px");
    b.style.setProperty("--y", py + "px");
  }
  function tick() {
    const f = reduce.matches ? 1 : 0.19;
    px += (tx - px) * f;
    py += (ty - py) * f;
    draw();
    if (Math.abs(tx - px) + Math.abs(ty - py) > 0.1)
      raf = requestAnimationFrame(tick);
    else raf = 0;
  }
  function aim(x, y) {
    if (b.classList.contains("unframed")) return;
    tx = x;
    ty = y;
    if (!raf) raf = requestAnimationFrame(tick);
  }
  const park = () => aim(homeX, homeY);
  size();
  window.onresize = () => size();
  const observer = new ResizeObserver(() => {
    if (parking.isConnected) size(false);
    else observer.disconnect();
  });
  observer.observe(parking);
  document.fonts.ready.then(() => {
    if (parking.isConnected) size();
  });

  window.onpointermove = (e) => {
    if (e.pointerType === "touch" || innerWidth < 850) return;
    if (e.target.closest(".topic-list,.lens-tools")) {
      park();
      return;
    }
    aim(e.clientX, e.clientY);
  };
  document.documentElement.onpointerleave = park;
  window.onscroll = () => size(false);
  return (key) => {
    field.seek(key);
    park();
  };
}

document.body.insertAdjacentHTML(
  "afterbegin",
  '<div class="back" aria-hidden="true"></div>',
);
$(".hero").insertAdjacentHTML(
  "beforeend",
  '<div class="topic-list">' + stops() + "</div>",
);
$(".right").insertAdjacentHTML(
  "beforeend",
  '<div class="lens-tools"><button class="locator" aria-label="Replay example"><span></span> ↻</button></div>',
);
phoneControls(choose);
const park = optics();
function choose(i) {
  $(".phone-topics select").value = i;
  outcome(i);
  park(topics[i][3]);
}
all("[data-topic]").forEach((el) => {
  const i = +el.dataset.topic;
  let dwell;
  el.onpointerenter = (e) => {
    if (e.pointerType === "touch" || locked >= 0) return;
    dwell = setTimeout(() => {
      if (el.isConnected && locked < 0) choose(i);
    }, 135);
  };
  el.onpointerleave = () => clearTimeout(dwell);
  el.onfocus = () => {
    if (el.matches(":focus-visible")) {
      locked = -1;
      document.body.classList.remove("locked");
      choose(i);
    }
  };
  el.onclick = () => {
    clearTimeout(dwell);
    locked = locked === i ? -1 : i;
    choose(i);
    document.body.classList.toggle("locked", locked >= 0);
  };
});

window.addEventListener("keydown", (e) => {
  if (e.key === "Escape") {
    locked = -1;
    document.body.classList.remove("locked");
  }
});
choose(0);
