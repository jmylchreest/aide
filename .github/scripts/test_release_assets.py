import io
import json
import tarfile
import tempfile
import unittest
from pathlib import Path

import release_assets as assets


class ReleaseAssetsTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.output = self.root / "release"

    def package(self, path, version, wrong_pin=False):
        package = path.name.removesuffix(f"-{version}.tgz").removeprefix("jmylchreest-")
        manifest = {"name": f"@jmylchreest/{package}", "version": version}
        if package == "aide-plugin":
            manifest["optionalDependencies"] = {
                f"@jmylchreest/aide-binary-{target}": version for target in assets.TARGETS
            }
            if wrong_pin:
                manifest["optionalDependencies"]["@jmylchreest/aide-binary-linux-amd64"] = "latest"
        data = json.dumps(manifest).encode()
        member = tarfile.TarInfo("package/package.json")
        member.size = len(data)
        with tarfile.open(path, "w:gz") as archive:
            archive.addfile(member, io.BytesIO(data))

    def prepare(self, version="1.2.3", snapshot=False):
        groups = assets.inventory(version, snapshot, assets.grammar_names())
        for folder, names in groups.items():
            directory = self.root / folder
            directory.mkdir()
            for name in names:
                if name.endswith(".tgz"):
                    self.package(directory / name, version)
                else:
                    (directory / name).write_bytes(b"fixture")

    def test_stable_downloads(self):
        self.prepare()
        assets.stage(self.root, self.output, "1.2.3", False)
        names = {file.name for file in self.output.iterdir()}
        self.assertEqual(len(names), 6 * (3 + len(assets.grammar_names())) + 1)
        self.assertIn("aide-web-windows-arm64.exe", names)
        self.assertIn("aide-loom-darwin-amd64", names)
        self.assertIn("aide-grammar-bash-v1.2.3-linux-amd64.tar.gz", names)
        self.assertEqual(
            [n for n in names if n.endswith(".tgz")], ["jmylchreest-aide-plugin-1.2.3.tgz"]
        )

    def test_snapshot(self):
        version = "1.2.4-dev.3+abc1234"
        self.prepare(version, True)
        assets.stage(self.root, self.output, version, True)
        self.assertTrue((self.output / "aide-grammar-bash-snapshot-linux-amd64.tar.gz").is_file())

    def test_incomplete_inventory_never_stages(self):
        self.prepare()
        for pattern in (
            "aide-linux-amd64/aide-linux-amd64",
            "aide-darwin-arm64/aide-loom-*",
            "aide-web-windows-amd64/*",
            "grammars-darwin-amd64/*",
            "npm-package/*.tgz",
            "npm-aide-binary-linux-arm64/*.tgz",
        ):
            with self.subTest(pattern=pattern):
                file = next(self.root.glob(pattern))
                original = file.read_bytes()
                file.unlink()
                with self.assertRaisesRegex(ValueError, "missing"):
                    assets.stage(self.root, self.output, "1.2.3", False)
                self.assertFalse(self.output.exists())
                file.write_bytes(original)

    def test_empty_and_extra_files(self):
        self.prepare()
        extra = self.root / "aide-linux-amd64/unexpected"
        extra.touch()
        with self.assertRaisesRegex(ValueError, "unexpected"):
            assets.stage(self.root, self.output, "1.2.3", False)
        extra.unlink()
        (self.root / "aide-linux-amd64/aide-linux-amd64").write_bytes(b"")
        with self.assertRaisesRegex(ValueError, "empty"):
            assets.stage(self.root, self.output, "1.2.3", False)

    def test_unknown_platform_package(self):
        self.prepare()
        (self.root / "npm-aide-binary-unknown").mkdir()
        with self.assertRaisesRegex(ValueError, "Unexpected platform package"):
            assets.stage(self.root, self.output, "1.2.3", False)

    def test_incorrect_dependency(self):
        self.prepare()
        self.package(next(self.root.glob("npm-package/*.tgz")), "1.2.3", wrong_pin=True)
        with self.assertRaisesRegex(ValueError, "platform dependencies"):
            assets.stage(self.root, self.output, "1.2.3", False)
