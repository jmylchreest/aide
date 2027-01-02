"""Publish only a checksum-verified, previously exercised catalog to its own Git ref."""

import argparse
import hashlib
import json
import os
from pathlib import Path
import subprocess
import tarfile
import tempfile

from npm_release import stable

REF = "refs/heads/marketplace"


def unpack(archive, checksums, target, version):
    stable(version)
    digests = [line.split()[0] for line in checksums.splitlines()
               if len(line.split()) == 2 and line.split()[1] == archive.name]
    if digests != [hashlib.sha256(archive.read_bytes()).hexdigest()]:
        raise ValueError("Missing or mismatched marketplace checksum")
    with tarfile.open(archive) as tgz:
        for item in tgz:
            parts = Path(item.name).parts
            if (not parts or parts[0] != "marketplace" or ".." in parts or ".git" in parts or
                    (len(parts) > 1 and parts[1] not in {
                        ".agents", ".claude-plugin", "claude", "codex", "antigravity"}) or
                    not (item.isfile() or item.isdir())):
                raise ValueError("Unexpected catalog member " + item.name)
        tgz.extractall(target, filter="data")
    market = target / "marketplace"
    for host in ("claude", "codex", "antigravity"):
        plugin = json.loads((market / host / f".{host}-plugin/plugin.json").read_text())
        if plugin["name"] != "aide" or plugin["version"] != version:
            raise ValueError("Marketplace release mismatch for " + host)
    return market


def promote(archive, checksums, version):
    with tempfile.TemporaryDirectory() as temp:
        directory = Path(temp)
        catalog = unpack(archive, checksums, directory, version)
        env = dict(os.environ, GIT_INDEX_FILE=str(directory / "index"),
                   GIT_AUTHOR_NAME="github-actions[bot]", GIT_AUTHOR_EMAIL="41898282+github-actions[bot]@users.noreply.github.com")
        env.update(GIT_COMMITTER_NAME=env["GIT_AUTHOR_NAME"], GIT_COMMITTER_EMAIL=env["GIT_AUTHOR_EMAIL"])

        def git(*args):
            return subprocess.check_output(["git", *args], text=True, env=env).strip()

        parent = []
        old = git("ls-remote", "--refs", "origin", REF)
        if old:
            sha = old.split()[0]
            git("fetch", "--no-tags", "origin", REF)
            previous = json.loads(git("show", sha + ":codex/.codex-plugin/plugin.json"))["version"]
            if stable(previous) > stable(version):
                raise ValueError("Refusing to downgrade the marketplace from " + previous)
            parent = ["-p", sha]
        git("read-tree", "--empty")
        git("--work-tree=" + str(catalog), "add", "-f", "--all", ".")
        tree = git("write-tree")
        if old and previous == version:
            if tree != git("rev-parse", sha + "^{tree}"):
                raise ValueError("Refusing to change an existing marketplace version")
            print("Already promoted", version)
            return
        commit = git("commit-tree", tree, *parent, "-m", "Publish AIDE " + version)
        # No force. Concurrent changes to the branch must win over stale runs.
        git("push", "origin", commit + ":" + REF)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("version")
    args = parser.parse_args()
    promote(Path("aide-marketplace.tar.gz"), Path("checksums.txt").read_text(), args.version)
