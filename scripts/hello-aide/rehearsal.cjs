const assert = require("node:assert/strict");
const { execFile, execFileSync } = require("node:child_process");
const { cpSync, readFileSync, writeFileSync } = require("node:fs");
const { join } = require("node:path");
const { promisify } = require("node:util");

module.exports = async function rehearsal({
  home,
  env,
  project,
  children,
  terminal,
  show,
  finish,
  writeLog,
  dashboard,
}) {
  const recall = () => terminal("aide memory list").split(": ").at(-1);
  const imports = "aide blueprint import rust rust-github-actions";
  const imported = terminal(imports);
  assert.match(imported, /rust-github-actions/);
  await show(
    "decisions",
    "The Rust and Rust GitHub Actions blueprints are in. What checks do we get?",
    "$ " + imports,
    imported,
    "The Rust blueprints give us a starting point for tests and CI.",
    "rust-ci",
  );
  const topics = terminal("aide decision list")
    .split("\n")
    .map((l) => l.trim().split(/\s+/)[1])
    .filter((t) => t?.startsWith("rust-"));
  assert(
    topics.includes("rust-ci-workflow") && topics.includes("rust-testing"),
  );
  await show(
    "decisions",
    "So what are we building, and what decisions have we already got?",
    "$ aide decision list\n$ aide memory list",
    topics.slice(0, 5).join("\n") + "\n…\n\n" + recall(),
    "We can review the conventions before writing any code.",
    "rust-",
  );
  finish();

  await show(
    "decisions",
    "I’d like a simple REST endpoint with Basic auth from a test file. Pass a name to a mock service that fails about one time in four. I want to see the time and response for each of ten calls, even if some fail. What design decisions do we still need to agree on?",
    "GET /hello?name=Sam",
    "Ten calls to a local mock",
    "A simple greeting gets interesting when the next service stops answering.",
    "rust-testing",
  );
  await show(
    "decisions",
    "Keep it local. Use GET /hello, default to world, and return 401 for bad credentials. Let’s make the failures repeatable. What would you do about timeouts and retries?",
    "GET /hello",
    "401 without valid credentials",
    "A predictable failure makes the next run easy to compare.",
    "rust-error-handling",
  );

  const decisions = require("./decisions.cjs");
  for (const [topic, answer, why] of decisions) {
    execFileSync(
      "aide",
      ["decision", "set", topic, answer, "--rationale=" + why],
      { cwd: project, env, timeout: 30000 },
    );
    assert(terminal("aide decision get " + topic).includes(answer));
  }
  await show(
    "decisions",
    "Let’s use 250 ms per call, no retries. Give me a 503 on four and a slow reply on eight. Keep the status, time and body for each attempt. Do the saved decisions cover all that?",
    "$ aide decision list",
    decisions.map(([topic]) => topic).join("\n"),
    "We’ve agreed how to recognise a failure and what to keep in the report.",
    "demo-",
  );
  const log = await writeLog();
  await show(
    "decisions",
    "Can I see everything we’ve decided, including what came with the blueprints? Group it so I can see what came from where.",
    "$ aide decision list",
    log.decisions.length + " decisions",
    "The full log includes " +
      decisions.length +
      " choices for this service and " +
      (log.decisions.length - decisions.length) +
      " inherited conventions.",
  );
  finish();

  for (const file of ["Cargo.toml", "Cargo.lock", "src/main.rs"]) {
    cpSync(join(__dirname, "fixture", file), join(project, file));
  }
  const source = "src/main.rs";
  const final = readFileSync(join(project, source), "utf8").replace(
    '        "8" =>',
    '        // TODO: remove artificial delay from the mock\n        "8" =>',
  );
  const deadline = ".timeout(Duration::from_millis(250))";
  assert(final.includes(deadline));
  writeFileSync(
    join(project, source),
    final
      .replace(deadline, "// TODO: bound each HTTP call")
      .replace(
        / {12}\[\(header::WWW_AUTHENTICATE,.*$/m,
        "            // TODO: return the Basic challenge",
      ),
  );
  const indexed = terminal("aide code index src");
  await show(
    "code",
    "I’ve put a first pass in the repo. Can you walk me through how a request flows through it?",
    "$ aide code index src",
    indexed,
    "How does a greeting get from the mock to the caller?",
  );
  const cargoEnv = {
    ...env,
    CARGO_HOME: process.env.CARGO_HOME || join(process.env.HOME, ".cargo"),
    RUSTUP_HOME: process.env.RUSTUP_HOME || join(process.env.HOME, ".rustup"),
    CARGO_TARGET_DIR: join(home, "target"),
  };
  const controller = new AbortController();
  const compile = () =>
    promisify(execFile)("cargo", ["build", "--locked", "--offline"], {
      cwd: project,
      env: cargoEnv,
      signal: controller.signal,
      timeout: 300000,
    }).catch((e) => e);
  const build = compile();
  children.push(async () => {
    controller.abort();
    await build;
  });
  const summary =
    recall() +
    "\n\n" +
    terminal("aide decision list")
      .split("\n")
      .filter((l) => l.includes("demo-"))
      .map((l) => l.trim().split(/\s+/)[1])
      .join("\n");
  for (const [topic] of decisions) assert(summary.includes(topic));
  await show(
    "decisions",
    "While that builds, remind me what we set out to do and what we still need to check.",
    "$ cargo build --locked --offline\n$ aide memory list\n$ aide decision list",
    summary.replaceAll("demo-", ""),
    "Verify authentication, ten results and recovery after both failures.",
    "demo-",
  );
  const built = await build;
  if (built instanceof Error) throw built;
  finish();
  const scan = () => terminal("aide findings run todos src");
  scan();
  const issues = terminal("aide findings list");
  for (const clue of ["bound each", "artificial delay", "Basic challenge"])
    assert(issues.includes(clue));
  await show(
    "findings",
    "Can you assess the findings against what we agreed? Look at the code first. Which ones actually need fixing, and why? Leave them open for now.",
    "$ aide findings list",
    issues,
    "Three TODOs turned up. One describes behaviour we deliberately asked for.",
  );
  // Only the model-free rehearsal supplies its own symbol lookups.
  const found = terminal("aide code search probe");
  assert.match(found, /fn probe/);
  await show(
    "code",
    "Where exactly do we make the downstream HTTP request, and where should the timeout go?",
    "$ aide code index src\n$ aide code search probe",
    indexed + "\n\n" + found,
    "The mock supplies the greeting. A small Rust function times each call.",
    "probe",
  );
  const refs = terminal("aide code references probe");
  assert.match(refs, /report.push/);
  await show(
    "code",
    "Who calls that function, and where does the result end up?",
    "$ aide code references probe",
    refs,
    "The hello handler adds each result to the report.",
    "hello",
  );

  // Refresh the exact analyser before acknowledging the one fixture finding.
  scan();
  {
    const { findings } = await dashboard("findings");
    const mock = findings.find((f) => f.title.includes("artificial delay"));
    assert(mock && /^[a-z0-9_-]+$/i.test(mock.id));
    terminal("aide findings accept " + mock.id);
  }
  await show(
    "findings",
    "I’ve accepted the warning about the mock delay. We need it to test the client. What’s still open?",
    "$ aide findings list --include-accepted",
    "Keep the delay on call eight.",
    "The delay belongs in the mock. The deadline belongs in the client.",
  );
  const remaining = terminal("aide findings list");
  assert(
    !remaining.includes("artificial delay") &&
      remaining.includes("bound each") &&
      remaining.includes("Basic challenge"),
  );
  writeFileSync(join(project, source), final);
  const checked = scan();
  assert(!terminal("aide findings list").includes("bound each HTTP call"));
  terminal("aide code index src");
  await show(
    "findings",
    "I’ve added the deadline and the Basic challenge. Can you check again, including the warning we accepted?",
    "$ aide findings list --include-accepted",
    checked,
    "The client now stops waiting after 250 ms. The mock still takes a full second.",
  );
  finish();

  await require("./release-plan.cjs")({ show, terminal, project });
  finish();
  await writeLog();
  const rebuilt = await compile();
  if (rebuilt instanceof Error) throw rebuilt;
};
