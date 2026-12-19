import { execFileSync } from "node:child_process";
import { mkdirSync, existsSync, readFileSync } from "node:fs";
import { createHash } from "node:crypto";

const release = "demo-media-2026-12-19-turns";
const digest =
  "6249e42b37a124a3eca878a523423e2e66417210447a6ff23e48a854ff02dc4e";
const url = `https://github.com/jmylchreest/aide/releases/download/${release}/demos.tar`;

// Only the published player assets belong in a theme. Raw takes contain
// terminal output, Director traces and local workspace paths.
export async function stageDemos(destination: string) {
  const archive = process.env.AIDE_DEMO_ARCHIVE || `.site/${release}.tar`;
  if (!existsSync(archive) && !process.env.AIDE_DEMO_ARCHIVE) {
    const response = await fetch(url);
    if (!response.ok)
      throw Error(`Cannot download demos: HTTP ${response.status}`);
    const bytes = await response.arrayBuffer();
    verify(bytes);
    mkdirSync(".site", { recursive: true });
    await Bun.write(archive, bytes);
  } else {
    verify(readFileSync(archive));
  }
  const manifest = JSON.parse(
    readFileSync("preview/demos/recordings.json", "utf8"),
  );
  const assets = manifest.flatMap(({ id }: { id: string }) => {
    if (!/^demo-[1-9][0-9]*$/.test(id)) throw Error("Unexpected demo ID");
    return ["mp4", "webp", "vtt"].map((ext) => id + "." + ext);
  });
  execFileSync("tar", ["-xf", archive, "-C", destination, ...assets]);
  await Bun.write(
    destination + "/recordings.js",
    "window.recordings=" + JSON.stringify(manifest) + ";\n",
  );
  return assets;
}

function verify(data: ArrayBuffer | Buffer) {
  if (
    createHash("sha256").update(new Uint8Array(data)).digest("hex") !== digest
  )
    throw Error("Unexpected demo archive checksum");
}
