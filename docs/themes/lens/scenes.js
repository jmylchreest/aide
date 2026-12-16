// Call sites and the review finding are snapshots. The export project is illustrative.
const calls = [
  {
    file: "aide-downloader.ts",
    line: 61,
    source:
      '  downloaded: boolean; // Whether we downloaded the binary this time\n}\n\n/**\n * Get the plugin version from package.json\n *\n * Accepts an optional explicit `pluginRoot` to bypass the env-var lookup\n * (AIDE_PLUGIN_ROOT / CLAUDE_PLUGIN_ROOT). Callers that know better than\n * the env — e.g. install.ts running from `bunx` while a parent OpenCode\n * session has set the env to a stale cache — should pass an explicit root.\n */\nexport function getPluginVersion(\n  opts: { pluginRoot?: string } = {},\n): string | null {\n  const root = opts.pluginRoot ?? getPluginRoot();\n  if (!root) return null;\n\n  try {\n    const pkgPath = join(root, "package.json");\n    if (existsSync(pkgPath)) {\n      const pkg = JSON.parse(readFileSync(pkgPath, "utf-8"));\n      if (pkg.version && pkg.version !== "0.0.0") {\n        return pkg.version;\n      }\n    }\n  } catch {\n    // skip invalid files\n  }\n\n  return null;\n}\n\n/**\n * Get the version of an installed aide binary\n * Returns full semver including prerelease (e.g., "0.0.5-dev.21+abc1234")\n */\nexport function getBinaryVersion(binaryPath: string): string | null {\n  try {\n    const output = execFileSync(binaryPath, ["version"], {\n      stdio: "pipe",',
    target: 14,
    hit: "getPluginRoot()",
  },
  {
    file: "aide-downloader.ts",
    line: 427,
    source:
      "  }\n}\n\n/**\n * Ensure aide binary is present with version checking and auto-download\n *\n * This function:\n * 1. Checks if binary exists\n * 2. Verifies binary version matches plugin version\n * 3. Auto-downloads if missing or version mismatch\n * 4. Checks GitHub for newer releases (non-blocking)\n * 5. Returns warnings for plugin updates\n */\nexport async function ensureAideBinary(cwd?: string): Promise<EnsureResult> {\n  const pluginRoot = getPluginRoot();\n  const pluginVersion = getPluginVersion();\n\n  let downloaded = false;\n  let warning: string | null = null;\n\n  // Step 1: Check for existing binary\n  let binaryPath = findAideBinary(cwd);\n  const binaryVersion = binaryPath ? getBinaryVersion(binaryPath) : null;\n\n  // Step 2: Check version match\n  // Skip download if the binary is a dev build with base version >= plugin version\n  // (i.e., a locally-built binary that's ahead of the released plugin)\n  const isNewerDev =\n    binaryVersion &&\n    pluginVersion &&\n    isDevBuild(binaryVersion) &&\n    compareVersions(getBaseVersion(binaryVersion), pluginVersion) >= 0;\n\n  const needsDownload =\n    !binaryPath ||\n    !binaryVersion ||\n    (pluginVersion !== null &&\n      compareVersions(\n        getBaseVersion(binaryVersion),\n        getBaseVersion(pluginVersion),",
    target: 14,
    hit: "getPluginRoot()",
  },
  {
    file: "aide-downloader.ts",
    line: 598,
    source:
      '  --cwd <path>  Install to <path>/.aide/bin/\n  --dest <path> Install to specific directory\n  --version <v> Require this plugin version (ignores inherited plugin roots)\n  --force       Download even if binary exists\n  --help        Show this help\n\nDownloads the aide binary from GitHub releases.\n`);\n      process.exit(0);\n    }\n  }\n\n  // Determine destination\n  if (pluginMode) {\n    const pluginRoot = getPluginRoot();\n    if (!pluginRoot) {\n      console.error("Error: Could not determine plugin root directory");\n      process.exit(1);\n    }\n    destDir = join(pluginRoot, "bin");\n  } else if (!destDir) {\n    // Default: resolve to the project root rather than blindly using cwd.\n    // Matches the SessionStart hook so the CLI fallback never plants an\n    // orphan .aide/bin/ in a subdirectory of a git repo.\n    const { root, hasMarker } = findProjectRoot(process.cwd());\n    if (!hasMarker) {\n      const requireGit = loadGlobalConfig().requireGit ?? true;\n      if (requireGit) {\n        console.error(\n          `[aide] No .git/ or .aide/ found walking up from ${process.cwd()}. ` +\n            `Set \\`requireGit\\`: false in ~/.aide/config/aide.json or pass --cwd / --dest to install anyway.`,\n        );\n        process.exit(1);\n      }\n      console.error(\n        `[aide] No project root found, installing into ${process.cwd()} (requireGit=false).`,\n      );\n    }\n    destDir = join(hasMarker ? root : process.cwd(), ".aide", "bin");\n  }',
    target: 14,
    hit: "getPluginRoot()",
  },
  {
    file: "session-start.ts",
    line: 201,
    source:
      '\n/**\n * Install the HUD wrapper script to ~/.claude/bin/\n *\n * This installs a thin wrapper that delegates to the real HUD script in the plugin.\n * The wrapper allows plugin updates to take effect without reinstalling.\n */\nfunction installHudWrapper(log: Logger): void {\n  log.start("installHudWrapper");\n\n  const claudeBinDir = join(homedir(), ".claude", "bin");\n  const wrapperDest = join(claudeBinDir, "aide-hud.ts");\n\n  // Find our wrapper source\n  const pluginRoot = getPluginRoot();\n  if (!pluginRoot) {\n    log.warn("Could not determine plugin root, skipping HUD wrapper install");\n    log.end("installHudWrapper", { skipped: true, reason: "no-plugin-root" });\n    return;\n  }\n\n  // Record the root before any early return below: the pointer has to track\n  // the current install every session, while the wrapper itself is only\n  // rewritten on a version bump — and an already-installed wrapper still\n  // needs pointing even from a package that ships no wrapper source.\n  writeHudPointer(claudeBinDir, pluginRoot, log);\n\n  const wrapperSrc = join(pluginRoot, "scripts", "aide-hud-wrapper.ts");\n  if (!existsSync(wrapperSrc)) {\n    log.warn(`HUD wrapper source not found: ${wrapperSrc}`);\n    log.end("installHudWrapper", { skipped: true, reason: "no-source" });\n    return;\n  }\n\n  try {\n    const srcContent = readFileSync(wrapperSrc, "utf-8");\n    let destContent: string | null = null;\n    try {\n      destContent = readFileSync(wrapperDest, "utf-8");\n    } catch {',
    target: 14,
    hit: "getPluginRoot()",
  },
];
const scenes = {
  index: calls[0],
  blueprint: {
    file: "blueprints/exports.json",
    caption: "Example blueprint",
    hit: "stream-exports",
    source: `{
  "name": "reporting",
  "version": "1.2.0",
  "includes": ["general"],
  "decisions": [
    {
      "topic": "stream-exports",
      "decision": "Write CSV rows directly to the response.",
      "rationale": "A full report can exceed the worker memory limit.",
      "applicability": {
        "kind": "context",
        "any_of": [
          { "language": "typescript" }
        ]
      }
    },
    {
      "topic": "export-dates",
      "decision": "Use UTC for timestamps in exported files.",
      "rationale": "Two readers must see the same reporting period."
    },
    {
      "topic": "export-privacy",
      "decision": "Omit email addresses unless explicitly requested.",
      "rationale": "Reports are often shared outside the team."
    }
  ]
}`,
  },
  analysis: {
    file: "aide-downloader.ts:251",
    caption: "Complexity warning",
    hit: "complexity: 25",
    codeStart: 251,
    source: `$ aide findings list --analyzer=complexity

  src/lib/aide-downloader.ts
  └── line 251
      level: warning
      symbol: downloadAideBinary
      complexity: 25

export async function downloadAideBinary(
  destDir: string,
  options: {
    force?: boolean;
    quiet?: boolean;
    useStderr?: boolean;
    pluginVersion?: string;
  } = {},
): Promise<DownloadResult> {
  const { force = false, quiet = false, useStderr = false } = options;

  // Use stderr for output when called from hooks
  const log = useStderr ? console.error : console.log;

  const ext = process.platform === "win32" ? ".exe" : "";
  const destPath = join(destDir, "aide" + ext);

  src/lib/aide-downloader.ts
  └── line 426
      level: warning
      symbol: ensureAideBinary
      complexity: 25`,
  },
  decisions: {
    file: "014-csv.md",
    caption: "Architecture decision",
    hit: "Stream CSV rows",
    source: `# ADR 014 · Report exports
Status: Accepted
Owner: Reporting team

## Context
A month of events can fill
a worker's 128 MB heap.
The old exporter held both
rows and CSV in memory.

## Decision
Stream CSV rows directly
to the response. Fetch
500 records per page.
Wait for the writer before
requesting the next page.

## Alternatives
A larger worker would cost
more for every export and
still impose a size limit.

## Consequences
After sending the header
we cannot retry the request.
Cancel the database query
when the client disconnects.

## Acceptance criteria
- Keep the existing column order.
- Export 1M rows below 64 MB.
- Stop on disconnect.
- Check peak memory in CI.`,
  },
  tokens: {
    file: "report.ts",
    caption: "12 lines read twice",
    hit: "const record",
    source: `import { createWriter } from './csv'
import { reportFields } from './schema'
import { fetchPage } from './events'

const batchSize = 500
const fields = reportFields()

export async function writeReport(
  stream: Writable,
  range: DateRange,
  signal: AbortSignal
) {
  const out = createWriter(stream)
  const columns = fields.map(f => f.name)
  let count = 0
  let cursor = null
  await out.open()
  try {
    await out.write(columns)
    do {
      const page = await fetchPage({
        cursor, range, batchSize, signal
      })
      for (const row of page.rows) {
        if (signal.aborted) break
        const record = fields.map(f =>
          f.format(row[f.name])
        )
        await out.write(record)
        count += 1
      }
      cursor = page.next
    } while (cursor && !signal.aborted)
  } finally {
    await out.close()
  }
  return count
}

export function reportName(date: Date) {
  const day = date.toISOString()
  return day.slice(0, 10) + '.csv'
}

export function formatDate(date: Date) {
  return date.toISOString()
}`,
  },
  memory: {
    file: "session-start.md",
    caption: "Before the first request",
    hit: "Dates use UTC",
    source: `# Session context
Project: reporting
Branch: export-filters

## Relevant memories
- Category: learning
  Source: date filter fix
  Dates use UTC in CSV files.
  Convert to local time only
  when displaying the report.

- Category: discovery
  The end date is exclusive.
  For a full day, stop at
  midnight the following day.

## Related tests
  tests/exports/range.test.ts
  tests/exports/dst.test.ts

## First request
Add a date filter to the
weekly export. Keep results
consistent across time zones.

## Starting point
Check the midnight boundary
before changing the query.`,
  },
  loom: {
    file: "loom/sources",
    caption: "Guidance by source",
    hit: "scope: personal",
    source: `# Guidance for this session

company / privacy
  Never log customer email
  addresses or access tokens.

team / reporting
  Ask for a second reviewer
  when the CSV schema changes.

project / exports
  Preserve column order.
  Stream rows in batches.

preferences / writing
  scope: personal
  Keep my summaries brief.
  List changed files first.
  Use British spelling.

preferences / workspace
  scope: personal
  Put my worktrees beside
  the main checkout.

# When reviewing a change
The team owns schema rules.
Only my sessions use these
writing preferences.`,
  },
};

