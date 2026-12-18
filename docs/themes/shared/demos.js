(() => {
  const root = document.querySelector(".walks");
  const $ = (s) => root.querySelector(s);
  const video = $("video"),
    play = $(".walk-play"),
    list = $("ol"),
    tabs = [...root.querySelectorAll(".walk-picker a")];
  const base = document.documentElement.dataset.base;
  const time = (t) =>
    Math.floor(Math.round(t) / 60) +
    ":" +
    String(Math.round(t) % 60).padStart(2, "0");

  for (const film of window.recordings.slice(tabs.length)) {
    const a = document.createElement("a");
    a.href = "#" + film.key;
    a.innerHTML = "<strong></strong><time></time><span></span>";
    a.querySelector("strong").textContent = film.title;
    a.querySelector("time").textContent = time(film.total);
    a.querySelector("span").textContent = film.note;
    $(".clips").append(a);
    tabs.push(a);
  }
  let current,
    active = -1,
    chapterButtons = [],
    seek = 0;
  function mark(i) {
    if (i === active) return;
    active = i;
    chapterButtons.forEach((button, n) => {
      button.classList.toggle("past", n < i);
      if (n === i) button.setAttribute("aria-current", "step");
      else button.removeAttribute("aria-current");
    });
    $(".walk-link").href = chapterButtons[i].href;
  }
  function start() {
    if (!video.hasAttribute("src")) video.src = base + current.id + ".mp4";
    if (video.ended && seek === null) seek = 0;
    if (seek !== null) video.currentTime = seek;
    seek = null;
    play.hidden = true;
    video.controls = true;
    video.play().catch(() => {
      if (video.paused) {
        video.controls = false;
        play.hidden = false;
      }
    });
  }
  function jump(i) {
    seek = current.chapters[i].start;
    mark(i);
    start();
  }
  function select() {
    const [key, slug] = location.hash.slice(1).split("/");
    const idx = Math.max(
      0,
      window.recordings.findIndex((f) => f.key === key),
    );
    const show = window.recordings[idx];
    if (current !== show) {
      current = show;
      active = -1;
      seek = 0;
      video.pause();
      video.controls = false;
      video.setAttribute("aria-label", show.title);
      video.poster = base + show.id + ".webp";
      video.removeAttribute("src");
      $("track").src = base + show.id + ".vtt";
      video.load();
      play.hidden = false;
      $(".walk-play span").textContent =
        "Play walkthrough · " + time(show.total);
      tabs.forEach((tab, i) =>
        tab.setAttribute("aria-current", i === idx ? "page" : "false"),
      );
      $(".walk-intro").textContent = show.note;
      $(".walk-index span").textContent = time(show.total);
      $(".walk-meta span").textContent =
        show.key === "swarm"
          ? "Swarm · Replay of two concurrent Codex sessions"
          : show.title;
      list.replaceChildren();
      chapterButtons = show.chapters.map(({ title, slug, start }, i) => {
        const item = document.createElement("li"),
          a = document.createElement("a");
        a.href = tabs[idx].hash + "/" + slug;
        a.innerHTML = "<i></i><span></span><time></time>";
        a.querySelector("span").textContent = title;
        a.querySelector("time").textContent = time(start);
        a.onclick = (e) => {
          if (e.ctrlKey || e.metaKey || e.shiftKey || e.altKey) return;
          e.preventDefault();
          history.replaceState(null, "", a.hash);
          jump(i);
        };
        item.append(a);
        list.append(item);
        return a;
      });
      mark(0);
    }
    const i = show.chapters.findIndex((c) => c.slug === slug);
    if (i >= 0) jump(i);
  }
  // Start within the click gesture so switching recordings needs no second click.
  tabs.forEach((tab) => {
    tab.onclick = (event) => {
      if (event.ctrlKey || event.metaKey || event.shiftKey || event.altKey)
        return;
      event.preventDefault();
      if (tab.getAttribute("aria-current") !== "page") {
        history.pushState(null, "", tab.hash);
        if (tab.closest(".clips")) root.scrollIntoView();
        select();
      }
      start();
    };
  });
  play.onclick = start;
  $(".walk-link").onclick = (event) => {
    if (event.ctrlKey || event.metaKey || event.shiftKey || event.altKey)
      return;
    event.preventDefault();
    const link = event.currentTarget;
    history.replaceState(null, "", link.hash);
    if (!navigator.clipboard) {
      link.textContent = "Link in address bar";
      return;
    }
    navigator.clipboard
      .writeText(link.href)
      .then(() => {
        link.textContent = "Link copied";
        setTimeout(() => {
          link.textContent = "Copy chapter link";
        }, 1800);
      })
      .catch(() => {
        link.textContent = "Link in address bar";
      });
  };
  video.addEventListener("timeupdate", () => {
    if (seek !== null || !current) return;
    const i = current.chapters.findLastIndex(
      (c) => c.start <= video.currentTime + 0.04,
    );
    if (i >= 0) mark(i);
  });
  video.onplay = () => {
    play.hidden = true;
    video.controls = true;
    seek = null;
  };
  video.onended = () => {
    play.hidden = false;
    video.controls = false;
    $(".walk-play span").textContent = "Replay walkthrough";
  };
  window.addEventListener("hashchange", select);
  select();
})();
