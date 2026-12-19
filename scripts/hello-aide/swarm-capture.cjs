const fs = require("fs"),
  path = require("path"),
  { spawn, execFileSync } = require("child_process"),
  assert = require("assert/strict");
assert(
  process.env.OUT &&
    path.isAbsolute(process.env.OUT) &&
    process.env.AIDE_SOURCE,
  "Set OUT and AIDE_SOURCE before capturing",
);
const root = fs.mkdtempSync("/var/tmp/aide-demo-"),
  dir = process.env.OUT + "/04-natural",
  repo = root + "/orders",
  base = "http://127.0.0.1:19285",
  cwd = path.resolve(__dirname, "../.."),
  cfg = {
    cwd: repo,
    env: {
      HOME: root,
      PATH: process.env.AIDE_RELEASE + ":" + process.env.PATH,
      TMPDIR: root,
      GIT_AUTHOR_NAME: "Team",
      GIT_AUTHOR_EMAIL: "team@example.invalid",
      GIT_COMMITTER_NAME: "Team",
      GIT_COMMITTER_EMAIL: "team@example.invalid",
    },
  };
const { chromium } = require("playwright-core");
const aide = process.env.AIDE_RELEASE + "/aide",
  run = (cmd, ...args) =>
    execFileSync(cmd, args, { ...cfg, encoding: "utf8" }).trim(),
  git = (...a) => run("git", ...a);
fs.mkdirSync(dir, { mode: 0o700 });

const children = [],
  delay = require("timers/promises").setTimeout;
console.log(root);
fs.mkdirSync(repo);
git("init", "-qb", "main");
fs.writeFileSync(repo + "/.gitignore", ".aide/\n__pycache__/\n");

