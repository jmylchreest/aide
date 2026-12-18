const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const { join } = require("node:path");
const { tmpdir } = require("node:os");
const { PassThrough } = require("node:stream");
const { EventEmitter } = require("node:events");
const publish = require("./latest.cjs");
const { verifyService } = require("./demos/new-project/contract.cjs");
const { readLine } = require("./process.cjs");
const currentDecisions = require("./current-decisions.cjs");

function recording(t) {
  const root = fs.mkdtempSync(join(tmpdir(), "recording-test-"));
  t.after(() => fs.rmSync(root, { recursive: true, force: true }));
  const out = join(root, "render");
  fs.mkdirSync(out);
  for (const file of [
    "index.html",
    "hello-aide.mp4",
    "instance.json",
    "decisions.html",
    "01-start.mp4",
    "01-start.vtt",
  ])
    fs.writeFileSync(join(out, file), "original");
  fs.writeFileSync(join(out, "chapters.txt"), "file '01-start.mp4'");
  const target = publish(out, "demo-1", root);
  fs.writeFileSync(join(out, "hello-aide.mp4"), "replacement");
  return { root, out, target };
}
const video = (folder) =>
  fs.readFileSync(join(folder, "hello-aide.mp4"), "utf8");

test("replacing one demo preserves the other recording and both links", (t) => {
  const { root, out, target } = recording(t);
  const other = publish(out, "demo-2", root);
  assert.equal(video(target), "original");
  publish(out, "demo-1", root);
  assert.equal(video(target), "replacement");
  assert.equal(video(other), "replacement");
  const index = fs.readFileSync(
    join(root, "hello-aide-preview/index.html"),
    "utf8",
  );
  for (const name of ["demo-1", "demo-2"])
    assert.ok(index.includes(name + "/hello-aide.mp4"));
});
test("empty captions cannot replace the last successful recording", (t) => {
  const { root, out, target } = recording(t);
  fs.truncateSync(join(out, "01-start.vtt"));
  assert.throws(() => publish(out, "demo-1", root), /Incomplete recording/);
  assert.equal(video(target), "original");
});
test("refuse to delete unrecognised files", (t) => {
  const { root, out, target } = recording(t);
  fs.writeFileSync(join(target, "notes.txt"), "keep");
  assert.throws(() => publish(out, "demo-1", root), /Unexpected file/);
  assert.equal(video(target), "original");
});
test("restore the previous recording if the library index cannot be replaced", (t) => {
  const { root, out, target } = recording(t);
  const index = join(root, "hello-aide-preview/index.html");
  fs.unlinkSync(index);
  fs.mkdirSync(index);
  assert.throws(() => publish(out, "demo-1", root), { code: "EISDIR" });
  assert.equal(video(target), "original");
});
test("select the current rationale even when a decision value is reused", () => {
  const current = { topic: "retry", decision: "once", rationale: "updated" };
  assert.deepEqual(
    currentDecisions(
      [{ ...current, rationale: "old" }, current],
      [{ topic: "retry", value: "once", rationale: "updated" }],
    ),
    [current],
  );
});
test("process output distinguishes early exit and stalled startup", async () => {
  await assert.rejects(
    readLine({ next: async () => ({ done: true }) }, "startup"),
    /exited/,
  );
  const keepAlive = setTimeout(() => {}, 1000);
  try {
    await assert.rejects(
      readLine({ next: () => new Promise(() => {}) }, "startup", 10),
      /timed out/,
    );
  } finally {
    clearTimeout(keepAlive);
  }
});

function service() {
  const child = new EventEmitter();
  child.stdout = new PassThrough();
  child.stdout.end("http://127.0.0.1:1234/hello\n");
  return child;
}

test("reject an HTTP error even when it returns JSON and hide private text", async (t) => {
  t.mock.method(globalThis, "fetch", async (url, options) => {
    assert.equal(options.redirect, "error");
    if (
      url.endsWith("AIDE") &&
      options.headers.Authorization === "Basic dXNlcjpwYXNz"
    )
      return Response.json({ error: "private" }, { status: 500 });
    return new Response(null, {
      status: 401,
      headers: { "WWW-Authenticate": "Basic realm=test" },
    });
  });
  await assert.rejects(
    verifyService(service(), "user:pass"),
    /Accept user:password/,
  );
});
test("check both names and film the named response", async (t) => {
  t.mock.method(globalThis, "fetch", async (url, options) => {
    if (options.headers.Authorization !== "Basic dXNlcjpwYXNz")
      return new Response(null, {
        status: 401,
        headers: { "WWW-Authenticate": "Basic realm=test" },
      });
    const name = new URL(url).searchParams.get("name") || "world";
    return Response.json({
      attempts: Array.from({ length: 10 }, (_, i) => ({
        attempt: i + 1,
        ms: i === 7 ? 250 : 1,
        status:
          i === 3 ? "503 Service Unavailable" : i === 7 ? "timeout" : "200 OK",
        content: i === 3 ? "busy" : i === 7 ? null : "Hello, " + name + "!",
      })),
    });
  });
  const result = await verifyService(service(), "user:pass");
  assert.equal(result.attempts[0].content, "Hello, AIDE!");
  assert.equal(globalThis.fetch.mock.callCount(), 4);
});