// One scrollable document. The same coordinates drive the paper and the glass.
function seekField(root) {
  const locator = $(".locator");
  const indexButton = $('.topic-list button[data-topic="0"]');
  const layers = [root.querySelector(".paper"), root.querySelector(".zoom")];
  const documents = [...calls, ...Object.values(scenes).slice(1)];
  const rows = [];
  for (const doc of documents) {
    const lines = doc.source.split("\n");
    doc.target ??= lines.findIndex((line) => line.includes(doc.hit));
    const firstSource = doc.codeStart
      ? lines.findIndex((l) => l.trimStart().startsWith("export async"))
      : -1;
    doc.start = rows.length;
    lines.forEach((line, i) => {
      if (doc.line && i === doc.target) {
        // Wrap before the call without renumbering the subsequent source.
        const at = line.indexOf(doc.hit);
        const prefix = line.slice(0, at).trimEnd();
        if (prefix.length > 26) {
          const split = prefix.indexOf("=") + 1;
          rows.push({ doc, line: prefix.slice(0, split), i, wrapped: true });
          rows.push({
            doc,
            line: "    " + prefix.slice(split).trim(),
            i,
            wrapped: true,
          });
        } else rows.push({ doc, line: prefix, i, wrapped: true });
        doc.start = rows.length - i;
        line = "    " + line.slice(at);
      }
      const number = doc.codeStart
        ? i >= firstSource && i < firstSource + 16
          ? doc.codeStart + i - firstSource
          : ""
        : (doc.line ? doc.line - doc.target : 1) + i;
      rows.push({ doc, line, i, number });
    });
    rows.push({ line: "" }, { line: "" });
  }
  const loop = (n) => ((n % rows.length) + rows.length) % rows.length;
  let current,
    call = 0,
    timer,
    hovering = false,
    base = 0,
    step = 0,
    unit = 0,
    origin = 0;
  const sheets = layers.map((layer) => {
    const sheet = document.createElement("div");
    sheet.className = "sheet";
    layer.append(sheet);
    return sheet;
  });

  function paint() {
    const frag = document.createDocumentFragment();
    const radius = Math.ceil(innerHeight / step) + 36;
    for (let k = -radius; k <= radius; k++) {
      const { doc, line, i, wrapped, number } = rows[loop(base + k)];
      const row = document.createElement("div");
      row.className = "source-line";
      row.style.top = (k - 0.5) * step + "px";
      if (doc) {
        if (!wrapped && number) row.dataset.number = number;
        if (doc === current && doc === scenes.tokens) {
          const delta = i - doc.target;
          if (delta >= -15 && delta <= 14) {
            row.classList.add(
              "read",
              delta < -6 ? "first" : delta > 5 ? "last" : "overlap",
            );
            row.style.setProperty("--delay", (delta + 15) * 16 + "ms");
          }
        }
      }
      if (
        !wrapped &&
        doc === current &&
        doc !== scenes.tokens &&
        i === doc.target
      ) {
        const at = line.indexOf(doc.hit);
        const hit = document.createElement("mark");
        hit.textContent = doc.hit;
        row.append(line.slice(0, at), hit, line.slice(at + doc.hit.length));
      } else row.textContent = line;
      frag.append(row);
    }
    sheets[0].replaceChildren(frag);
    sheets[1].replaceChildren(
      ...Array.from(sheets[0].children, (n) => n.cloneNode(true)),
    );
  }

  function position() {
    for (const sheet of sheets)
      sheet.style.transform = "translate3d(" + origin + "px,0,0)";
  }
  function layout() {
    if (!current) return;
    const dense = current === scenes.tokens;
    const diameter = root.querySelector(".rim").offsetWidth;
    const plain = root.classList.contains("unframed");
    const size = plain
      ? dense
        ? Math.max(11, Math.min(16, diameter / 27))
        : Math.max(16, Math.min(25, diameter / 18))
      : dense
        ? Math.max(10, diameter / 33)
        : Math.max(13, Math.min(19, diameter / 21));
    unit = size * 0.616;
    step = Math.round(size * (dense ? 1.34 : 1.62));
    root.style.setProperty("--step", step + "px");
    root.style.setProperty("--char", size + "px");
    const line = rows[current.start + current.target].line;
    const mid = line.indexOf(current.hit) + current.hit.length / 2;
    origin =
      -unit *
      (dense
        ? 19
        : current === scenes.blueprint
          ? 18.5
          : Math.max(plain ? 13 : 11, mid - 1));
    base = current.start + current.target;
    paint();
    position();
  }
  function schedule() {
    clearTimeout(timer);
    if (
      hovering &&
      calls.includes(current) &&
      !reduce.matches &&
      locator.isConnected
    ) {
      timer = setTimeout(() => {
        if (locator.isConnected && !reduce.matches) advance();
      }, 1150);
    }
  }
  // Shuffle eight compass directions, leaving at least a quarter turn between seeks.
  let directions = [],
    lastDirection = -1;
  function nextOffset(stepping) {
    const eligible = (n) =>
      lastDirection < 0 ||
      Math.min(Math.abs(n - lastDirection), 8 - Math.abs(n - lastDirection)) >=
        2;
    if (!directions.some(eligible))
      directions = Array.from({ length: 8 }, (_, i) => i);
    const choices = directions.filter(eligible);
    lastDirection = choices[Math.floor(Math.random() * choices.length)];
    directions.splice(directions.indexOf(lastDirection), 1);
    const angle = (lastDirection * Math.PI) / 4 + (Math.random() - 0.5) * 0.28;
    const distance = (stepping ? 0.47 : 0.78) + Math.random() * 0.28;
    return [
      Math.round(Math.cos(angle) * distance * Math.min(innerWidth * 0.55, 760)),
      Math.round(
        Math.sin(angle) * distance * Math.min(innerHeight * 0.82, 760),
      ),
    ];
  }
  function visit(doc, stepping = false) {
    const old = current;
    const motion = old && !reduce.matches;
    const [dx, dy] = motion ? nextOffset(stepping) : [0, 0];
    current = doc;
    const multiple = calls.includes(doc) && calls.length > 1;
    locator.hidden = !multiple;
    if (multiple) {
      const caption =
        doc.file +
        " · " +
        (call + 1) +
        " of " +
        calls.length +
        " · line " +
        doc.line;
      locator.querySelector("span").textContent = caption;
      locator.setAttribute("aria-label", caption + ". Next call site");
    }
    for (const sheet of sheets) {
      const layer = sheet.parentElement;
      layer.querySelector(".departing")?.remove();
      sheet.getAnimations().forEach((a) => a.cancel());
      if (!motion) continue;
      const ghost = sheet.cloneNode(true);
      ghost.classList.add("departing");
      layer.prepend(ghost);
      const leave = ghost.animate(
        [
          { translate: "0 0", opacity: 1 },
          { translate: -dx + "px " + -dy + "px", opacity: 0 },
        ],
        { duration: stepping ? 250 : 450, easing: "ease-in-out" },
      );
      leave.onfinish = () => ghost.remove();
    }
    layout();
    if (motion)
      for (const sheet of sheets) {
        sheet.animate(
          [
            { translate: dx + "px " + dy + "px", opacity: 0 },
            { translate: "0 0", opacity: 1 },
          ],
          {
            duration: stepping ? 350 : 760,
            easing: "cubic-bezier(.2,.72,.2,1)",
          },
        );
      }
    schedule();
  }
  function advance() {
    call = (call + 1) % calls.length;
    visit(calls[call], true);
  }
  locator.onclick = advance;

  indexButton.addEventListener("pointerenter", (e) => {
    hovering = e.pointerType !== "touch";
    schedule();
  });
  indexButton.addEventListener("pointerleave", () => {
    hovering = false;
    clearTimeout(timer);
  });
  function seek(key) {
    if (root.dataset.scene === key) return;
    root.dataset.scene = key;
    call = 0;
    visit(scenes[key]);
  }
  return { seek, layout };
}
