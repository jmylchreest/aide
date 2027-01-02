#!/usr/bin/env node
/* global console, process */
/**
 * Copies TypeScript source files from the root project into the
 * opencode-plugin package for standalone distribution.
 *
 * Since OpenCode runs on Bun (which natively supports TypeScript),
 * we ship .ts source directly — no compilation step needed.
 *
 * Run from packages/opencode-plugin/ or via `npm run copy-src`.
 */

import {
  cpSync,
  mkdirSync,
  existsSync,
  copyFileSync,
  chmodSync,
  rmSync,
} from "fs";
import { join, dirname } from "path";
import { fileURLToPath } from "url";

const __dirname = dirname(fileURLToPath(import.meta.url));
const pkgRoot = join(__dirname, "..");
const repoRoot = join(pkgRoot, "..", "..");

const rootSrc = join(repoRoot, "src");
if (!existsSync(rootSrc)) {
  console.error("ERROR: Root src/ not found.");
  process.exit(1);
}

// Source directories to copy wholesale
const dirs = ["opencode", "pi", "core", "cli", "lib", "hooks"];
for (const dir of dirs) {
  const src = join(rootSrc, dir);
  const dest = join(pkgRoot, "src", dir);
  if (!existsSync(src)) {
    console.error(`ERROR: ${src} not found`);
    process.exit(1);
  }
  // Clean before copy: cpSync is additive, so deletions in the root src/
  // would otherwise persist forever in the generated tree.
  rmSync(dest, { recursive: true, force: true });
  mkdirSync(dest, { recursive: true });
  cpSync(src, dest, { recursive: true });
  console.log(`  copied src/${dir}/`);
}

// Copy skills/ directory (built-in skill definitions)
const skillsSrc = join(repoRoot, "skills");
const skillsDest = join(pkgRoot, "skills");
if (existsSync(skillsSrc)) {
  mkdirSync(skillsDest, { recursive: true });
  cpSync(skillsSrc, skillsDest, { recursive: true });
  console.log("  copied skills/");
} else {
  console.error("WARNING: skills/ directory not found at repo root");
}

// Copy bin/aide-wrapper.ts
const binDest = join(pkgRoot, "bin");
mkdirSync(binDest, { recursive: true });

const wrapperSrc = join(repoRoot, "bin", "aide-wrapper.ts");
const wrapperDest = join(binDest, "aide-wrapper.ts");
if (existsSync(wrapperSrc)) {
  copyFileSync(wrapperSrc, wrapperDest);
  console.log("  copied bin/aide-wrapper.ts");
}

console.log("\nPackage src/ ready for publishing.");
