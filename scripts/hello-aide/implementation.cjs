const assert = require("node:assert/strict");
const { existsSync } = require("node:fs");
const { join } = require("node:path");
const { execFileSync } = require("node:child_process");
module.exports = async function implementation({
  ask,
  finish,
  project,
  env,
  terminal,
  writeLog,
  reviewTools,
}) {
  const has = (f) => existsSync(join(project, f));
  const build = () => has("Cargo.lock") && has("target/debug/hello-aide");
  await ask(
    "decisions",
    "Let’s build it.",
    "Codex starts from the decisions saved in the previous chapter.",
    "rust-",
  );
  await ask(
    "code",
    "Can you index the Rust code and walk me through a request?",
    "Following the greeting from the handler to the mock.",
  );
  if (!build())
    await ask(
      "code",
      "I don’t see the debug binary yet. Please fix any build errors, run cargo build --offline for hello-aide and refresh the source index.",
      "Checking the build before reviewing the request path.",
    );
  assert(build(), "Missing Cargo build");
  finish();
  await ask(
    "findings",
    "Can you run a full AIDE scan of the Rust sources? Just show me what the analysers reported.",
    "The Findings tab shows the results of AIDE’s static checks.",
  );
  const scan = terminal("aide findings list").trim();
  console.log("Review scan:", scan.split("\n")[0]);
  // A decision review can uncover gaps even when the analysers report none.
  if (reviewTools) {
    await ask(
      "findings",
      "How does the code hold up against our decisions? Log any gaps you can confirm so we can work through them.",
      "Code review can pick up issues the automated checks missed.",
    );
  } else if (scan === "No findings found") {
    await ask(
      "decisions",
      "What did the scan miss? Check the code against our decisions before we change anything.",
      "The scan came back clean. Codex checks the code against our decisions.",
    );
  } else {
    await ask(
      "findings",
      "Which of those findings matter given our decisions? Can you check the code for anything else we missed before we change it?",
      "Codex compares the reported findings with our decisions and checks for other gaps.",
    );
  }
  await ask(
    "code",
    "Where do we make the downstream call? Can you trace what happens when it times out?",
    "Tracing the slow request through the code index.",
  );
  await ask(
    "findings",
    reviewTools
      ? "Let’s fix those gaps. Test authentication, timeouts and recovery, then rescan and close only what you’ve verified. What’s left?"
      : "Fix any genuine gaps and test authentication, timeouts and recovery. Scan again and list the scan results separately from any open design questions.",
    "Checking what’s still open after the fixes and tests.",
  );
  console.log("Reassessment:", terminal("aide findings list").split("\n")[0]);
  finish();
  await ask(
    "decisions",
    "I want to give this to my colleagues so they can run it the way we do in production.",
    "What will a colleague need to run this from a fresh checkout?",
  );
  const packaged = () =>
    (has("Dockerfile") || has("Containerfile")) && has(".dockerignore");
  if (!packaged())
    await ask(
      "decisions",
      "Can you put what they’ll need in the repo and show me how they’d run it?",
      "Checking what a teammate will get from Git.",
    );
  assert(packaged(), "Packaging incomplete");
  await writeLog();
  const cargo = (args) =>
    execFileSync("cargo", [...args, "--locked", "--offline"], {
      cwd: project,
      env,
      encoding: "utf8",
      timeout: 180000,
      stdio: "pipe",
    });
  const check = () => {
    const output = cargo(["test"]);
    assert(
      /test result: ok\. [1-9]/.test(output),
      "Expected passing Rust tests",
    );
    cargo(["build"]);
    console.log("Verified", output.match(/test result: ok\. \d+ passed/g));
  };
  try {
    check();
  } catch {
    await ask(
      "decisions",
      "The independent locked, offline checks didn’t pass. Please make sure there are Rust tests, run cargo test --locked --offline and cargo build --locked --offline and resolve failures.",
      "Rechecking the local build and tests.",
    );
    check();
  }
  await require("./contract.cjs")({ ask, project, env, check });
  await writeLog();
  finish();
};
