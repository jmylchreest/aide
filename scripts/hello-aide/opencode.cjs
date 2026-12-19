const { execFileSync, spawn } = require("node:child_process");
const fs = require("node:fs");
const { join } = require("node:path");
const decisions = require("./decisions.cjs");

function credential() {
  try {
    const key = (
      process.env.OPENROUTER_API_KEY ||
      execFileSync(
        "rosec",
        [
          "get",
          "--no-unlock",
          "--attr",
          "custom.API Key: AI Assistant",
          "name=openrouter.ai",
        ],
        { encoding: "utf8", stdio: "pipe" },
      )
    ).trim();
    if (key.startsWith("sk-or-")) return key;
  } catch {
    // Never include credential helper output in the error.
  }
  throw Error(
    "Unlock the OpenRouter entry in rosec or supply OPENROUTER_API_KEY.",
  );
}

async function demo(root, check, naturalQuestion) {
  const release = require("./release.cjs")(root);
  const aide = fs.realpathSync(join(release, "aide"));
  const author = join(root, "author");
  const home = join(root, "teammate");
  const source = join(author, "hello-aide");
  const project = join(home, "hello-aide");
  for (const dir of [author, home]) fs.mkdirSync(dir);
  const env = {
    HOME: author,
    TMPDIR: author,
    PATH: "/usr/bin:/bin",
    LANG: "C.UTF-8",
    GIT_CONFIG_NOSYSTEM: "1",
    TERM: process.env.TERM || "xterm-256color",
  };
  let cwd = author;
  const run = (cmd, ...args) =>
    execFileSync(cmd, args, { cwd, env, encoding: "utf8", timeout: 30000 });
  run("git", "init", "-q", "hello-aide");
  cwd = source;
  for (const file of ["Cargo.toml", "Cargo.lock", "src/main.rs"])
    fs.cpSync(join(__dirname, "fixture", file), join(source, file));
  run(aide, "blueprint", "import", "rust", "rust-github-actions");
  for (const [topic, answer, why] of decisions)
    run(aide, "decision", "set", topic, answer, "--rationale=" + why);
  const topics = () =>
    run(aide, "decision", "list")
      .trim()
      .split("\n")
      .slice(1)
      .map((line) => line.trim().split(/\s+/)[1])
      .sort();
  const expected = topics();
  if (
    !expected.includes("rust-testing") ||
    !expected.includes("rust-ci-workflow")
  )
    throw Error("Rust blueprints missing.");
  fs.mkdirSync(join(source, ".aide/config"), { recursive: true });
  fs.writeFileSync(
    join(source, ".aide/config/aide.json"),
    JSON.stringify({ share: { auto_import: true } }),
  );
  run(aide, "share", "export", "--decisions");
  run(
    "git",
    "add",
    "-f",
    ".aide/config/aide.json",
    ".aide/shared",
    "Cargo.toml",
    "Cargo.lock",
    "src/main.rs",
  );
  run(
    "git",
    "-c",
    "user.name=Demo",
    "-c",
    "user.email=demo@example.invalid",
    "commit",
    "-qm",
    "Share Hello AIDE",
  );

  cwd = env.HOME = env.TMPDIR = home;
  run("git", "clone", "--no-local", "-q", source, "hello-aide");
  cwd = project;
  const model = configure(home, aide);
  const args = check
    ? [
        "run",
        "--standalone",
        "--format",
        "json",
        naturalQuestion
          ? "Call eight keeps timing out. Is that expected?"
          : "Look up demo-failures and demo-deadline with aide_decision_get. Why is call eight slow and when does our client give up? One short sentence.",
      ]
    : ["--standalone"];
  const child = spawn("opencode", args, {
    env: { ...env, OPENROUTER_API_KEY: credential() },
    cwd,
    encoding: "utf8",
    stdio: check ? "pipe" : "inherit",
    timeout: check ? 120000 : undefined,
  });
  let output = "";
  child.stdout?.setEncoding("utf8").on("data", (chunk) => {
    output += chunk;
  });
  child.stderr?.resume();
  const stop = () => child.kill("SIGTERM");
  process.on("SIGINT", stop);
  process.on("SIGTERM", stop);
  try {
    const [code] = await require("node:events").once(child, "close");
    if (code !== 0)
      throw Error(
        "OpenCode failed. Check the OpenRouter account and model availability.",
      );
  } finally {
    process.off("SIGINT", stop);
    process.off("SIGTERM", stop);
  }
  require("node:assert/strict").deepEqual(topics(), expected);
  for (const [topic, answer] of decisions)
    if (!run(aide, "decision", "get", topic).includes(answer))
      throw Error("Missing " + topic);
  if (check)
    require("./hooks.cjs").verify(
      (...args) => run(aide, ...args),
      "opencode-system",
    );
  if (check) {
    const events = output
      .trim()
      .split("\n")
      .flatMap((line) => {
        try {
          return [JSON.parse(line)];
        } catch {
          return [];
        }
      });
    const lookups = events
      .map((e) => e.part)
      .filter(
        (part) =>
          part?.tool === "aide_decision_get" &&
          part.state.status === "completed",
      );
    if (!naturalQuestion)
      for (const topic of ["demo-failures", "demo-deadline"])
        if (
          !lookups.some((part) =>
            Object.values(part.state.input).includes(topic),
          )
        )
          throw Error("OpenCode did not retrieve " + topic);
    const answer = events
      .filter((e) => e.type === "text")
      .map((e) => e.part.text)
      .join("");
    if (naturalQuestion) console.log(answer);
    if (
      !/250\s*(ms|milliseconds)/i.test(answer) ||
      !/(one|1)\s*[- ]?s(ec(ond)?)?\b|1,?000\s*ms/i.test(answer)
    )
      throw Error("Could not confirm the delay and deadline in the answer.");
    console.log(
      model,
      naturalQuestion
        ? "verified timings with " + lookups.length + " decision lookups across"
        : "verified both lookups and timings across",
      expected.length,
      "shared decisions.",
    );
  }
}

if (require.main === module) {
  process.umask(0o077);
  const root = fs.mkdtempSync("/tmp/aide-opencode-");
  const naturalQuestion = process.argv.includes("--check-context");
  demo(
    root,
    naturalQuestion || process.argv.includes("--check"),
    naturalQuestion,
  ).finally(() => fs.rmSync(root, { recursive: true, force: true }));
}
function configure(home, aide) {
  const model = "openrouter/z-ai/glm-5.3-flash";
  const config = {
    model,
    plugin: [
      process.env.AIDE_SOURCE
        ? join(process.env.AIDE_SOURCE, "packages", "opencode-plugin")
        : require("./hooks.cjs").plugin(
            fs.readFileSync(join(aide, "..", "version"), "utf8").trim(),
          ),
    ],
    small_model: model,
    enabled_providers: ["openrouter"],
    share: "disabled",
    autoupdate: false,
    permission: {
      "*": "deny",
      aide_decision_get: "allow",
      aide_decision_list: "allow",
    },
    mcp: {
      aide: {
        type: "local",
        command: ["/usr/bin/env", "-u", "OPENROUTER_API_KEY", aide, "mcp"],
      },
    },
  };
  fs.mkdirSync(join(home, ".config/opencode"), { recursive: true });
  fs.writeFileSync(
    join(home, ".config/opencode/opencode.json"),
    JSON.stringify(config),
  );
  return model;
}
module.exports = { configure, credential };
