const { setTimeout: delay } = require("node:timers/promises");

// Register before awaiting startup. A short-lived process can close before cleanup begins.
function onShutdown(child) {
  const closed = new Promise((resolve) => child.once("close", resolve));
  return async () => {
    child.kill();
    if (
      await Promise.race([
        closed.then(() => true),
        delay(2000, false, { ref: false }),
      ])
    )
      return;
    child.kill("SIGKILL");
    await closed;
  };
}

async function readLine(lines, operation, timeout = 15000) {
  const controller = new AbortController();
  try {
    const result = await Promise.race([
      lines.next(),
      delay(timeout, null, { signal: controller.signal, ref: false }),
    ]);
    if (!result) throw Error(operation + " timed out");
    if (result.done) throw Error("Process exited during " + operation);
    return result.value;
  } finally {
    controller.abort();
  }
}

module.exports = { onShutdown, readLine };
