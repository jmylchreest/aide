const { readFileSync, writeFileSync } = require("node:fs");
const { join } = require("node:path");
const { randomUUID } = require("node:crypto");
const { verifyService } = require("./demos/new-project/contract.cjs");

module.exports = async function report({
  project,
  binary,
  launch,
  movie,
  title,
}) {
  const credentials = "example:" + randomUUID();
  writeFileSync(join(project, "users.txt"), credentials);
  const app = launch(binary, []);
  const { attempts, rejected } = await verifyService(app, credentials);
  await movie.page.goto("about:blank");
  await movie.page.setContent(
    readFileSync(join(__dirname, "report.html"), "utf8"),
  );
  await movie.page.addStyleTag({ content: await movie.fonts() });
  await movie.page.evaluate(async () => {
    document.body.className = "site-type";
    await document.fonts.ready;
  });
  await movie.page.evaluate((rows) => {
    for (const { attempt, status, ms, content } of rows) {
      const tr = document.querySelector("table").insertRow();
      if (status !== "200 OK") tr.className = "failed";
      for (const value of [attempt, status, ms + " ms", content ?? "—"])
        tr.insertCell().textContent = value;
    }
  }, attempts);
  await movie.shot(
    title,
    "",
    "Our HTTP checks passed. We saw a 401 and the Basic challenge, a 503 on four, a timeout on eight and eight greetings. How does that compare with the decisions?",
    "GET /hello?name=AIDE\n\nWithout credentials → " +
      rejected +
      "\nWith credentials → " +
      attempts.length +
      " attempts",
    attempts
      .filter((r) => r.status !== "200 OK")
      .map((r) => "#" + r.attempt + "   " + r.status + "\n     " + r.ms + " ms")
      .join("\n\n") +
      "\n\n#10  " +
      attempts.at(-1).content,
    "Calls five and nine succeed. Every attempt stays visible.",
  );
};
