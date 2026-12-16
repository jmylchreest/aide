// Preserve edition-specific wording inside each disclosure. Older versions with
// different sections keep their original layout rather than borrowing newer claims.
function formatTokenReference(article) {
  const heading = article.querySelector("#token-experimental");
  if (!heading) return;
  const block = [];
  for (
    let el = heading.nextElementSibling;
    el && el.tagName !== "H2";
    el = el.nextElementSibling
  )
    block.push(el);
  const [examples, commands, ...notes] = block;
  if (
    examples?.tagName !== "PRE" ||
    !commands?.matches("table,.table-scroll") ||
    notes.length !== 19 ||
    notes.some((n) => n.tagName !== "P")
  )
    return;
  const groups = [
    [
      0,
      "Token tracking is experimental",
      "What counts as a token?",
      "AIDE estimates tokens from UTF-8 text observed at the host or MCP server. The same text can appear in both places. Adding the two totals would count it twice.",
      "Measurement limits and JSON fields",
    ],
    [
      2,
      "accounting.transformations",
      "Compare output sizes",
      "A negative reduction means the output grew. A proposed rewrite and a change applied by an adapter are separate measurements. Neither tells you how much the provider billed.",
      "Transformations and historical estimates",
    ],
    [
      4,
      "Both stats",
      "Filter by date or session",
      "Use <code>--since=24h</code> for the last day, or <code>--session=ID</code> for one session. Use <code>--limit</code> to cap the number of events in a summary.",
      "Time formats and legacy flags",
    ],
    [
      5,
      "Retrieval evidence",
      "Check what the agent read",
      "Run <code>aide token summary --details</code> to inspect the evidence for each read. A matching range verifies those lines only. A search result alone cannot confirm a full file read.",
      "File matches, shell commands and search evidence",
    ],
    [
      9,
      "The default CLI",
      "Inspect a context window",
      "Start with <code>aide token stats --details</code>. In the web app, open <strong>Telemetry → Tokens</strong> to compare the measurements for each stage.",
      "Window counts and the telemetry view",
    ],
    [
      12,
      "The compact",
      "Review tool calls",
      "Open <strong>Aide work</strong> to see calls, errors, elapsed tool time and returned text. Calls can run concurrently, so their combined durations can exceed the length of the session.",
      "Tool totals, retained output and receipts",
    ],
    [
      17,
      "accounting.by_stage.aide_context",
      "Compare context and model usage",
      "Prepared context measures the text AIDE assembled. Model usage comes from counters the host supplied. Missing counters leave gaps in the report.",
      "Context sources and host counters",
    ],
  ];
  if (
    !groups.every(([i, prefix]) =>
      notes[i].textContent.trim().startsWith(prefix),
    )
  )
    return;
  const intro = document.createElement("p");
  intro.textContent =
    "Use these commands to inspect what your agent read, compare output sizes and manage recorded events.";
  heading.after(intro);
  const disclosure = document.createElement("details");
  disclosure.innerHTML = "<summary>Command examples</summary>";
  commands.after(disclosure);
  disclosure.append(examples);
  groups.forEach(([start, , title, summary, label], index) => {
    const end = groups[index + 1]?.[0] ?? notes.length;
    const section = document.createElement("section");
    section.className = "reference-topic";
    section.innerHTML =
      "<h3>" +
      title +
      "</h3><p>" +
      summary +
      "</p><details><summary>" +
      label +
      "</summary></details>";
    notes[start].before(section);
    const more = section.querySelector("details");
    for (const n of notes.slice(start, end)) {
      // Keep inline code and links intact while giving long notes paragraph breaks.
      let part = document.createElement("p");
      for (const child of Array.from(n.childNodes)) {
        if (child.nodeType !== Node.TEXT_NODE) {
          part.append(child);
          continue;
        }
        for (const chunk of child.textContent.split(/(?<=\.) (?=[A-Z])/)) {
          if (part.textContent.length > 160 && part.textContent.endsWith(".")) {
            more.append(part);
            part = document.createElement("p");
          }
          if (part.textContent.endsWith(".") && /^[A-Z]/.test(chunk))
            part.append(" ");
          part.append(chunk);
        }
      }
      more.append(part);
      n.remove();
    }
  });
}
