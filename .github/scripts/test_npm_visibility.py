"""Exercise the release workflow with a local registry double and no network."""
import os
from pathlib import Path
import subprocess
import tempfile
import textwrap
import unittest


WORKFLOW = Path(__file__).resolve().parents[1] / "workflows/release.yml"
PACKAGE = "@jmylchreest/aide-plugin"


class NpmVisibilityTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        self.root = Path(directory.name)
        self.calls = self.root / "calls"
        self.calls.touch()
        tarball = self.root / "artifacts/npm-package/jmylchreest-aide-plugin-0.4.0.tgz"
        tarball.parent.mkdir(parents=True)
        tarball.touch()
        self.stub("tar", 'echo \'{"version":"0.4.0"}\'')
        self.stub("sleep", "exit 0")
        self.stub("npm", """
echo "$*" >> calls
case "$1:$3" in
  publish:*) exit "$PUBLISH_EXIT" ;;
  view:versions) echo "$VERSIONS" ;;
  view:version)
    if [ "$SPLIT" = 1 ] && [ -f first ]; then exit 1; fi
    [ -n "$EXACT" ] || exit 1
    echo "$EXACT" ;;
  view:dist-tags.latest)
    if [ "$SPLIT" = 1 ] && [ ! -f first ]; then touch first; exit 1; fi
    echo "$LATEST" ;;
  *) exit 2 ;;
esac
[ "$LOOKUP_EXIT" = 0 ] || exit "$LOOKUP_EXIT"
""")

    def stub(self, name, body):
        path = self.root / name
        path.write_text("#!/bin/bash\n" + body)
        path.chmod(0o700)

    def step(self, name, **values):
        block = WORKFLOW.read_text().split("      - name: " + name + "\n", 1)[1]
        lines = block.split("        run: |\n", 1)[1].splitlines()
        end = next((i for i, line in enumerate(lines) if line and not line.startswith("          ")), len(lines))
        script = "\n".join(lines[:end])
        env = dict(os.environ, PATH=f"{self.root}:{os.environ['PATH']}",
                   RELEASE_VERSION="0.4.0", VERSIONS='["0.3.0"]', EXACT="",
                   LATEST="0.3.0", PUBLISH_EXIT="0", LOOKUP_EXIT="0", SPLIT="0")
        env.update(values)
        return subprocess.run(["bash", "-c", textwrap.dedent(script)], cwd=self.root,
                              env=env, capture_output=True, text=True, timeout=10)

    def publish(self, **values):
        return self.step("Publish main package with provenance", **values)

    def verify(self, **values):
        return self.step("Verify main package and latest channel", **values)

    def test_accepted_upload_becomes_visible_after_timeout(self):
        self.assertEqual(self.publish().returncode, 0)
        self.assertEqual(self.calls.read_text().count("publish "), 1)
        delayed = self.verify()
        self.assertEqual(self.calls.read_text().count("view " + PACKAGE + "@0.4.0 version"), 40)
        self.assertEqual(delayed.returncode, 1)
        self.assertIn("GitHub release v0.4.0 is public", delayed.stdout)
        self.assertIn("version=unavailable", delayed.stdout)
        self.assertIn("latest=0.3.0", delayed.stdout)
        self.assertIn("processing", delayed.stdout)
        self.assertIn("npm view " + PACKAGE + "@0.4.0", delayed.stdout)
        self.assertEqual(self.publish(VERSIONS='["0.3.0","0.4.0"]', EXACT="0.4.0").returncode, 0)
        self.assertEqual(self.verify(EXACT="0.4.0", LATEST="0.4.0").returncode, 0)
        self.assertEqual(self.calls.read_text().count("publish "), 1)

    def test_stale_channel_fails_even_when_version_is_visible(self):
        result = self.verify(EXACT="0.4.0")
        self.assertEqual(result.returncode, 1)
        self.assertIn("version=0.4.0", result.stdout)
        self.assertIn("latest=0.3.0", result.stdout)

    def test_separate_successful_reads_do_not_prove_simultaneous_visibility(self):
        result = self.verify(EXACT="0.4.0", LATEST="0.4.0", SPLIT="1")
        self.assertEqual(result.returncode, 1)
        self.assertIn("version=0.4.0", result.stdout)
        self.assertIn("latest=0.4.0", result.stdout)

    def test_failed_lookup_cannot_trigger_publish(self):
        self.assertNotEqual(self.publish(LOOKUP_EXIT="1").returncode, 0)
        self.assertNotIn("publish ", self.calls.read_text())

    def test_invalid_version_list_cannot_trigger_publish(self):
        for versions in ("", "[]", "null", "invalid"):
            with self.subTest(versions=versions):
                self.assertNotEqual(self.publish(VERSIONS=versions).returncode, 0)
        self.assertNotIn("publish ", self.calls.read_text())

    def test_publish_failure_is_distinct(self):
        result = self.publish(PUBLISH_EXIT="1")
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Publishing aide-plugin failed", result.stdout)
        self.assertNotIn("processing", result.stdout)
