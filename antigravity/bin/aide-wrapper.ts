#!/usr/bin/env bun
/**
 * The marketplace may start MCP before SessionStart installs hook dependencies.
 * Keep this path dependency-free, including the binary installer.
 */
import { spawnSync } from "child_process";
import { appendFileSync, mkdirSync, realpathSync } from "fs";
import { dirname, join } from "path";
import { fileURLToPath } from "url";
import {
  binaryLocation,
  pluginDataDirectory,
} from "../src/lib/binary-runtime.js";
import { downloadAideBinary } from "../src/lib/binary-install.js";

const root = realpathSync(join(dirname(fileURLToPath(import.meta.url)), ".."));
const data = pluginDataDirectory();
const pluginData = data ?? join(root, ".aide");

async function main() {
  const location = binaryLocation(root, data);
  let binary = location.binary;
  if (!binary) {
    if (location.dev)
      throw new Error("Build the development binary in " + root);
    if (!location.version) throw new Error("No release version in " + root);
    const result = await downloadAideBinary(location.dest, {
      pluginVersion: location.version,
      useStderr: true,
    });
    if (!result.success || !result.path) throw new Error(result.message);
    binary = result.path;
  }
  try {
    const logDir = join(pluginData, "_logs");
    mkdirSync(logDir, { recursive: true });
    appendFileSync(
      join(logDir, "wrapper.log"),
      [
        new Date().toISOString(),
        "PLUGIN_ROOT=" + root,
        "PLUGIN_DATA=" + pluginData,
        "Executing: " + binary,
      ].join(" ") + "\n",
    );
  } catch {
    // Read-only plugin installations can still launch their installed binary.
  }
  const result = spawnSync(binary, process.argv.slice(2), {
    stdio: "inherit",
    env: { ...process.env, AIDE_PLUGIN_ROOT: root, PLUGIN_DATA: pluginData },
  });
  if (result.error) throw result.error;
  process.exitCode = result.status ?? 1;
}

main().catch((error) => {
  console.error("[aide-wrapper]", error.message);
  process.exitCode = 1;
});
