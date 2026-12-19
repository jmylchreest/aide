// Linux recording utility. Run with Node 22+.
const { spawn, execFileSync } = require("node:child_process");
const {
  mkdtempSync,
  cpSync,
  writeFileSync,
  rmSync,
  readFileSync,
} = require("node:fs");
const { join } = require("node:path");
const { createInterface } = require("node:readline");
const { once } = require("node:events");
const { stripVTControlCharacters } = require("node:util");
const { setTimeout: delay } = require("node:timers/promises");
const assert = require("node:assert/strict");
const { onShutdown, readLine } = require("./process.cjs");
const film = require("./film.cjs");

process.umask(0o077);
const { values: flags } = require("node:util").parseArgs({
  options: {
    capture: { type: "string" },
    codex: { type: "boolean" },
    existing: { type: "boolean" },
    explore: { type: "boolean" },
    "hooks-only": { type: "boolean" },
  },
});
if (flags.explore && (!flags.existing || !flags.capture))
  throw Error("--explore requires an existing project capture");
const live = flags.codex;
const proof = flags["hooks-only"];
if (((proof || flags.existing) && !live) || (proof && flags.existing))
  throw Error("Use --codex with either --existing or --hooks-only");
const existing = flags.existing
  ? require("./demos/existing-project/scenario.cjs")
  : null;
const repoName = existing ? "aide" : "hello-aide";

if (flags.capture && !live) throw Error("Capture requires a live session");
const home = mkdtempSync(
  existing || flags.capture ? "/var/tmp/aide-demo-" : "/tmp/aide-demo-",
);
const out = flags.capture || join(home, "render");
let expected;
const project = join(home, repoName);
const env = {
  HOME: home,
  PATH: process.env.PATH,
  LANG: "C.UTF-8",
  TERM: "dumb",
  NO_COLOR: "1",
  GIT_CONFIG_NOSYSTEM: "1",
  TMPDIR: home,
};
const options = { env, cwd: project, timeout: 30000, encoding: "utf8" };
const children = [];

function launch(program, args, cwd = project, local = env) {
  const child = spawn(program, args, {
    env: local,
    cwd,
    stdio: ["pipe", "pipe", "inherit"],
  });
  child.on("error", (error) => console.error(program, error.message));
  children.push(onShutdown(child));
  return child;
}
function terminal(command, cwd = project) {
  return stripVTControlCharacters(
    execFileSync("script", ["-qec", command, "/dev/null"], { ...options, cwd }),
  )
    .replaceAll(home, "~")
    .replaceAll("\r", "")
    .trim();
}
async function readJSON(url) {
  const response = await fetch(url, {
    signal: AbortSignal.timeout(5000),
    redirect: "error",
  });
  if (!response.ok) throw Error("Dashboard returned HTTP " + response.status);
  return response.json();
}

async function instance(root = home) {
  const repo = join(root, repoName);
  const local = { ...env, HOME: root, TMPDIR: root };
  const mcp = launch("aide", ["mcp", "--code-watch-delay=30m"], repo, local);
  mcp.stdin.on("error", (error) => console.error("MCP input", error.message));
  const lines = createInterface({ input: mcp.stdout })[Symbol.asyncIterator]();
  async function call(id, method, params) {
    mcp.stdin.write(
      JSON.stringify({ id, jsonrpc: "2.0", method, params }) + "\n",
    );
    const deadline = Date.now() + 15000;
    while (Date.now() < deadline) {
      const reply = JSON.parse(
        await readLine(lines, method, deadline - Date.now()),
      );
      if (reply.id !== id) continue;
      if (reply.error)
        throw Error(method + " failed with RPC error " + reply.error.code);
      return reply.result;
    }
    throw Error("MCP timed out during " + method);
  }
  await call(1, "initialize", {
    protocolVersion: "2024-11-05",
    capabilities: {},
    clientInfo: { name: "demo", version: "1" },
  });
  mcp.stdin.write('{"jsonrpc":"2.0","method":"notifications/initialized"}\n');
  const info = JSON.parse(
    (await call(2, "tools/call", { name: "instance_info", arguments: {} }))
      .content[0].text,
  );
  assert.equal(info.project_root, repo);
  assert.equal(info.version.version, expected);
  const server = require("node:net").createServer().listen(0, "127.0.0.1");
  await once(server, "listening");
  const port = server.address().port;
  server.close();
  const web = launch(
    "aide-web",
    ["-addr", "127.0.0.1", "-port", String(port)],
    repo,
    local,
  );
  web.stdout.resume();
  const base = "http://127.0.0.1:" + port;
  for (let i = 0; i < 50; i++) {
    await delay(100);
    if (web.exitCode !== null) throw Error("aide-web stopped");
    const data = await readJSON(base + "/api/instances").catch(() => null);
    if (!data?.instances?.length) continue;

    assert.equal((await readJSON(base + "/api/version")).version, expected);
    const item = data.instances.find((i) => i.project_root === repo);
    if (!item) continue;
    if (item.status === "connected")
      return {
        info,
        url: base + "/instances/" + item.slug + "/",
        version: info.version.version,
      };
  }
  throw Error("Demo instance did not connect");
}

