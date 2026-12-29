#!/usr/bin/env python3
"""Prepare or verify AIDE's private Go workspace for the tested Indicis RC7 archive."""

import argparse
import hashlib
import io
import json
import os
from pathlib import Path
import tarfile
import tempfile

ROOT = Path(__file__).resolve().parents[2]
CACHE = ROOT / ".aide" / "cache" / "indicis-0.3.0-rc.7"
ARCHIVE_SHA256 = "a20fe43ab024b2fb3ab32c59cda9e2338fc29cfb56e0f4c0cdca5947c51308a3"
SUMS_SHA256 = "0f81fcb8145b0fb2015a58189720e6e28b60f0c08b1434ee1d589058ec5ba1d4"
REVISION = "5d3881b215349700fdfdc881f4ee072d40a4ae80"


def verify(tree: Path) -> bytes:
    # Anchor the file list independently of the cache, even on offline reuse.
    sums = tree / "SHA256SUMS"
    if sums.is_symlink() or not sums.is_file():
        raise ValueError("missing or unsafe SHA256SUMS")
    data = sums.read_bytes()
    if hashlib.sha256(data).hexdigest() != SUMS_SHA256:
        raise ValueError("RC7 checksum list mismatch")
    expected = {}
    for line in data.decode().splitlines():
        digest, name = line.split("  ./", 1)
        expected[name] = digest

    for path in tree.rglob("*"):
        name = path.relative_to(tree).as_posix()
        if path.is_symlink():
            raise ValueError(f"unexpected symlink: {name}")
        if path.is_dir():
            continue
        if not path.is_file():
            raise ValueError(f"unexpected file type: {name}")
        # Go maintains the sum file. Check the generated workspace separately.
        if name in {"SHA256SUMS", "aide.work", "aide.work.sum"}:
            continue
        if name not in expected:
            raise ValueError(f"unexpected candidate file: {name}")
        with path.open("rb") as src:
            if hashlib.file_digest(src, "sha256").hexdigest() != expected.pop(name):
                raise ValueError(f"RC7 checksum mismatch: {name}")
    if expected:
        raise ValueError(f"missing candidate file: {next(iter(expected))}")

    manifest = json.loads((tree / "native-release.json").read_bytes())
    if manifest["engineRevision"] != REVISION or (tree / "REVISION").read_text().strip() != REVISION:
        raise ValueError("RC7 SDK or engine revision mismatch")

    # The packaged SDK's go.mod still names RC6. Keep its bundled minimal
    # replacements and include both application modules via relative paths.
    version = (ROOT / "go.work").read_text().splitlines()[0]
    parts = [version, "use ./go", "use (\n\t../../../aide\n\t../../../aide-web\n\t./embed/go\n)"]
    parts.extend(line for line in (tree / "go.work").read_text().splitlines()
                 if line.startswith("replace "))
    return ("\n\n".join(parts) + "\n").encode()


def prepare(archive: Path | None) -> Path:
    data = None
    if archive is not None:
        data = archive.read_bytes()
        if hashlib.sha256(data).hexdigest() != ARCHIVE_SHA256:
            raise ValueError("expected the tested Indicis RC7 archive (SHA-256 mismatch)")

    work = CACHE / "aide.work"
    if CACHE.is_symlink():
        raise ValueError(f"refusing symlinked cache: {CACHE}")
    if CACHE.exists():
        if verify(CACHE) != work.read_bytes():
            raise ValueError(f"unexpected workspace contents: {work}")
        return work
    if data is None:
        raise ValueError("supply the RC7 archive for the first run")

    # Publish a complete tree by renaming within the same filesystem.
    CACHE.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=CACHE.parent) as stage:
        with tarfile.open(fileobj=io.BytesIO(data), mode="r:gz") as bundle:
            bundle.extractall(stage, filter="data")
        tree = Path(stage) / CACHE.name
        (tree / work.name).write_bytes(verify(tree))
        tree.rename(CACHE)
    return work


if __name__ == "__main__":
    os.umask(0o077)
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("archive", type=Path, nargs="?", help="local candidate .tar.gz (first run)")
    try:
        print(prepare(parser.parse_args().archive))
    except (OSError, ValueError, tarfile.TarError) as exc:
        parser.exit(1, f"indicis: {exc}\n")
