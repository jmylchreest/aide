import { createHash, randomUUID } from "node:crypto";
import { mkdirSync, readFileSync, readdirSync, realpathSync, renameSync, rmSync, statSync, writeFileSync } from "node:fs";
import { homedir } from "node:os";
import { isAbsolute, join } from "node:path";

interface InstructionScope {
  harness: string;
  sessionId: string;
  cwd: string;
  actorId?: string;
}

function key(...parts: string[]): string {
  return createHash("sha256").update(JSON.stringify(parts)).digest("hex");
}

function fileVersion(path: string): { resolved: string; stamp: string } | undefined {
  try {
    if (!isAbsolute(path)) return;
    const resolved = realpathSync(path);
    const stat = statSync(resolved, { bigint: true });
    if (!stat.isFile()) return;
    const stamp = [stat.dev, stat.ino, stat.size, stat.mtimeNs, stat.ctimeNs].join(":");
    return { resolved, stamp };
  } catch {
    // Missing or unreadable evidence must leave Loom's guidance eligible.
  }
}

/** Cross-process binding between native hook observations and a context read. */
export class HarnessInstructions {
  private readonly sessionDir: string;
  private readonly contextDir: string;

  constructor(scope: InstructionScope, dir = join(homedir(), ".aide", "harness-instructions")) {
    this.sessionDir = join(dir, key(scope.harness, scope.sessionId));
    this.contextDir = join(this.sessionDir, key(realpathSync(scope.cwd), scope.actorId ?? ""));
  }

  record(path: string): void {
    const version = fileVersion(path);
    if (!version) return;
    this.write("loaded-" + key(path), JSON.stringify({ path, ...version }));
  }

  loadedPaths(): string[] {
    let files: string[];
    try {
      files = readdirSync(this.contextDir);
    } catch {
      return [];
    }
    const paths = new Set<string>();
    for (const file of files) {
      if (!file.startsWith("loaded-")) continue;
      try {
        const saved = JSON.parse(readFileSync(join(this.contextDir, file), "utf8"));
        const current = fileVersion(saved.path);
        if (current && current.resolved === saved.resolved && current.stamp === saved.stamp) {
          paths.add(current.resolved);
          if (paths.size === 512) break;
        }
      } catch {
        // Each observation is independent.
      }
    }
    return [...paths];
  }

  hasClaim(source: string, path: string, hash: string): boolean {
    try {
      return readFileSync(join(this.contextDir, "emitted-" + key(source, path)), "utf8") === hash;
    } catch {
      return false;
    }
  }

  claim(source: string, path: string, hash: string): boolean {
    if (this.hasClaim(source, path, hash)) return false;
    try {
      this.write("emitted-" + key(source, path), hash);
    } catch {
      // AIDE can still emit guidance when its local state is unavailable.
    }
    return true;
  }

  contextHash(): string | undefined {
    try {
      const hash = readFileSync(join(this.contextDir, "context-hash"), "utf8");
      if (/^sha256:[a-f0-9]{64}$/.test(hash)) return hash;
    } catch {
      // A missing marker calls for a fresh context read.
    }
  }

  saveContextHash(hash: string): void {
    try {
      this.write("context-hash", hash);
    } catch {
      // The marker is only a cache shortcut.
    }
  }

  reset(): void {
    rmSync(this.sessionDir, { recursive: true, force: true });
  }

  private write(name: string, value: string): void {
    mkdirSync(this.contextDir, { recursive: true, mode: 0o700 });
    const target = join(this.contextDir, name);
    const temp = `${target}.${randomUUID()}.tmp`;
    try {
      writeFileSync(temp, value, { mode: 0o600, flag: "wx" });
      renameSync(temp, target);
    } finally {
      rmSync(temp, { force: true });
    }
  }
}
