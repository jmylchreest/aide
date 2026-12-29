import contextlib
import hashlib
import json
from pathlib import Path
import subprocess
import tarfile
import tempfile
import unittest

from promote_marketplace import promote


class CatalogTests(unittest.TestCase):
    def test_local_promotion(self):
        with tempfile.TemporaryDirectory() as temp, contextlib.chdir(temp):
            def git(*args):
                return subprocess.check_output(["git", *args], text=True).strip()

            # A bare remote keeps this exercise independent of the real checkout.
            git("init", "-q", "--bare", "remote")
            git("init", "-q", "checkout")
            with contextlib.chdir("checkout"):
                git("remote", "add", "origin", str(Path("../remote").resolve()))
                archive = Path("aide-marketplace.tar.gz")

                def stage(version, extra=""):
                    with tarfile.open(archive, "w:gz") as tar:
                        for host in ("claude", "codex", "antigravity"):
                            file = Path(f"marketplace/{host}/.{host}-plugin/plugin.json")
                            file.parent.mkdir(parents=True, exist_ok=True)
                            file.write_text(json.dumps(dict(name="aide", version=version, extra=extra)))
                            tar.add(file)
                    return hashlib.sha256(archive.read_bytes()).hexdigest() + "  " + archive.name

                sums = stage("1.0.0")
                with self.assertRaisesRegex(ValueError, "checksum"):
                    promote(archive, "", "1.0.0")
                promote(archive, sums, "1.0.0")
                ref = "refs/remotes/origin/marketplace"
                first = git("rev-parse", ref)
                promote(archive, sums, "1.0.0")
                self.assertEqual(first, git("rev-parse", ref))
                with self.assertRaisesRegex(ValueError, "change"):
                    promote(archive, stage("1.0.0", "other bytes"), "1.0.0")
                promote(archive, stage("1.0.1"), "1.0.1")
                with self.assertRaisesRegex(ValueError, "downgrade"):
                    promote(archive, stage("1.0.0"), "1.0.0")
                self.assertEqual(git("rev-parse", ref + "^"), first)
                self.assertEqual(git("ls-files"), "")
                self.assertEqual(git("ls-tree", "--name-only", ref).splitlines(),
                                 ["antigravity", "claude", "codex"])
