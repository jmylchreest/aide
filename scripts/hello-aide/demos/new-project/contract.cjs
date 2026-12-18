// Exercise a fresh process before the filmed report. Give the developer a
// failing check, never the generated credential or untrusted response text.
const fs = require("node:fs");
const { join } = require("node:path");
const { spawn } = require("node:child_process");
const { once } = require("node:events");
const { createInterface } = require("node:readline");
const { setTimeout: delay } = require("node:timers/promises");
const { onShutdown } = require("../../process.cjs");
const { randomUUID } = require("node:crypto");
async function probe(project, env) {
  const cwd = fs.mkdtempSync(join(env.HOME, "contract-"));
  const user = "example:" + randomUUID();
  fs.writeFileSync(join(cwd, "users.txt"), user);
  const child = spawn(join(project, "target/debug/hello-aide"), [], {
    cwd,
    env,
    stdio: ["ignore", "pipe", "ignore"],
  });
  const stop = onShutdown(child);
  try {
    await verifyService(child, user);
    return null;
  } catch (error) {
    return error.message;
  } finally {
    await stop();
    fs.rmSync(cwd, { recursive: true, force: true });
  }
}

async function verifyService(child, user) {
  const lines = createInterface({ input: child.stdout });
  let requirement =
    "Print only the full http://127.0.0.1:PORT/hello URL as the first stdout line at startup. Read users.txt from the working directory.";
  try {
    const [url] = await Promise.race([
      once(lines, "line"),
      once(child, "close"),
      delay(5000, [], { ref: false }),
    ]);
    if (!/^http:\/\/127\.0\.0\.1:\d+\/hello$/.test(url))
      throw Error(requirement);
    const get = (name, credentials) =>
      fetch(url + name, {
        redirect: "error",
        signal: AbortSignal.timeout(5000),
        headers: credentials
          ? {
              Authorization:
                "Basic " + Buffer.from(credentials).toString("base64"),
            }
          : {},
      });
    requirement =
      "Return 401 with a Basic challenge for missing or incorrect credentials.";
    let rejected, report;
    for (const creds of [null, "wrong"]) {
      const r = await get("?name=AIDE", creds);
      rejected = r.status;
      if (
        r.status !== 401 ||
        !/^Basic /.test(r.headers.get("www-authenticate"))
      )
        throw Error(requirement);
    }
    for (const [query, name] of [
      ["?name=AIDE", "AIDE"],
      ["", "world"],
    ]) {
      requirement =
        "Accept user:password from users.txt without a trailing newline. Return ten JSON attempts under attempts for GET /hello.";
      const response = await get(query, user);
      if (response.status !== 200) throw Error(requirement);
      const { attempts } = await response.json();
      if (query) report = attempts;
      if (!Array.isArray(attempts) || attempts.length !== 10)
        throw Error(requirement);
      requirement =
        "Use numbered attempts (1–10), numeric ms, status strings 200 OK, 503 Service Unavailable or timeout, and content Hello, AIDE! (world by default), busy on four or null on eight. Keep the 250 ms deadline.";
      for (const [i, row] of attempts.entries()) {
        if (
          row.attempt !== i + 1 ||
          !Number.isFinite(row.ms) ||
          row.ms < 0 ||
          row.status !==
            (i === 3
              ? "503 Service Unavailable"
              : i === 7
                ? "timeout"
                : "200 OK") ||
          row.content !==
            (i === 3 ? "busy" : i === 7 ? null : "Hello, " + name + "!")
        )
          throw Error(requirement);
      }
      if (attempts[7].ms < 240 || attempts[7].ms >= 1000)
        throw Error(requirement);
    }
    return { attempts: report, rejected };
  } catch {
    throw Error(requirement);
  } finally {
    lines.close();
  }
}
module.exports = async function contract({ ask, project, env, check }) {
  await ask(
    "decisions",
    "Before handing this over, check the decision log against the code. One authenticated GET /hello should return the entire report, with ten mock calls numbered afresh for each request. Update any earlier decisions that still describe a separate client, a single forwarded response or a global counter. Keep the reasoning.",
    "Making sure a teammate will find the current design in the log.",
  );
  for (let i = 0; i < 3; i++) {
    const problem = await probe(project, env);
    if (!problem) {
      console.log(
        "Verified HTTP authentication, timings, content and default name",
      );
      return;
    }
    if (i === 2) throw Error(problem);
    await ask(
      "decisions",
      "Our HTTP check failed. " +
        problem +
        " Please fix it, rerun the tests and rebuild offline.",
      "Checking the service against the test client’s expectations.",
    );
    check();
  }
};
module.exports.verifyService = verifyService;
