const { execFileSync } = require("node:child_process");
const { resolve, join } = require("node:path");
const { unlinkSync } = require("node:fs");
const assert = require("node:assert/strict");

function repositoryPath(repository, base) {
  assert(
    typeof repository === "string" && repository.trim(),
    "A repository is required",
  );
  if (repository.startsWith("https://")) {
    const url = new URL(repository);
    assert(
      !url.username && !url.password && !url.search && !url.hash,
      "Use a public HTTPS URL without credentials",
    );
    return url.href;
  }
  assert(
    !repository.includes("://") && !/^[^/]+@[^/]+:/.test(repository),
    "Use a local repository or public HTTPS URL",
  );
  return resolve(base, repository);
}

function validateRef({ ref = "main", commit }) {
  if (commit !== undefined)
    assert(/^[a-f0-9]{40}$/.test(commit), "Expected a full commit ID");
  assert(
    typeof ref === "string" &&
      /^[a-zA-Z0-9][a-zA-Z0-9._/-]*$/.test(ref) &&
      !ref.includes(".."),
    "Invalid Git ref",
  );
}
// Both the filmed clone and the unattended checkout start at the same immutable commit.
function prepare(
  home,
  env,
  { ref = "main", commit, repository },
  base,
  mirrorName = "project.git",
) {
  validateRef({ ref, commit });
  const source = repositoryPath(repository, base);
  const mirror = join(home, "team", mirrorName);
  const git = (...args) =>
    execFileSync("git", args, {
      cwd: home,
      env: { ...env, GIT_TERMINAL_PROMPT: "0" },
      encoding: "utf8",
      timeout: 120000,
    }).trim();
  git("init", "-q", "--bare", "-b", "main", mirror);
  const tag = ref.startsWith("refs/tags/")
    ? ref
    : /^v\d+\.\d+\.\d+$/.test(ref)
      ? "refs/tags/" + ref
      : null;
  git(
    "-C",
    mirror,
    "fetch",
    "--quiet",
    "--no-tags",
    "--depth=20",
    source,
    tag ? tag + ":" + tag : ref === "main" ? "refs/heads/main" : ref,
  );
  const revision = git("-C", mirror, "rev-parse", "FETCH_HEAD^{commit}");
  if (commit !== undefined)
    assert.equal(
      revision,
      commit,
      "Source does not match the configured commit",
    );
  git("-C", mirror, "update-ref", "refs/heads/main", revision);
  unlinkSync(join(mirror, "FETCH_HEAD"));
  return { ref, revision };
}
module.exports = { prepare, repositoryPath, validateRef };
