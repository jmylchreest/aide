(() => {
  const url = new URL(location.href);
  const preview = document.documentElement.hasAttribute("data-preview");
  if (preview && url.searchParams.has("marks")) return;
  const consoleTheme = document.body.classList.contains("console");
  const headlines = {
    direction: [
      "Give agents<br><em>direction.</em>",
      "Your agent can trace calls, check design decisions and read just the code it needs. You spend less time explaining the project and fewer tokens sharing it.",
    ],
    consistency: [
      "Many agents.<br><em>One standard.</em>",
      "Your team defines the rules once. AIDE gives agents in Claude Code, Codex and OpenCode the same project decisions, from how to handle errors to which tests to run.",
    ],
    focus: [
      "Keep the goal<br><em>in sight.</em>",
      "AIDE helps your agent follow a change from a function to its callers. Reading the relevant lines leaves more room in the conversation for the problem you asked it to solve.",
    ],
    continuity: [
      "New session.<br><em>Same plan.</em>",
      "AIDE brings relevant project decisions and memories into the next session. Your agent can pick up the work without asking you to explain the same constraints again.",
    ],
    design: [
      "Build what<br><em>you agreed.</em>",
      "Give your agent the reasons behind your design. It can check a proposed change against those decisions and flag a conflict before you review the patch.",
    ],
    review: [
      "Keep changes<br><em>in check.</em>",
      "Your agent can trace affected callers, inspect analysis findings and check the patch against your team’s standards before it reaches review.",
    ],
    navigation: [
      "Find the code<br>that <em>matters.</em>",
      "AIDE lets your agent find a function, trace its callers and read the lines that matter. That can cost fewer tokens than searching through whole files.",
    ],
  };
  const heading = document.querySelector(".lead h1");
  const options = Object.keys(headlines);
  const period = 3 * 60 * 1000;
  let selected = "auto",
    timer;
  function refresh() {
    clearTimeout(timer);
    if (document.hidden) return;
    const now = Date.now();
    const auto = selected === "auto";
    const name = auto
      ? options[Math.floor(now / period) % options.length]
      : selected;
    if (heading.dataset.headline !== name) {
      const [title, description] = headlines[name];
      heading.innerHTML = title;
      heading.dataset.headline = name;
      document.querySelector(".lead p").textContent = description;
    }
    if (auto) timer = setTimeout(refresh, period - (now % period));
  }
  document.addEventListener("visibilitychange", refresh);
  window.addEventListener("pageshow", refresh);
  if (
    !preview ||
    !(url.searchParams.has("copy") || url.searchParams.has("layout"))
  ) {
    refresh();
    return;
  }
  const toolbar = document.createElement("aside");
  toolbar.className = "hero-comparison";
  toolbar.setAttribute("aria-label", "Preview options");
  function picker(key, label, options, fallback, apply) {
    const field = document.createElement("label");
    field.textContent = label;
    const select = document.createElement("select");
    for (const value of options)
      select.add(new Option(value[0].toUpperCase() + value.slice(1), value));
    const requested = url.searchParams.get(key);
    select.value = options.includes(requested) ? requested : fallback;
    select.onchange = () => {
      apply(select.value);
      url.searchParams.set(key, select.value);
      history.replaceState(history.state, "", url);
    };
    apply(select.value);
    field.append(select);
    toolbar.append(field);
  }
  if (consoleTheme)
    picker(
      "layout",
      "Placement",
      ["original", "inset", "balanced", "level"],
      "balanced",
      (value) => (document.body.dataset.placement = value),
    );
  picker("copy", "Headline", ["auto", ...options], "auto", (value) => {
    selected = value;
    refresh();
  });
  const close = document.createElement("a");
  close.href = url.pathname;
  close.textContent = "×";
  close.setAttribute("aria-label", "Exit comparison");
  toolbar.append(close);
  const wide = matchMedia("(min-width: 1250px)");
  function placeToolbar() {
    if (wide.matches) document.querySelector(".signature").after(toolbar);
    else document.querySelector(".hero").before(toolbar);
  }
  wide.addEventListener("change", placeToolbar);
  placeToolbar();
})();
