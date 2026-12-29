"""Run the npm publisher against deterministic release and registry fixtures."""
import hashlib
import io
import json
from pathlib import Path
import tarfile
import tempfile
import unittest
from unittest.mock import patch

import npm_release as npm


class NpmReleaseTests(unittest.TestCase):
    def setUp(self):
        scratch = tempfile.TemporaryDirectory()
        self.addCleanup(scratch.cleanup)
        self.root = Path(scratch.name)
        self.version = json.loads(Path("package.json").read_text())["version"]
        self.checksums = []
        for target in [*npm.TARGETS, None]:
            name = "aide-binary-" + target if target else "aide-plugin"
            folder = self.root / ("npm-" + name if target else "npm-package")
            path = folder / f"jmylchreest-{name}-{self.version}.tgz"
            folder.mkdir()
            manifest = Path("packages", name if target else "opencode-plugin", "package.json")
            if target:
                ext = ".exe" if target.startswith("windows-") else ""
                files = {"bin/aide" + ext: target.encode()}
                asset = "aide-" + target + ext
            else:
                files = {"src/opencode/index.ts": b"plugin", "src/cli/index.ts": b"entry",
                         "bin/aide-wrapper.ts": b"wrapper"}
                asset = path.name
            files["package.json"] = manifest.read_bytes()
            with tarfile.open(path, "w:gz") as tar:
                for file, data in files.items():
                    item = tarfile.TarInfo("package/" + file)
                    item.mode = 0o755
                    item.size = len(data)
                    tar.addfile(item, io.BytesIO(data))
            sha = hashlib.sha256(target.encode() if target else path.read_bytes()).hexdigest()
            self.checksums.append(f"{sha}  {asset}")
        self.paths = self.load()
        self.registry = {name: {"name": name, "versions": {"0.0.1": {}},
                                "dist-tags": {"latest": "0.0.1"}} for name in self.paths}
        self.publish = self.start_patch("subprocess.run")
        self.lookup = self.start_patch("metadata", side_effect=self.registry.__getitem__)
        self.fetch = self.start_patch("urlopen", side_effect=AssertionError("unexpected download"))

    def start_patch(self, name, **kwargs):
        mocked = patch("npm_release." + name, **kwargs)
        self.addCleanup(mocked.stop)
        return mocked.start()

    def load(self):
        return npm.packages(self.root, self.version, "\n".join(self.checksums))

    def available(self, name, path):
        self.registry[name]["versions"][self.version] = {
            "name": name, "version": self.version, "dist": {"integrity": npm.digest(path)}}
        self.registry[name]["dist-tags"]["latest"] = self.version

    def test_each_checksum_matters(self):
        self.assertEqual(len(self.paths), 7)
        for index in range(7):
            with self.subTest(index=index):
                original = self.checksums[index]
                self.checksums[index] = "a" * 64 + original[64:]
                with self.assertRaisesRegex(ValueError, "checksum mismatch"):
                    self.load()
                self.checksums[index] = original

    def test_incomplete_or_newer_registry_fails_before_first_upload(self):
        for latest in ["0.2.0", "9999.0.0", "latest"]:
            with self.subTest(latest=latest):
                data = self.registry[npm.PLUGIN]
                data["dist-tags"]["latest"] = latest
                if latest != "0.2.0":
                    data["versions"][latest] = {}
                with self.assertRaises(ValueError):
                    npm.publish_binaries(self.paths, self.version)
        self.publish.assert_not_called()

    def test_outage_is_not_an_unpublished_package(self):
        self.lookup.side_effect = OSError("offline")
        with self.assertRaises(OSError):
            npm.publish_binaries(self.paths, self.version)
        self.publish.assert_not_called()

    def test_partial_publish_and_idempotent_rerun(self):
        name, path = next(iter(self.paths.items()))
        self.available(name, path)
        npm.publish_binaries(self.paths, self.version)
        self.assertEqual(self.publish.call_count, 5)
        for call in self.publish.call_args_list:
            self.assertNotIn(str(path), call.args[0])
            self.assertNotIn(str(self.paths[npm.PLUGIN]), call.args[0])
        with self.assertRaisesRegex(RuntimeError, "unavailable"):
            npm.verify_binaries(self.paths, self.version, attempts=1)
        for other, artifact in self.paths.items():
            self.available(other, artifact)
        npm.publish_binaries(self.paths, self.version)
        npm.verify_binaries(self.paths, self.version, attempts=1)
        self.assertEqual(self.publish.call_count, 5)

    def test_existing_plugin_must_match_release_tarball(self):
        self.available(npm.PLUGIN, self.paths[npm.PLUGIN])
        self.registry[npm.PLUGIN]["versions"][self.version]["dist"]["integrity"] = "sha512-wrong"
        with self.assertRaisesRegex(ValueError, "integrity mismatch"):
            npm.publish_binaries(self.paths, self.version)
        self.publish.assert_not_called()

    def test_repacked_binary_with_identical_files_is_accepted(self):
        name, path = next(iter(self.paths.items()))
        self.available(name, path)
        # gzip's timestamp does not affect the payload installed by npm.
        data = bytearray(path.read_bytes())
        self.fetch.side_effect = [io.BytesIO(data), io.BytesIO(b"unexpected")]
        data[4] ^= 1
        path.write_bytes(data)
        self.assertTrue(npm.verify_registry(name, self.version, path))
        with self.assertRaisesRegex(ValueError, "integrity mismatch"):
            npm.verify_registry(name, self.version, path)
