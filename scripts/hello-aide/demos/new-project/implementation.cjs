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
    "Let’s build it. The binary should be called hello-aide. Could you try it locally too?",
    "The plan’s in AIDE. Let’s see what Codex builds.",
    "rust-",
  );
  if (!build())
    await ask(
      "code",
      "I can’t find the binary. Does it build offline?",
      "We need a build we can try locally.",
    );
  assert(build(), "Missing Cargo build");
  finish();
  const review = await ask(
    "findings",
    "Could you give this a quick code review? Anything worth worrying about?",
    "Let’s compare the review with the findings in AIDE.",
  );
  const scan = terminal("aide findings list").trim();
  console.log("Review scan:", scan.split("\n")[0]);
  // A decision review can uncover gaps even when the analysers report none.
  if (review?.handled !== "review-notes") {
    if (reviewTools) {
      await ask(
        "findings",
        "Does it do what we agreed? Which gaps can you confirm?",
        "Some problems only show up when you know what we meant.",
      );
    } else if (scan === "No findings found") {
      await ask(
        "decisions",
        "Anything look off compared with our notes? Just have a look for now.",
        "No findings are listed. Let’s check the behaviour too.",
      );
    } else {
      await ask(
        "findings",
        "Which of those actually matter here? Anything else we missed?",
        "Our notes help us judge what matters.",
      );
    }
  }
  await ask(
    "code",
    "Where in the code do we carry on after that timeout?",
    "A slow call shouldn’t hold up the rest.",
  );
  await ask(
    "findings",
    reviewTools
      ? "Can we fix what’s real and test the login and timeout cases? Check it recovers too. Only close what you’ve verified."
      : "Can you fix any real issues? Try a bad login and a timeout, check we recover, then scan again.",
    "What still needs a look?",
  );
  console.log("Reassessment:", terminal("aide findings list").split("\n")[0]);
  finish();
  await ask(
    "decisions",
    "I want to give this to my colleagues. Can we make it easy to run the way we do in production?",
    "We mentioned Docker right at the start.",
  );
  const packaged = () =>
    (has("Dockerfile") || has("Containerfile")) && has(".dockerignore");
  if (!packaged())
    await ask(
      "decisions",
      "Could you add the Docker files to the repo and show me how to run it?",
      "A teammate should have everything they need after cloning.",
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
      "The offline checks failed here. Could you get cargo test and cargo build working with --locked --offline?",
      "Let’s try the build and tests again.",
    );
    check();
  }
  await require("./contract.cjs")({ ask, project, env, check });
  await writeLog();
  finish();
};
