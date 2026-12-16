const slug = location.pathname.slice(docs.length).replace(/\/$/, "");

// Build the sidebar from the current edition, including chapters absent in older releases.
function navigation(pages) {
  const rail = document.createElement("div");
  rail.className = "chapter-nav";
  const toggle = document.createElement("button");
  toggle.className = "browse";
  toggle.textContent = "Browse chapters";
  const tree = document.createElement("div");
  tree.className = "chapter-tree";
  tree.id = "article-tree";
  toggle.setAttribute("aria-controls", tree.id);
  toggle.setAttribute("aria-expanded", "false");
  toggle.onclick = () =>
    toggle.setAttribute(
      "aria-expanded",
      toggle.getAttribute("aria-expanded") !== "true",
    );
  rail.append(toggle, tree);
  const allLink = document.createElement("button");
  allLink.className = "all-chapters";
  function labelAll() {
    const expanded = !tree.querySelector("details:not([open])");
    allLink.innerHTML =
      (expanded ? "Collapse all" : "Expand all") +
      " <small>" +
      pages.length +
      "</small>";
    allLink.setAttribute("aria-expanded", expanded);
  }
  allLink.onclick = () => {
    const expand = !!tree.querySelector("details:not([open])");
    tree
      .querySelectorAll("details")
      .forEach((folder) => (folder.open = expand));
  };
  tree.append(allLink);
  const groups = new Map(
    [
      "getting-started",
      "features",
      "modes",
      "skills",
      "reference",
      "integrations",
    ].map((k) => [k, []]),
  );
  for (const page of pages) {
    const key = page.slug.split("/")[0] || "getting-started";
    if (!groups.has(key)) groups.set(key, []);
    groups.get(key).push(page);
  }
  for (const [key, items] of groups) {
    if (!items.length) continue;
    const folder = document.createElement("details");
    const summary = document.createElement("summary");
    const label = key.replaceAll("-", " ");
    summary.textContent = label[0].toUpperCase() + label.slice(1);
    summary.append(
      Object.assign(document.createElement("small"), {
        textContent: items.length,
      }),
    );
    folder.append(summary);
    for (const item of items) {
      const link = document.createElement("a");
      link.href = guide(item.slug);
      link.textContent = item.title;
      if (item.slug === slug) {
        link.setAttribute("aria-current", "page");
        folder.open = true;
      }
      folder.append(link);
    }
    folder.ontoggle = labelAll;
    tree.append(folder);
  }
  labelAll();
  function browse() {
    if (location.hash !== "#chapters") return;
    toggle.setAttribute("aria-expanded", "true");
    window.scrollTo(0, 0);
    if (matchMedia("(max-width:849px)").matches)
      toggle.focus({ preventScroll: true });
  }
  window.addEventListener("hashchange", browse);
  requestAnimationFrame(browse);
  return rail;
}
async function setupChapters() {
  const pages = await fetch(docs + "manifest.json").then((r) => r.json());
  $(".chapters").replaceChildren(navigation(pages));
}
const art = $("article");
setupChapters();
if (slug === "reference/cli") formatTokenReference(art);
art.querySelectorAll("table").forEach((table) => {
  if (!table.parentElement.matches(".table-scroll")) {
    const wrap = document.createElement("div");
    wrap.className = "table-scroll";
    table.replaceWith(wrap);
    wrap.append(table);
  }
  table.parentElement.tabIndex = 0;
});
$(".outline").innerHTML = "<b>On this page</b>";
art.querySelectorAll("h2").forEach((h) => {
  const b = document.createElement("button");
  b.textContent = h.textContent;
  b.onclick = () => h.scrollIntoView();
  $(".outline").append(b);
});
const headings = Array.from(art.querySelectorAll("h2"));
const links = all(".outline button");
window.onscroll = () => {
  const active = headings.findLastIndex(
    (h) => h.getBoundingClientRect().top < 110,
  );
  links.forEach((link, i) => {
    link.classList.toggle("reading", i === active);
    if (i === active && link.offsetParent) {
      const panel = link.parentNode;
      if (
        link.offsetTop < panel.scrollTop ||
        link.offsetTop + link.clientHeight >
          panel.scrollTop + panel.clientHeight
      )
        panel.scrollTop = link.offsetTop - panel.clientHeight / 2;
    }
  });
};
window.onscroll();
