"""Guard publication and recovery of the seven stable npm artifacts."""

import argparse
import base64
import hashlib
import json
from pathlib import Path
import re
import subprocess
import tarfile
import tempfile
import time
from urllib.parse import quote
from urllib.request import Request, urlopen

from release_assets import TARGETS, check_package

PLUGIN = "@jmylchreest/aide-plugin"
REGISTRY = "https://registry.npmjs.org"


def stable(version):
    if not isinstance(version, str) or not re.fullmatch(r"(0|[1-9]\d*)(\.(0|[1-9]\d*)){2}", version):
        raise ValueError(f"Expected a stable release, received {version!r}")
    return tuple(map(int, version.split(".")))


def digest(path):
    with path.open("rb") as stream:
        return "sha512-" + base64.b64encode(hashlib.file_digest(stream, "sha512").digest()).decode()


def platform_payload(path):
    # A recovery can repack the same binary with a different gzip header or
    # manifest whitespace. Compare all installed files, including executable bits.
    with tarfile.open(path, "r:gz") as archive:
        binary = "package/bin/aide.exe" if "-windows-" in path.name else "package/bin/aide"
        entries = [m for m in archive if not m.isdir()]
        if sorted(m.name for m in entries) != [binary, "package/package.json"] or not all(
                m.isfile() for m in entries):
            raise ValueError(f"Unexpected platform payload in {path}")
        manifest = json.load(archive.extractfile("package/package.json"))
        with archive.extractfile(binary) as stream:
            return manifest, archive.getmember(binary).mode & 0o111, hashlib.file_digest(stream, "sha256").hexdigest()


def packages(root, version, checksums):
    stable(version)
    expected = {}
    for line in checksums.splitlines():
        sha, file = line.split(maxsplit=1)
        name = file.removeprefix("*")
        if name in expected or not re.fullmatch(r"[0-9a-f]{64}", sha):
            raise ValueError(f"Invalid release checksum for {name}")
        expected[name] = sha
    paths = {}
    for target in [*TARGETS, None]:
        package = "aide-plugin" if target is None else "aide-binary-" + target
        folder = root / ("npm-package" if target is None else "npm-" + package)
        path = folder / f"jmylchreest-{package}-{version}.tgz"
        if folder.is_symlink() or path.is_symlink() or list(folder.glob("*.tgz")) != [path]:
            raise ValueError(f"Expected only {path}")
        check_package(path, version)
        if target is None:
            asset = path.name
            with path.open("rb") as stream:
                sha = hashlib.file_digest(stream, "sha256").hexdigest()
        else:
            asset = f"aide-{target}" + (".exe" if target.startswith("windows-") else "")
            manifest, _, sha = platform_payload(path)
            os_name, arch = target.split("-")
            if manifest.get("os") != [{"windows": "win32"}.get(os_name, os_name)] or (
                    manifest.get("cpu") != [{"amd64": "x64"}.get(arch, arch)]):
                raise ValueError(f"Incorrect platform selectors in {path}")
        if expected.get(asset) != sha:
            raise ValueError(f"GitHub release checksum mismatch for {asset}")
        paths["@jmylchreest/" + package] = path
    return paths


def metadata(name):
    # All packages are established public packages. Demand a complete registry
    # response. A failed lookup, including a 404, cannot authorise publication.
    url = f"{REGISTRY}/{quote(name, safe='@')}"
    with urlopen(Request(url, headers={"Cache-Control": "no-cache"}), timeout=15) as response:
        return json.load(response)


def verify_registry(name, version, path):
    package = metadata(name)
    versions = package.get("versions")
    latest = package.get("dist-tags", {}).get("latest")
    if package.get("name") != name or not isinstance(versions, dict) or latest not in versions:
        raise ValueError(f"Incomplete registry metadata for {name}")
    if stable(latest) > stable(version):
        raise ValueError(f"Refusing to move {name} latest backwards from {latest} to {version}")
    if version not in versions:
        return False
    published = versions[version]
    if published["name"] != name or published["version"] != version:
        raise ValueError(f"Unexpected npm identity for {name}@{version}")
    integrity = published["dist"]["integrity"]
    if digest(path) != integrity:
        if name == PLUGIN:
            raise ValueError(f"Published plugin integrity mismatch for {version}")
        # All scoped package names here are constructed from TARGETS. Never use
        # an arbitrary tarball URL supplied by registry metadata.
        url = f"{REGISTRY}/{name}/-/{name.split('/')[1]}-{version}.tgz"
        with tempfile.TemporaryDirectory() as tmp:
            downloaded = Path(tmp) / path.name
            with urlopen(url, timeout=60) as stream, downloaded.open("wb") as out:
                for chunk in iter(lambda: stream.read(1024 * 1024), b""):
                    out.write(chunk)
            if digest(downloaded) != integrity or platform_payload(downloaded) != platform_payload(path):
                raise ValueError(f"Published binary integrity mismatch for {name}@{version}")
    return True


def publish_binaries(paths, version):
    # Check the entire set before the first mutation. Repeat each check next
    # to the write so a rerun can resume a partially completed publication.
    for name, path in paths.items():
        verify_registry(name, version, path)
    for name, path in paths.items():
        if name == PLUGIN or verify_registry(name, version, path):
            continue
        print(f"Publishing {name}@{version}", flush=True)
        subprocess.run(["npm", "publish", str(path), "--provenance", "--access", "public",
                        "--ignore-scripts", "--tag", "latest"], check=True)


def verify_binaries(paths, version, attempts=40):
    pending = {name: path for name, path in paths.items() if name != PLUGIN}
    for attempt in range(attempts):
        pending = {name: path for name, path in pending.items()
                   if not verify_registry(name, version, path)}
        if not pending:
            return
        print(f"Waiting for {', '.join(pending)}", flush=True)
        if attempt + 1 < attempts:
            time.sleep(15)
    raise RuntimeError("Platform packages unavailable. Retry once the registry is consistent.")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("version")
    parser.add_argument("--verify-only", action="store_true")
    args = parser.parse_args()
    paths = packages(Path("artifacts"), args.version, Path("checksums.txt").read_text())
    if not args.verify_only:
        publish_binaries(paths, args.version)
    verify_binaries(paths, args.version)
    visible = verify_registry(PLUGIN, args.version, paths[PLUGIN])
    if args.verify_only and not visible:
        raise RuntimeError("The published plugin is unavailable. Retry when the registry is consistent.")
