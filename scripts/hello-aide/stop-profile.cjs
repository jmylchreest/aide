// The CLI can leave a background server and a detached maintenance helper.
// Only signal a process whose executable belongs to this private profile.
const { execFileSync } = require("node:child_process");
const { readlinkSync, readdirSync } = require("node:fs");
const { setTimeout: delay } = require("node:timers/promises");
module.exports = async function stopProfile(env) {
  const profile = env.CODEX_HOME;
  if (!/^\/(?:var\/)?tmp\/aide-demo-[a-zA-Z0-9]+\/\.codex$/.test(profile))
    throw Error("Expected a private demo profile");
  try {
    execFileSync("codex", ["app-server", "daemon", "stop"], {
      env,
      cwd: env.HOME,
      stdio: "ignore",
      timeout: 5000,
    });
  } catch {
    // The window can disappear before the daemon finishes initialising.
  }
  for (const signal of ["SIGTERM", "SIGKILL", null]) {
    let running = false;
    for (const pid of readdirSync("/proc").filter((name) =>
      /^\d+$/.test(name),
    )) {
      try {
        const exe = readlinkSync("/proc/" + pid + "/exe");
        if (!exe.startsWith(profile + "/packages/app-server-daemon/")) continue;
        running = true;
        if (signal) process.kill(Number(pid), signal);
      } catch (e) {
        if (!["EACCES", "ENOENT", "ESRCH"].includes(e.code)) throw e;
      }
    }
    if (!running) return;
    if (!signal) throw Error("Could not stop Codex helper in " + profile);
    await delay(500);
  }
};
