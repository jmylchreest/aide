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

    def package(self, path, version, wrong_pin=False, *, omit=None, empty=None, mode=0o755):
        package = path.name.removesuffix(f"-{version}.tgz").removeprefix("jmylchreest-")
        manifest = {"name": f"@jmylchreest/{package}", "version": version}
        if package == "aide-plugin":
            manifest["main"] = "./src/opencode/index.ts"
            manifest["exports"] = {".": {"import": manifest["main"]}}
            manifest["bin"] = {
                "aide-plugin": "./src/cli/index.ts",
                "aide-wrapper": "./bin/aide-wrapper.ts",
            }
            payload = ["src/opencode/index.ts", "src/cli/index.ts", "bin/aide-wrapper.ts"]
            manifest["optionalDependencies"] = {
                f"@jmylchreest/aide-binary-{target}": version for target in assets.TARGETS
            }
            if wrong_pin:
                manifest["optionalDependencies"]["@jmylchreest/aide-binary-linux-amd64"] = "latest"
        else:
            payload = ["bin/aide.exe" if "windows" in package else "bin/aide"]
        with tarfile.open(path, "w:gz") as archive:
            files = {"package.json": json.dumps(manifest).encode()}
            files.update({name: b"fixture" for name in payload if name != omit})
            for name, data in files.items():
                member = tarfile.TarInfo("package/" + name)
                member.mode = mode
                member.size = 0 if name == empty else len(data)
                archive.addfile(member, io.BytesIO(data))

    def test_required_payload(self):
        for group, name in [
            ("npm-package", "src/opencode/index.ts"),
            ("npm-package", "src/cli/index.ts"),
            ("npm-package", "bin/aide-wrapper.ts"),
            ("npm-aide-binary-linux-amd64", "bin/aide"),
            ("npm-aide-binary-windows-arm64", "bin/aide.exe"),
        ]:
            package = "aide-plugin" if group == "npm-package" else group[4:]
            folder = self.root / group
            folder.mkdir(exist_ok=True)
            path = folder / f"jmylchreest-{package}-1.2.3.tgz"
            for error in ("omit", "empty"):
                with self.subTest(group=group, name=name, error=error):
                    self.package(path, "1.2.3", **{error: name})
                    with self.assertRaisesRegex(ValueError, "Missing or empty"):
                        assets.check_package(path, "1.2.3")

    def test_non_executable_unix_binary(self):
        folder = self.root / "npm-aide-binary-darwin-arm64"
        folder.mkdir()
        path = folder / "jmylchreest-aide-binary-darwin-arm64-1.2.3.tgz"
        self.package(path, "1.2.3", mode=0o644)
        with self.assertRaisesRegex(ValueError, "Non-executable"):
            assets.check_package(path, "1.2.3")

    def test_stable_version_matches_every_manifest(self):
        # Use the real manifest shapes, including the nested marketplace entry.
        version = json.loads(Path("package.json").read_text())["version"]
        assets.check_manifests(version)
        with self.assertRaisesRegex(ValueError, "Expected"):
            assets.check_manifests("1" + version)
        paths = [
            Path("package.json"),
            Path(".claude-plugin/plugin.json"),
            Path(".claude-plugin/marketplace.json"),
            Path(".codex-plugin/plugin.json"),
            Path(".antigravity-plugin/plugin.json"),
            Path("packages/opencode-plugin/package.json"),
            *Path("packages").glob("aide-binary-*/package.json"),
        ]
        for path in paths:
            copy = self.root / path
            copy.parent.mkdir(parents=True, exist_ok=True)
            copy.write_bytes(path.read_bytes())
        for path in paths:
            with self.subTest(path=path):
                copy = self.root / path
                data = json.loads(copy.read_text())
                entry = data
                if path.name == "marketplace.json":
                    entry = next(p for p in data["plugins"] if p["name"] == "aide")
                entry["version"] = "stale"
                copy.write_text(json.dumps(data))
                with self.assertRaisesRegex(ValueError, "Expected"):
                    assets.check_manifests(version, self.root)
                copy.write_bytes(path.read_bytes())
        plugin = self.root / "packages/opencode-plugin/package.json"
        data = json.loads(plugin.read_text())
        data["optionalDependencies"]["@jmylchreest/aide-binary-linux-amd64"] = "stale"
        plugin.write_text(json.dumps(data))
        with self.assertRaisesRegex(ValueError, "platform dependencies"):
            assets.check_manifests(version, self.root)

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
