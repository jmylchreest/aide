const fs = require("node:fs");
const { join } = require("node:path");
module.exports = async function releasePlan({ show, terminal, project }) {
  const catalogue = terminal("aide blueprint list");
  const names = catalogue
    .split("\n")
    .filter((l) => /^[\w-]*(docker|podman|container|oci)[\w-]*\s/i.test(l));
  await show(
    "decisions",
    "How could another developer run this with Docker or Podman while keeping it local? What should we keep out of the image?",
    "$ aide blueprint list",
    names.join("\n") || "No dedicated container blueprint",
    names.length
      ? "We can compare the packaging options against the project’s scope."
      : "There’s no dedicated container blueprint in this release. The local-only decision still applies.",
    "demo-scope",
  );
  const choice =
    "Build one non-root OCI image for Docker and Podman. Mount users.txt read-only at runtime and keep both listeners on loopback.";
  terminal(
    "aide decision set demo-packaging '" +
      choice +
      "' --rationale='Keep test credentials out of image layers and run the client in the same network namespace.'",
  );
  fs.writeFileSync(
    join(project, "Containerfile"),
    `FROM rust:1.88-bookworm AS build
WORKDIR /build
COPY Cargo.toml Cargo.lock ./
COPY src ./src
RUN cargo build --locked --release

FROM debian:bookworm-slim
WORKDIR /app
COPY --from=build /build/target/release/hello-aide /app/hello-aide
USER 65532:65532
ENTRYPOINT ["/app/hello-aide"]
`,
  );
  fs.writeFileSync(
    join(project, ".dockerignore"),
    "*\n!Cargo.toml\n!Cargo.lock\n!src/\n!src/**\n",
  );
  await show(
    "decisions",
    "Let’s keep one image for both. We’ve added the Containerfile and recorded the plan. Where should we run the test client, and what still needs testing before release?",
    "$ aide decision get demo-packaging",
    choice,
    "Both services stay on loopback. The test client needs to share their network namespace.",
    "demo-packaging",
  );
};