fs.writeFileSync(
  repo + "/README.md",
  "Orders CLI. Python 3, standard library. Run python3 orders.py orders.csv. Amounts are decimal strings with two fractional digits. Refunds are positive amounts marked refund. Count only the first valid occurrence of each id.\n",
);
fs.writeFileSync(
  repo + "/orders.py",
  'import csv, sys\n\nif __name__ == "__main__":\n    with open(sys.argv[1], encoding="utf-8", newline="") as source:\n        for order in csv.DictReader(source):\n            print(order["id"], order["name"], order["amount"])\n',
);
fs.writeFileSync(
  repo + "/orders.csv",
  'id,name,amount,currency,type\n01,"Lee, Sam",120.40,GBP,sale\n02,Zoë,20.50,GBP,refund\n03,Kai,45.00,EUR,sale\n01,"Lee, Sam",120.40,GBP,sale\n04,Ada,oops,EUR,sale\n05,Jo,0.10,GBP,sale\n',
);
fs.mkdirSync(repo + "/.aide/bin", { recursive: true });
fs.symlinkSync(aide, repo + "/.aide/bin/aide");
git("add", ".");
git("commit", "-qm", "Show individual orders");
git("switch", "-qc", "feature/daily-report");
const profile = root + "/.codex";
let browser, web, mcp;
async function go() {
  fs.mkdirSync(profile);
  fs.symlinkSync(
    (process.env.CODEX_HOME || require("os").homedir() + "/.codex") +
      "/auth.json",
    profile + "/auth.json",
  );
  const hooks = require(cwd + "/scripts/hello-aide/hooks.cjs");
  const cmds = hooks.install(
    root,
    profile,
    fs.readFileSync(process.env.AIDE_RELEASE + "/version", "utf8").trim(),
  );
  fs.writeFileSync(
    profile + "/config.toml",
    [
      'sandbox_mode="workspace-write"',
      'approval_policy="on-request"',
      'model_reasoning_effort="medium"',
      "[features]",
      "hooks=true",
      "memories=false",
      "[sandbox_workspace_write]",
      "network_access=true",
      "exclude_slash_tmp=true",
      "writable_roots=" + JSON.stringify([repo + "/.git", repo + "/.aide"]),
      "[shell_environment_policy.set]",
      "PATH=" + JSON.stringify(cfg.env.PATH),
      'GIT_AUTHOR_NAME="Demo"',
      'GIT_COMMITTER_NAME="Demo"',
      'GIT_AUTHOR_EMAIL="demo@example.invalid"',
      'GIT_COMMITTER_EMAIL="demo@example.invalid"',
      '[projects."' + repo + '"]',
      'trust_level="trusted"',
      "[mcp_servers.aide]",
      "command=" + JSON.stringify(aide),
      'args=["mcp"]',
      ..."decision_get decision_list memory_list memory_add task_create task_list task_get task_claim task_complete task_update message_list message_send message_ack state_get state_set state_list instance_info code_search code_outline"
        .split(" ")
        .map((t) => "tools." + t + '.approval_mode="approve"'),
    ].join("\n"),
  );
  await hooks.trust(root, profile, cmds);
  mcp = spawn(aide, ["mcp"], cfg);
  mcp.stderr.pipe(process.stderr);
  mcp.stdout.resume();
  mcp.stdin.write(
    JSON.stringify({
      id: 1,
      jsonrpc: "2.0",
      method: "initialize",
      params: {
        protocolVersion: "2024-11-05",
        capabilities: {},
        clientInfo: { name: "demo", version: "1" },
      },
    }) +
      "\n" +
      JSON.stringify({ jsonrpc: "2.0", method: "notifications/initialized" }) +
      "\n",
  );
  web = spawn(aide + "-web", ["-addr", "127.0.0.1", "-port", "19285"], cfg);
  web.stderr.pipe(process.stderr);
  browser = await chromium.launch({ executablePath: process.env.CHROME });
  const p = await browser.newPage({ viewport: { width: 926, height: 914 } });
  p.setDefaultTimeout(12000);
  let slug;
  for (let i = 0; i < 50 && !slug; i++) {
    await p.waitForTimeout(300);
    let rows = await fetch(base + "/api/instances")
      .then((r) => r.json())
      .catch(() => ({}));
    slug = rows.instances?.find(
      (x) => x.project_root === repo && x.status === "connected",
    )?.slug;
  }
  assert(slug);
  const url = base + "/instances/" + slug + "/swarm";

  fs.mkdirSync(dir + "/images", { recursive: true });

  const { remote, capture } = await require(
    cwd + "/scripts/hello-aide/display.cjs",
  )(root, { ...cfg.env, AIDE_WIDE_TERMINAL: "1" }, children, profile, repo);
  const save = (img) => {
    let key = require("crypto").createHash("sha256").update(img).digest("hex");
    fs.writeFileSync(dir + "/images/" + key + ".png", img);
    return key;
  };
  const width = 1870;
  const cli = () =>
    save(Buffer.from(capture({ width, height: 914 }), "base64"));

  const screen = () => remote("get-text").trim();
  const enter = () => remote("send-key", "enter");
  remote("send-text", 'mkdir -p ../tmp && TMPDIR="$HOME/tmp" codex');
  enter();
  for (let i = 0; i < 60 && !screen().includes("for shortcuts"); i++) {
    await delay(500);
    if (i % 10 === 6) console.log(screen().slice(-500));
  }
  console.log(screen().slice(-500));
  assert(screen().includes("for shortcuts"));
  const prompt =
    "Use the AIDE swarm skill with two workers to turn this into a daily orders report. Flag bad rows and duplicates, and show net sales after refunds by currency. Merge here on feature/daily-report, test it and show me the report for orders.csv. Keep it local.";
  fs.writeFileSync(dir + "/request.txt", prompt);
  const frames = [{ left: cli(), seconds: 1 }];
  await require("./typing.cjs")(remote, prompt, (seconds) =>
    frames.push({ left: cli(), seconds }),
  );
  frames.at(-1).seconds += 4;
  fs.writeFileSync(dir + "/intro.json", JSON.stringify(frames));
  enter();
  await p.goto(url);
  const log = dir + "/trace.jsonl";
  let parent = "",
    wide = false;
  let last = "",
    idle = 0;
  for (let i = 0; i < 360; i++) {
    await delay(1350);
    let t = screen();
    if (i % 6 === 0) console.log("Sample", i);
    if (fs.existsSync(root + "/stop")) break;
    try {
      // This fixture starts empty. Pin the one orchestrator once the workers appear.
      if (!parent) {
        const session = p
          .locator("button[title]")
          .filter({ hasText: /^[a-f0-9]{8}…[a-f0-9]{8}/ })
          .first();
        if (await session.count()) {
          const id = await session.getAttribute("title");
          await session.click();
          await p.getByText(id, { exact: true }).first().waitFor();
          parent = id;
        }
      }
      if (
        parent &&
        !wide &&
        (await p.getByText(/^(?:[3-9]|10) of 10 tasks done$/).count())
      ) {
        await p.setViewportSize({ width: 1600, height: 900 });
        await delay(400);
        wide = true;
      }
      const body = await p.locator("body").innerText();
      const obj = {
        i,
        time: Date.now(),
        parent,
        wide,
        t,
        body,
        left: cli(),
        right: save(await p.screenshot()),
      };
      fs.appendFileSync(log, JSON.stringify(obj) + "\n");
      if (
        t === last &&
        i > 20 &&
        t.includes("for shortcuts") &&
        !/esc to interrupt|approval|Allow once/i.test(t)
      )
        idle++;
      else idle = 0;
      if (idle > 60) break;
      last = t;
    } catch (e) {
      console.warn(e.message);
      parent = "";
      await p
        .goto(url, { waitUntil: "domcontentloaded", timeout: 12000 })
        .catch(() => {});
    }
  }
  // Read only what the orchestrator actually submitted.
  git("bundle", "create", dir + "/orders.bundle", "--all");
  assert(
    parent && (await p.locator("body").innerText()).includes(parent),
    "No selected swarm session",
  );
  const panel = p.getByRole("region", { name: "Integration" });
  await panel.screenshot({ path: dir + "/integration.png" });
  console.log("Review the trace before selecting frames. Fixture:", repo);
}
go()
  .catch((e) => {
    console.error(e);
    process.exitCode = 1;
  })
  .finally(async () => {
    await browser?.close().catch(console.error);
    web?.kill();
    mcp?.stdin.end();
    await Promise.allSettled(children.reverse().map((f) => f()));
    fs.rmSync(profile + "/auth.json", { force: true });
  });
