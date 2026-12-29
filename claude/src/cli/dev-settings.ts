import {
  chmodSync,
  lstatSync,
  mkdtempSync,
  realpathSync,
  renameSync,
  rmSync,
  statSync,
  writeFileSync,
} from "node:fs";
import { dirname, isAbsolute, join, resolve } from "node:path";

// Never run a script from a saved path. Show the two explicit steps so the
// owner can restore its project settings before another checkout takes over.
export class DevModeConflict extends Error {
  constructor(
    platform: string,
    readonly owner: string,
    repo: string,
  ) {
    const toggle = (root: string) =>
      "'" + join(root, "aide-dev-toggle.sh").replace(/'/g, "'\\''") + "'";
    super(
      `${platform} dev mode belongs to ${owner}.\n` +
        "To switch safely, run its prod toggle first, then enable dev here.\n" +
        `  ${toggle(owner)} prod &&\n  ${toggle(repo)} dev`,
    );
  }
}

export function checkDevOwner(platform: string, owner: string, repo: string) {
  if (!isAbsolute(owner))
    throw new Error(`Invalid ${platform} dev snapshot path`);
  // A deleted checkout can be recovered. Permission and I/O errors still fail.
  let canonical: string;
  try {
    canonical = realpathSync(owner);
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code === "ENOENT") return;
    throw error;
  }
  if (canonical !== realpathSync(repo))
    throw new DevModeConflict(platform, owner, repo);
}

/** Status is read-only and can still report the other platforms. */
export function describeDevMode(read: () => string): string {
  try {
    return read();
  } catch (error) {
    if (error instanceof DevModeConflict)
      return `dev (owned by ${error.owner})`;
    throw error;
  }
}

// Stage beside the real file so a failed write leaves the original intact
// and a dotfiles symlink keeps pointing at the same target.
export function writeSetting(path: string, value: string): void {
  const current = lstatSync(path, { throwIfNoEntry: false });
  const target = current ? realpathSync(path) : path;
  const mode = current ? statSync(target).mode & 0o777 : 0o600;
  const staging = mkdtempSync(join(dirname(target), ".aide-toggle-"));
  const file = join(staging, "setting");
  try {
    writeFileSync(file, value, { mode: 0o600 });
    chmodSync(file, mode);
    renameSync(file, target);
  } finally {
    rmSync(staging, { recursive: true, force: true });
  }
}

/** Compare explicit configured files; never infer a root or resolve on PATH. */
export function sameLocalFile(candidate: unknown, expected: string): boolean {
  if (typeof candidate !== "string" || !isAbsolute(candidate)) return false;
  if (resolve(candidate) === resolve(expected)) return true;
  try {
    return realpathSync(candidate) === realpathSync(expected);
  } catch {
    return false;
  }
}
