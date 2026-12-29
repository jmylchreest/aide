import { afterEach, beforeEach, expect, it, vi } from "vitest";
import {
  chmodSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  realpathSync,
  rmSync,
  statSync,
  writeFileSync,
} from "node:fs";
import { join } from "node:path";
import { tmpdir } from "node:os";
import {
  packageLauncher,
  resolveRelease,
} from "../src/lib/release-launcher.js";
import { binaryLocation, isBinaryCurrent } from "../src/lib/binary-runtime.js";
import { checkDevOwner, writeSetting } from "../src/cli/dev-settings.js";
import {
  installAntigravity,
  uninstallAntigravity,
} from "../src/cli/antigravity-config.js";

// Registry responses are fixtures. Platform detection, settings and files
// exercise the native implementation on each runner.
const query = vi.hoisted(() => vi.fn());
vi.mock("node:child_process", async (original) => ({
  ...(await original<typeof import("node:child_process")>()),
  execFileSync: query,
}));

let root: string;
beforeEach(() => {
  root = realpathSync(mkdtempSync(join(tmpdir(), "aide native checks ")));
  vi.stubEnv("ANTIGRAVITY_CONFIG_DIR", join(root, "global"));
  query.mockReset();
});
afterEach(() => {
  vi.unstubAllEnvs();
  rmSync(root, { recursive: true, force: true });
});

it("checks each native package before pinning both launchers", () => {
  query.mockReturnValue("1.2.3\n");
  const version = resolveRelease("latest");
  const platform = process.platform === "win32" ? "windows" : process.platform;
  const arch = process.arch === "x64" ? "amd64" : process.arch;
  expect(query.mock.calls.map(([, args]) => args[1])).toEqual([
    "@jmylchreest/aide-plugin@latest",
    `@jmylchreest/aide-binary-${platform}-${arch}@1.2.3`,
  ]);
  const launcher = packageLauncher(version);
  expect(launcher.hookPrefix).toBe(
    "bunx --bun --package @jmylchreest/aide-plugin@1.2.3 aide-plugin hook",
  );
  expect([launcher.mcpCommand, ...launcher.mcpArgs]).toEqual([
    "bunx",
    "--bun",
    "--package",
    "@jmylchreest/aide-plugin@1.2.3",
    "aide-plugin",
    "mcp",
  ]);
  expect(query).toHaveBeenCalledTimes(2);
});

it("rejects invalid requests and mismatched platform packages", () => {
  expect(() => resolveRelease("latest --foo")).toThrow();
  expect(query).not.toHaveBeenCalled();
  query.mockReturnValueOnce("1.2.3").mockReturnValueOnce("1.2.2");
  expect(() => resolveRelease("1.2.3")).toThrow(/platform/);
});

it("isolates native dev binaries on a checkout with spaces", () => {
  const binary = join(
    root,
    "bin",
    process.platform === "win32" ? "aide.exe" : "aide",
  );
  mkdirSync(join(root, "bin"));
  vi.stubEnv("AIDE_DEV_ROOT", root);
  expect(binaryLocation(root).binary).toBeNull();
  writeFileSync(binary, "development fixture");
  expect(binaryLocation(root)).toMatchObject({ dev: true, binary });
  expect(isBinaryCurrent("1.2.3+build.1", "1.2.3")).toBe(true);
  expect(isBinaryCurrent("1.2.4", "1.2.3")).toBe(false);
  expect(isBinaryCurrent("1.2.3-dev.1", "1.2.3")).toBe(false);
});

it("isolates workspace registrations and preserves user settings", () => {
  const user = join(root, "global");
  mkdirSync(user);
  const file = join(user, "hooks.json");
  const original = '{"custom":{"Stop":[{"command":"my-hook"}]}}';
  writeFileSync(file, original);
  installAntigravity("project", { cwd: root });
  expect(existsSync(join(root, ".agents", "mcp_config.json"))).toBe(true);
  expect(uninstallAntigravity("project", root)).toMatchObject({
    mcpRemoved: true,
    hooksRemoved: true,
  });
  expect(readFileSync(file, "utf8")).toBe(original);
  expect(existsSync(join(user, "mcp_config.json"))).toBe(false);
});

it("protects config ownership and preserves POSIX permission bits", () => {
  const other = join(root, "other");
  mkdirSync(other);
  const file = join(root, "settings.json");
  writeSetting(file, "previous");
  if (process.platform !== "win32") {
    expect(statSync(file).mode & 0o777).toBe(0o600);
    chmodSync(file, 0o640);
  }
  expect(() => checkDevOwner("AIDE", root, other)).toThrow(/belongs to/);
  expect(readFileSync(file, "utf8")).toBe("previous");
  checkDevOwner("AIDE", root, root);
  writeSetting(file, "updated");
  expect(readFileSync(file, "utf8")).toBe("updated");
  if (process.platform !== "win32")
    expect(statSync(file).mode & 0o777).toBe(0o640);
});
