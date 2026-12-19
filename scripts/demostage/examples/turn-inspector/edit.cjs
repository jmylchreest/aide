const fs = require("node:fs"),
  crypto = require("node:crypto");
const { join } = require("node:path");
const { chromium } = require("playwright-core");
const yaml = require("yaml");
const plan = yaml.parse(fs.readFileSync(join(__dirname, "film.yaml"), "utf8"));
const events = [];
const scenes = [
  [
    "Why is revenue too high?",
    [
      [
        "all",
        0,
        4.5,
        "One bug, two sessions",
        "Open either session to see the requests behind each turn.",
        "Codex",
        "OpenCode",
      ],
      [
        "Codex0detail",
        0,
        5,
        "Start with the question",
        "Both agents inspected the same report and order history.",
        "Codex",
        "Turn 1",
      ],
      [
        "Codex0requests",
        0,
        6,
        "One prompt made three requests",
        "The last request read 12,158 tokens from cache. Codex didn’t report a price.",
        "Cache read",
        "12,158 tokens",
      ],
    ],
  ],
  [
    "Which tools did OpenCode use?",
    [
      [
        "OpenCode0tools",
        0,
        6,
        "Two searches and two file reads",
        "The orders file returned the most text. AIDE estimates its size from the bytes recorded.",
        "1,295 bytes",
        "≈ 324 tokens",
      ],
      [
        "OpenCode0estimate",
        0,
        6,
        "Try a sample rate of $1 per million",
        "One uncached read would cost about $0.000324 at this example rate. It stays out of the total.",
        "Illustrative only",
        "≈ $0.000324",
      ],
      [
        "OpenCode0requests",
        0,
        6,
        "What did the host report?",
        "These costs belong to three model requests. The cache counts can’t tell us if a particular file was cached.",
        "OpenCode · turn 1",
        "$0.000327067",
      ],
    ],
  ],
  [
    "How much did the follow-up cost?",
    [
      [
        "OpenCode1detail",
        0,
        5,
        "How many refunds were there?",
        "OpenCode searched the file and found six. The two requests together cost less than the first turn.",
        "OpenCode · turn 2",
        "$0.000164983",
      ],
      [
        "total",
        0,
        6,
        "Check the session total",
        "OpenCode reported 469 tokens beyond the two turns. AIDE keeps them separate.",
        "Host total",
        "$0.00053937",
      ],
    ],
  ],
  [
    "What’s the correct revenue?",
    [
      [
        "Codex2requests",
        0,
        5.5,
        "Codex recorded high effort",
        "The two requests used the same effort setting and returned different reasoning counts.",
        "Reasoning tokens",
        "37 then 0",
      ],
      [
        "Codex2detail",
        1,
        6,
        "Exclude the six refunds",
        "Codex checked the file with a command. The six refunds explain the full difference of 285.",
        "Corrected revenue",
        "3,960 → 3,675",
      ],
    ],
  ],
];
(async () => {
  const b = await chromium.launch({ executablePath: process.env.CHROME });
  try {
    const p = await b.newPage({ viewport: { width: 1870, height: 914 } });
    const fonts = require("../../brands/aide.cjs")
      .styles("stage")
      .split(".branded")[0];
    fs.mkdirSync("images", { recursive: true });
    await p.setContent(fs.readFileSync(join(__dirname, "panel.html"), "utf8"));
    await p.addStyleTag({ content: fonts });
    for (const [i, [title, shots]] of scenes.entries()) {
      const { chapter, title: expected } = plan.scenes[i];
      if (title !== expected) throw Error("Unexpected chapter: " + title);
      for (const [name, crop, seconds, headline, body, first, last] of shots) {
        const src =
          "data:image/png;base64," + fs.readFileSync(name + ".png", "base64");
        await p.evaluate(
          async ({ name, crop, src, headline, body, first, last }) => {
            const el = (s) => document.querySelector(s);
            const img = el("img");
            img.src = src;
            await img.decode();
            const width = name.endsWith("detail") ? 1140 : 1752;
            const height = (width * img.naturalHeight) / img.naturalWidth;
            el("div").style.cssText =
              "width:" + width + "px;height:" + Math.min(590, height) + "px";
            img.style.top = (crop ? Math.min(0, 590 - height) : 0) + "px";
            el("b").textContent = headline;
            el("p").textContent = body;
            el("aside").textContent = first;
            el("aside").appendChild(
              document.createElement("strong"),
            ).textContent = last;
            await document.fonts.ready;
          },
          { name, crop, src, headline, body, first, last },
        );
        const frames = [];
        for (let j = 0; j <= 10; j++) {
          await p.evaluate((j) => {
            const a = 1 - (1 - j / 10) ** 3;
            document.querySelector("i").style.width = 100 * a + "%";
            document.querySelector("section").style.transform =
              "translateY(" + (1 - a) * 22 + "px)";
            document.querySelector("section").style.opacity = 0.35 + 0.65 * a;
          }, j);
          const png = await p.screenshot(),
            left = crypto.createHash("sha256").update(png).digest("hex");
          fs.writeFileSync("images/" + left + ".png", png);
          frames.push({ left, seconds: j === 10 ? seconds - 10 / 24 : 1 / 24 });
        }
        events.push({ view: "dashboard", title, takeaway: body, frames });
      }
      events.push({ chapter, title });
    }
    fs.writeFileSync("film.yaml", yaml.stringify(plan));
    fs.writeFileSync(
      "events.jsonl",
      events.map((x) => JSON.stringify(x)).join("\n") + "\n",
    );
    fs.writeFileSync(
      "complete.json",
      JSON.stringify({
        name: plan.capture.name,
        chapters: plan.scenes.map((s) => [s.chapter, s.title]),
      }),
    );
  } finally {
    await b.close();
  }
})();
