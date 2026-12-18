const { spawn } = require("node:child_process");
const { mkdtempSync, rmSync, writeFileSync } = require("node:fs");
const { tmpdir } = require("node:os");
const { join } = require("node:path");

// Keep terminal text off the command line. A CLI must return one small JSON object.
function pipe(argv, input, timeoutMs, cwd, env) {
  return new Promise((resolve, reject) => {
    const [file, ...args] = argv;
    const group = process.platform !== "win32";
    const child = spawn(file, args, {
      cwd,
      env,
      detached: group,
      stdio: ["pipe", "pipe", "ignore"],
    });
    let output = "",
      failure;
    function stop(error) {
      failure = error;
      try {
        if (group && child.pid) process.kill(-child.pid, "SIGKILL");
        else child.kill("SIGKILL");
      } catch (e) {
        if (e.code !== "ESRCH") failure = e;
      }
    }
    const timer = setTimeout(
      () => stop(new DOMException("Director deadline", "TimeoutError")),
      timeoutMs,
    );
    child.on("error", (error) => {
      failure = error;
    });
    child.stdout.setEncoding("utf8").on("data", (text) => {
      if (failure) return;
      output += text;
      if (output.length > 16384) stop(Error("Director output too long"));
    });
    child.on("close", (code) => {
      clearTimeout(timer);
      if (failure || code !== 0)
        reject(failure || Error("Director command failed"));
      else resolve(output.trim());
    });
    child.stdin.on("error", (error) => {
      if (error.code !== "EPIPE" && !failure) failure = error;
    });
    child.stdin.end(JSON.stringify(input) + "\n");
  });
}
async function commandChoice(config, input, schema) {
  if (config.provider === "command")
    return pipe(
      config.command,
      { ...input, model: config.model },
      config.timeoutMs,
    );
  const cwd = mkdtempSync(join(tmpdir(), "demostage-director-"));
  try {
    const file = join(cwd, "choice.json");
    writeFileSync(file, JSON.stringify(schema), { mode: 0o600 });
    const args = [
      "codex",
      "exec",
      "--ephemeral",
      "--skip-git-repo-check",
      "--ignore-user-config",
      "--sandbox",
      "read-only",
      "--model",
      config.model,
      "-c",
      'model_reasoning_effort="low"',
      "-c",
      "project_doc_max_bytes=0",
      "--output-schema",
      file,
    ];
    for (const feature of [
      "hooks",
      "memories",
      "shell_tool",
      "apps",
      "plugins",
      "shell_snapshot",
    ])
      args.push("--disable", feature);
    const env = { ...process.env };
    delete env.DEMOSTAGE_DIRECTOR;
    delete env.CODEX_THREAD_ID;
    return await pipe([...args, "-"], input, config.timeoutMs, cwd, env);
  } finally {
    rmSync(cwd, { recursive: true, force: true });
  }
}
module.exports = { commandChoice };
