"""Stage the complete GitHub download set before generating any checksums."""

import argparse
import json
import shutil
import tarfile
from pathlib import Path

TARGETS = (
    "linux-amd64",
    "linux-arm64",
    "darwin-amd64",
    "darwin-arm64",
    "windows-amd64",
    "windows-arm64",
)


def grammar_names():
    # Match the dynamic packs in generate-grammar-matrix.sh without contacting upstreams.
    names = set()
    for path in Path("aide/pkg/grammar/packs").glob("*/pack.json"):
        pack = json.loads(path.read_text())
        if all(pack.get(key) for key in ("c_symbol", "source_repo", "source_tag")):
            if pack["name"] != path.parent.name:
                raise ValueError(f"Grammar name does not match {path}")
            names.add(pack["name"])
    if not names:
        raise ValueError("No dynamic grammar packs found")
    return names


def inventory(version, snapshot, grammars):
    tag = "snapshot" if snapshot else f"v{version}"
    groups = {"npm-package": {f"jmylchreest-aide-plugin-{version}.tgz"}}
    for target in TARGETS:
        suffix = target + (".exe" if target.startswith("windows-") else "")
        groups[f"aide-{target}"] = {f"aide-{suffix}", f"aide-loom-{suffix}"}
        groups[f"aide-web-{target}"] = {f"aide-web-{suffix}"}
        groups[f"grammars-{target}"] = {
            f"aide-grammar-{name}-{tag}-{target}.tar.gz" for name in grammars
        }
        if not snapshot:
            groups[f"npm-aide-binary-{target}"] = {
                f"jmylchreest-aide-binary-{target}-{version}.tgz"
            }
    return groups


def check_pins(manifest, version, path):
    expected = {f"@jmylchreest/aide-binary-{target}": version for target in TARGETS}
    if manifest.get("optionalDependencies") != expected:
        raise ValueError(f"Incorrect platform dependencies in {path}")


def check_manifests(version, root=Path(".")):
    """Check the tagged checkout before packaging rewrites npm versions."""
    files = [
        "package.json",
        ".claude-plugin/plugin.json",
        ".codex-plugin/plugin.json",
        ".antigravity-plugin/plugin.json",
        "packages/opencode-plugin/package.json",
        *(f"packages/aide-binary-{target}/package.json" for target in TARGETS),
    ]
    for path in files:
        manifest = json.loads((root / path).read_text())
        if manifest.get("version") != version:
            raise ValueError(f"Expected {version} in {path}")
        if path == "packages/opencode-plugin/package.json":
            check_pins(manifest, version, path)

    marketplace = root / ".claude-plugin/marketplace.json"
    plugins = json.loads(marketplace.read_text())["plugins"]
    if [p.get("version") for p in plugins if p.get("name") == "aide"] != [version]:
        raise ValueError(f"Expected one aide entry at {version} in {marketplace}")


def check_package(path, version):
    group = path.parent.name
    package = "aide-plugin" if group == "npm-package" else group.removeprefix("npm-")
    with tarfile.open(path, "r:gz") as archive:
        files = {member.name: member for member in archive}

        def require(name, executable=False):
            member = files.get(f"package/{name}")
            if not member or not member.isfile() or not member.size:
                raise ValueError(f"Missing or empty {name} in {path}")
            if executable and not member.mode & 0o111:
                raise ValueError(f"Non-executable {name} in {path}")
            return member

        manifest = json.load(archive.extractfile(require("package.json")))
        if manifest.get("version") != version or manifest.get("name") != f"@jmylchreest/{package}":
            raise ValueError(f"Incorrect package identity in {path}")
        if group != "npm-package":
            windows = package.startswith("aide-binary-windows-")
            require("bin/aide.exe" if windows else "bin/aide", executable=not windows)
            return

        check_pins(manifest, version, path)
        main = manifest.get("main")
        commands = manifest.get("bin", {})
        if not main or not all(commands.get(cmd) for cmd in ("aide-plugin", "aide-wrapper")):
            raise ValueError(f"Missing plugin entry points in {path}")
        require(main.removeprefix("./"))
        for command in commands.values():
            require(command.removeprefix("./"), executable=True)
        require(manifest["exports"]["."]["import"].removeprefix("./"))


def stage(artifacts, output, version, snapshot):
    downloads = []
    groups = inventory(version, snapshot, grammar_names())
    # The npm publisher globs all per-platform artifacts. Reject extras too.
    for folder in artifacts.glob("npm-aide-binary-*"):
        if folder.name not in groups:
            raise ValueError(f"Unexpected platform package: {folder.name}")
    for group, expected in groups.items():
        folder = artifacts / group
        actual = {p.name for p in folder.iterdir()}
        if actual != expected:
            raise ValueError(
                f"{group}: missing {sorted(expected - actual)}, unexpected {sorted(actual - expected)}"
            )
        for name in sorted(expected):
            path = folder / name
            if path.is_symlink() or not path.is_file() or not path.stat().st_size:
                raise ValueError(f"Invalid or empty asset: {path}")
            if name.endswith(".tgz"):
                check_package(path, version)
            # Platform npm packages are published separately with provenance.
            if not group.startswith("npm-aide-binary-"):
                downloads.append(path)

    output.mkdir()
    for path in downloads:
        shutil.copyfile(path, output / path.name)
    print(f"Staged {len(downloads)} downloads for {version}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("version")
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument("--snapshot", action="store_true")
    mode.add_argument("--check-manifests", action="store_true")
    args = parser.parse_args()
    if args.check_manifests:
        check_manifests(args.version)
    else:
        stage(Path("artifacts"), Path("release"), args.version, args.snapshot)
