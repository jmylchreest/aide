/** Build host-specific catalogs from one source tree, without user configuration. */
import {
  cpSync,
  mkdirSync,
  readFileSync,
  readdirSync,
  writeFileSync,
} from "node:fs";
import { dirname, join, resolve } from "node:path";
import { generateHooksJson } from "../src/cli/codex-config.js";
import { packageLauncher } from "../src/lib/release-launcher.js";

const root = resolve(import.meta.dirname, "..");
const json = (file: string) =>
  JSON.parse(readFileSync(join(root, file), "utf8"));

export function stageMarketplace(out: string) {
  const version = json("package.json").version;
  const launcher = packageLauncher(version);
  mkdirSync(out);
  function write(file: string, value: unknown) {
    mkdirSync(dirname(join(out, file)), { recursive: true });
    writeFileSync(join(out, file), JSON.stringify(value, null, 2) + "\n");
  }
  const catalog = json(".claude-plugin/marketplace.json");
  catalog.plugins[0].source = "./claude";
  catalog.plugins[0].version = version;
  write(".claude-plugin/marketplace.json", catalog);
  write(".agents/plugins/marketplace.json", {
    name: "aide",
    interface: { displayName: "AIDE" },
    plugins: [
      {
        name: "aide",
        source: { source: "local", path: "./codex" },
        policy: { installation: "AVAILABLE", authentication: "ON_INSTALL" },
        category: "Developer Tools",
      },
    ],
  });
  for (const host of ["claude", "codex", "antigravity"]) {
    const manifest = "." + host + "-plugin/plugin.json";
    const plugin = json(manifest);
    if (plugin.version !== version)
      throw new Error("Manifest mismatch: " + manifest);
    const copy = (name: string) =>
      cpSync(join(root, name), join(out, host, name), { recursive: true });
    if (host === "codex") {
      if (
        plugin.mcpServers.aide.command !== launcher.mcpCommand ||
        JSON.stringify(plugin.mcpServers.aide.args) !==
          JSON.stringify(launcher.mcpArgs)
      )
        throw new Error("Codex launcher differs from release pin");
      // Private host event schemas must never leak into another plugin's discovery path.
      write(
        "codex/hooks/hooks.json",
        generateHooksJson(launcher.hookPrefix, undefined, 8000),
      );
    } else {
      for (const path of [
        "src/hooks",
        "src/cli",
        "src/lib",
        "src/core",
        "src/opencode",
        "bin/preflight.mjs",
        "bin/hook-dependencies.ts",
        "bin/aide-wrapper.ts",
        "package.json",
        "bun.lock",
      ])
        copy(path);
      for (const dir of readdirSync(join(root, "packages"), {
        withFileTypes: true,
      })) {
        if (dir.isDirectory()) copy(join("packages", dir.name, "package.json"));
      }
      if (host === "antigravity") {
        copy("hooks.json");
        copy("mcp_config.json");
      }
    }
    copy("skills");
    write(join(host, manifest), plugin);
  }
}
if (import.meta.main) {
  if (!process.argv[2]) throw new Error("Supply a new output directory");
  stageMarketplace(resolve(process.argv[2]));
}
