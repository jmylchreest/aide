const { setTimeout: delay } = require("node:timers/promises");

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

module.exports = { readLine };
