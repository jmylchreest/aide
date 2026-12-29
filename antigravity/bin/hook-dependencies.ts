// A host may load multiple hooks concurrently from a read-only plugin cache.
// Install the lockfile's runtime dependencies once in its writable data area.
import { spawnSync } from "child_process";
import {
  copyFileSync,
  existsSync,
  mkdirSync,
  readdirSync,
  writeFileSync,
  rmSync,
} from "fs";
import { join, resolve } from "path";
import { acquireBinaryDownloadLock } from "../src/lib/binary-download-lock.js";

const root = resolve(import.meta.dirname, "..");
const dir = process.argv[2];
mkdirSync(dir, { recursive: true });
const release = await acquireBinaryDownloadLock(dir, 16000);
try {
  const packages = ["which", "cross-spawn", "smol-toml"];
  const ready = join(dir, ".ready");
  if (
    !existsSync(ready) ||
    !packages.every((name) =>
      existsSync(join(dir, "node_modules", name, "package.json")),
    )
  ) {
    rmSync(ready, { force: true });
    for (const name of ["package.json", "bun.lock"]) {
      copyFileSync(join(root, name), join(dir, name));
    }
    // Frozen installs require metadata for every workspace in the lockfile.
    for (const workspace of readdirSync(join(root, "packages"))) {
      const path = join("packages", workspace);
      if (!existsSync(join(root, path, "package.json"))) continue;
      mkdirSync(join(dir, path), { recursive: true });
      copyFileSync(
        join(root, path, "package.json"),
        join(dir, path, "package.json"),
      );
    }
    const install = spawnSync(
      process.execPath,
      ["install", "--production", "--ignore-scripts", "--frozen-lockfile"],
      {
        cwd: dir,
        stdio: ["ignore", "ignore", "inherit"],
        timeout: 15000,
      },
    );
    if (install.error) throw install.error;
    if (install.status === 0) writeFileSync(ready, "");
    process.exitCode = install.status ?? 1;
  }
} finally {
  release();
}
