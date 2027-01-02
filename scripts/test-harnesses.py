"""Run the five native loaders with a packed AIDE candidate in an offline container."""
import argparse
import json
from pathlib import Path
import shutil
import subprocess
import tempfile
import tarfile
import hashlib


ROOT = Path(__file__).resolve().parents[1]
IMAGE = "localhost/aide-host-tests:local"


def prepare(out, binary, tarball=None):
    def copy(path):
        shutil.copy2(ROOT / path, out / path.name)

    subprocess.run(["bun", "scripts/stage-marketplace.ts", out / "market"], cwd=ROOT, check=True)
    shutil.copytree(ROOT / "scripts/host-tests", out / "host-tests", ignore=shutil.ignore_patterns("__pycache__"))
    copy(Path("scripts/test-plugin-upgrade.py"))
    manifest = json.loads((ROOT / "packages/opencode-plugin/package.json").read_text())
    release = out / "plugin.tgz"
    if tarball:
        shutil.copyfile(tarball, release)
    else:
        with tempfile.TemporaryDirectory() as tmp:
            pkg = Path(tmp)
            for name in ("src", "skills"):
                shutil.copytree(out / "market/claude" / name, pkg / name)
            (pkg / "bin").mkdir()
            shutil.copyfile(ROOT / "bin/aide-wrapper.ts", pkg / "bin/aide-wrapper.ts")
            shutil.copyfile(ROOT / "packages/opencode-plugin/package.json", pkg / "package.json")
            subprocess.run(["bun", "pm", "pack", "--filename", release], cwd=pkg,
                           stdout=subprocess.DEVNULL, check=True)

    shutil.copyfile(binary, out / "aide")
    (out / "aide").chmod(0o755)
    # Minimal source checkout for the real development entry point. Use the
    # same allowlisted runtime source that went into the Claude distribution.
    shutil.copytree(out / "market/claude", out, dirs_exist_ok=True)
    (out / "bin/aide").hardlink_to(out / "aide")
    (out / "scripts").mkdir()
    for path in [".claude-plugin/marketplace.json", ".codex-plugin/plugin.json",
                 ".antigravity-plugin/plugin.json", "hooks.json", "mcp_config.json",
                 "scripts/dev-toggle.ts", "scripts/antigravity-dev-toggle.ts",
                 "scripts/pi-dev-toggle.ts",
                 "scripts/stage-marketplace.ts"]:
        (out / path).parent.mkdir(exist_ok=True, parents=True)
        shutil.copyfile(ROOT / path, out / path)
    shutil.copytree(ROOT / "packages/aide-binary-linux-amd64", out / "binary",
                    ignore=shutil.ignore_patterns("bin", "node_modules"))
    # Resolve only the production dependency graph. Never mount HOME, the checkout
    # or the host's node_modules into a container running third-party tools.
    def dependency(name, parent, dest):
        for base in (parent, *parent.parents):
            src = base / "node_modules" / name
            if (src / "package.json").is_file():
                break
        else:
            raise RuntimeError("Missing dependency " + name + ". Run bun install first.")
        src = src.resolve()
        target = dest / "node_modules" / name
        if target.exists():
            return
        shutil.copytree(src, target, ignore=shutil.ignore_patterns("node_modules", ".git"))
        for child in json.loads((src / "package.json").read_text()).get("dependencies", {}):
            dependency(child, src, target)
    for name in manifest["dependencies"]:
        dependency(name, ROOT, out)
    for path in [out, *out.rglob("*")]:
        path.chmod(0o755 if path.is_dir() or path.stat().st_mode & 0o111 else 0o644)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--engine", choices=["docker", "podman"], default="docker")
    parser.add_argument("--binary", type=Path, default=ROOT / "bin/aide")
    parser.add_argument("--tarball", type=Path, help="Use the actual release npm plugin archive")
    parser.add_argument("--binary-tarball", type=Path, help="Test the release Linux amd64 npm package")
    parser.add_argument("--export", type=Path, help="Save the exact catalog after all five hosts pass")
    parser.add_argument("--reuse-image", action="store_true")
    parser.add_argument("--host", choices=["claude", "codex", "v1", "v2", "antigravity", "all"], default="all")
    args = parser.parse_args()
    if args.export and args.host != "all":
        parser.error("Export requires all five hosts")
    if not args.reuse_image:
        subprocess.run([args.engine, "build", "-t", IMAGE, "-f", "scripts/host-tests/Containerfile",
                        "scripts/host-tests"], cwd=ROOT, check=True)
    with tempfile.TemporaryDirectory(prefix="aide-hosts-") as tmp:
        prepare(Path(tmp), args.binary, args.tarball)
        if args.binary_tarball:
            with tarfile.open(args.binary_tarball) as tgz:
                member = tgz.getmember("package/bin/aide")
                if (not member.isfile() or not member.mode & 0o111 or
                    hashlib.file_digest(tgz.extractfile(member), "sha256").digest() !=
                    hashlib.sha256((Path(tmp) / "aide").read_bytes()).digest()):
                    raise ValueError("Platform npm package differs from release binary")
                if json.load(tgz.extractfile("package/package.json")) != json.loads(
                        (Path(tmp) / "binary/package.json").read_text()):
                    raise ValueError("Wrong platform package metadata")
            copy = Path(tmp) / "binary.tgz"
            shutil.copyfile(args.binary_tarball, copy)
            copy.chmod(0o644)
        subprocess.run([args.engine, "run", "--rm", "--network=none", "--cap-drop=ALL",
                        "--security-opt=no-new-privileges", "-v", tmp + ":/candidate:ro,Z",
                        IMAGE, args.host], check=True, timeout=480)
        if args.export:
            with tarfile.open(args.export, "x:gz") as tgz:
                tgz.add(Path(tmp) / "market", "marketplace")


if __name__ == "__main__":
    main()
