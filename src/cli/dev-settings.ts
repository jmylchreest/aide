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