async function run() {
  if (live && !existing) require("./opencode.cjs").credential();
  const release = require("./release.cjs")(home);
  expected = readFileSync(join(release, "version"), "utf8").trim();
  process.env.AIDE_RELEASE = release;
  env.PATH = release + ":" + env.PATH;
  require("node:fs").mkdirSync(out);
  console.log("Recording in", home);
  const init = "mkdir hello-aide && cd hello-aide && git init -q";
  if (!live) terminal(init, home);
  let source;
  if (existing) {
    Object.assign(env, { GOPROXY: "off", GOTOOLCHAIN: "local" });
    if (flags.explore) env.AIDE_WIDE_TERMINAL = "1";
    source = existing.prepare(home, env);
    console.log("Demo 2 source", source.ref, source.revision);
  } else if (live && !proof) {
    // Only public crates and their index are needed for an offline build.
    for (const kind of ["cache", "index"]) {
      const registry = join(
        process.env.CARGO_HOME || join(process.env.HOME, ".cargo"),
        "registry",
        kind,
      );
      for (const name of require("node:fs")
        .readdirSync(registry)
        .filter((n) => n.startsWith("index.crates.io-")))
        cpSync(
          join(registry, name),
          join(home, ".cargo/registry", kind, name),
          { recursive: true },
        );
    }
    env.PATH =
      require("node:path").dirname(
        execFileSync("rustup", ["which", "cargo"], { encoding: "utf8" }).trim(),
      ) +
      ":" +
      env.PATH;
  }
  let help = "";
  if (live && !existing) {
    const probe = mkdtempSync(join(home, "capabilities-"));
    terminal("git init -q", probe);
    help = terminal("aide findings --help", probe);
    rmSync(probe, { recursive: true, force: true });
  }
  const reviewTools = /^ +report +/m.test(help) && /^ +resolve +/m.test(help);
  const turn = live
    ? await require("./live.cjs")(home, env, children, reviewTools, repoName)
    : null;
  const { url, version, info } = await instance();
  // An external install may include a username in its absolute executable path.
  writeFileSync(
    join(out, "instance.json"),
    JSON.stringify(
      {
        ...info,
        source,
        executable: info.executable.replace(process.env.HOME, "~"),
      },
      null,
      2,
    ),
  );
  const chapters = existing
    ? flags.explore
      ? existing.chapters.slice(0, 2)
      : existing.chapters
    : proof
      ? [
          ["01-codex", "See what reaches Codex"],
          ["02-opencode", "Carry a decision into OpenCode"],
        ]
      : [
          ["01-start", "A new Rust project"],
          ["02-design", "What should happen when a call fails?"],
          ["03-build", "A first build"],
          ["04-review", "What did we miss?"],
          ["05-release", "Can a teammate run it?"],
          ["06-proof", "Ten calls, two failures"],
          ...(live ? [["07-handoff", "A teammate opens OpenCode"]] : []),
        ];
  const movie = await film(
    home,
    out,
    env,
    turn,
    version,
    children,
    chapters.length,
    repoName,
    flags.capture,
  );
  let chapter = 0;
  const director =
    flags.capture && process.env.DEMOSTAGE_DIRECTOR
      ? JSON.parse(process.env.DEMOSTAGE_DIRECTOR)
      : null;
  const show = async (view, ...args) => {
    const title = chapters[chapter][1];
    const result = await movie.shot(title, url + view, ...args);
    if (!director || !result?.answer) return result;
    // A complete fresh-chat answer already satisfies the retry check. Keep
    // shadow observations, but avoid a second request for the same facts.
    if (
      existing &&
      view === "injections" &&
      director.mode === "guided" &&
      require("./outcomes.cjs").goRetry(result.answer)
    )
      return result;
    return require("../demostage/src/director.cjs").directTurn({
      ...director,
      prompt: args[0],
      view,
      answer: result.answer,
      record: (event) =>
        require("node:fs").appendFileSync(
          join(out, "director.jsonl"),
          JSON.stringify({ chapter: chapters[chapter][0], ...event }) + "\n",
        ),
      ask: async (prompt) =>
        (
          await movie.shot(
            title,
            url + (existing && view === "code" ? "code" : "decisions"),
            prompt,
            "",
            "",
            existing && view === "survey"
              ? "Which decisions did the team share with this checkout?"
              : existing && view === "code"
                ? "Let’s follow the shared HTTP client."
                : "Let’s check what we’re still missing.",
          )
        ).answer,
    });
  };
  const finish = () => movie.finish(...chapters[chapter++]);

  const dashboard = (view) =>
    readJSON(url.replace("/instances/", "/api/instances/") + view);
  async function writeLog() {
    const log = await dashboard("decisions");
    const current = JSON.parse(
      execFileSync("aide", ["decision", "list", "--format=json"], {
        ...options,
        maxBuffer: 8e6,
      }),
    );
    log.decisions = require("./current-decisions.cjs")(log.decisions, current);
    const escape = (value) =>
      String(value ?? "")
        .replaceAll("&", "&amp;")
        .replaceAll("<", "&lt;")
        .replaceAll(">", "&gt;");
    const decisionTitle = source ? "AIDE " + source.ref : "Hello AIDE";
    writeFileSync(
      join(out, "decisions.html"),
      '<!doctype html><meta charset="utf-8"><title>' +
        decisionTitle +
        " decisions</title><style>body{background:#1e1c1b;color:#fcf4e5;max-width:860px;margin:4% auto;padding:20px;font:18px/1.6 system-ui}h2{color:#ff9058}article{border-bottom:1px solid #567}p{white-space:pre-wrap}</style><h1>" +
        decisionTitle +
        " · " +
        log.decisions.length +
        " decisions</h1>" +
        log.decisions
          .map(
            (d) =>
              "<article><h2>" +
              escape(d.topic) +
              "</h2><p>" +
              escape(d.decision) +
              "</p><p>" +
              escape(d.rationale) +
              "</p><p>" +
              escape(d.details) +
              "</p></article>",
          )
          .join(""),
    );
    return log;
  }
  if (existing) {
    await existing.record({
      explore: flags.explore,
      source,
      home,
      env,
      project,
      movie,
      children,
      show,
      finish,
      terminal,
      writeLog,
    });
  } else if (proof) {
    await show(
      "decisions",
      "We’ve decided on a 250 ms timeout for this project. Call eight takes a second, and we never retry because we want to see that failure.",
      "",
      "",
      "We want the slow call to show up in the report.",
    );
    const policy = (await writeLog()).decisions
      .map((row) => row.decision)
      .join(" ");
    assert(
      /250/.test(policy) && /retr/i.test(policy),
      "Missing timeout and retry policy",
    );
    await show(
      "injections",
      "What did we decide about retries again? Why was that?",
      "",
      "",
      "We’ve started a new chat. What made it across?",
    );
    finish();
  } else {
    await show(
      "status",
      "Just checking, which project are we in?",
      "$ mkdir hello-aide && cd hello-aide\n$ git init -q\n\nMCP → instance_info",
      "project   hello-aide\nversion   " + version + "\nstatus    connected",
      "We’ll start in Codex and pick this up in OpenCode.",
    );
    const purpose =
      "Hello AIDE is a small Rust service. Its test client is Kestrel.";
    if (!live) terminal(`aide memory add '${purpose}'`);

    await show(
      "memories",
      "A bit of context for future work here. Hello AIDE is a little Rust service. We call the test client Kestrel.",
      "$ aide memory list",
      purpose,
      "Watch for Kestrel in AIDE’s project memories.",
    );
    const clientSaved = async () =>
      (await dashboard("memories")).memories.some((m) =>
        /\bKestrel\b/i.test(m.content),
      );
    if (live && !(await clientSaved()))
      await show(
        "memories",
        "We’ll be using that name in other sessions too. Will the next person know what Kestrel means?",
        "",
        "",
        "Let’s check that we can find the name later.",
      );
    assert(await clientSaved(), "Missing test client in project memory");
    if (live) {
      await require("./demos/new-project/scenario.cjs")({
        reviewTools,
        show,
        finish,
        terminal,
        project,
        writeLog,
        home,
        env,
      });
    } else {
      await require("./rehearsal.cjs")({
        home,
        env,
        project,
        children,
        terminal,
        show,
        finish,
        writeLog,
        dashboard,
      });
    }
    await require("./report.cjs")({
      project,
      binary: join(live ? project : home, "target/debug/hello-aide"),
      launch,
      movie,
      title: chapters[chapter][1],
    });
    finish();
  }
  if (live) {
    require("./hooks.cjs").verify(
      (...args) => execFileSync("aide", args, options),
      "skill-injector",
    );
  }
  if (live && !existing) {
    await require("./handoff.cjs")({
      proof,
      instance,
      home,
      children,
      project,
      terminal,
      movie,
      title: chapters[chapter][1],
    });
    finish();
  }
  assert.equal(chapter, chapters.length);
  const name = existing
    ? "demo-2"
    : !live
      ? "rehearsal"
      : proof
        ? "hooks"
        : "demo-1";
  if (flags.capture) {
    writeFileSync(
      join(out, "complete.json"),
      JSON.stringify({ name, chapters }),
    );
    console.log("Captured", out);
    return;
  }
  console.log("Output:", require("./latest.cjs")(out, name));
}
let shutdown;
function stop() {
  return (shutdown ??= (async () => {
    try {
      const results = await Promise.allSettled(
        children.reverse().map((close) => close()),
      );
      for (const result of results)
        if (result.status === "rejected")
          console.warn("Shutdown:", result.reason);
      // A terminal child can outlive its window while flushing the Codex cache.
      if (live) await delay(1000);
    } finally {
      rmSync(home, { recursive: true, force: true, maxRetries: 5 });
    }
  })());
}
for (const sig of ["SIGINT", "SIGTERM", "SIGHUP"])
  process.on(sig, () => stop().finally(() => process.exit(1)));
run().finally(stop);
