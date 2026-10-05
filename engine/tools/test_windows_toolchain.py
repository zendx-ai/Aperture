"""Exercise the preflight command without Windows tools, builds or receipts."""
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

COMMAND = Path(__file__).with_name("check-windows-toolchain.py")


class WindowsPrerequisiteTests(unittest.TestCase):
    def source(self, root):
        (root / "chrome").mkdir()
        (root / "build").mkdir()
        (root / "chrome/VERSION").write_text("MAJOR=150\nMINOR=0\nBUILD=7871\nPATCH=186\n")
        (root / "build/vs_toolchain.py").write_text(
            "TOOLCHAIN_HASH = 'e66617bc68'\nSDK_VERSION = '10.0.26100.0'\n")

    def run_check(self, source):
        return subprocess.run([sys.executable, str(COMMAND), str(source)],
                              text=True, capture_output=True)

    def test_missing_package_blocks_without_writing_or_claiming_compilation(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            self.source(root)
            before = {path.relative_to(root): path.read_bytes()
                      for path in root.rglob("*") if path.is_file()}
            result = self.run_check(root)
            self.assertEqual(result.returncode, 2)
            self.assertIn("BLOCKED(external)", result.stderr)
            self.assertIn("package_from_installed.py", result.stderr)
            self.assertEqual(result.stdout, "")
            after = {path.relative_to(root): path.read_bytes()
                     for path in root.rglob("*") if path.is_file()}
            self.assertEqual(before, after)

    def test_metadata_alone_cannot_clear_prerequisites(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            self.source(root)
            toolchain = root / "e66617bc68"
            toolchain.mkdir()
            (toolchain / "VS_VERSION").write_text("2026\n")
            (root / "build/win_toolchain.json").write_text(json.dumps({
                "version": "2026", "path": str(toolchain), "win_sdk": str(root / "sdk")}))
            result = self.run_check(root)
            self.assertEqual(result.returncode, 2)
            self.assertIn("missing or empty: VC", result.stderr)
            self.assertEqual(result.stdout, "")

    def test_source_pin_drift_cannot_reuse_reviewed_prerequisites(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            self.source(root)
            (root / "build/vs_toolchain.py").write_text(
                "TOOLCHAIN_HASH = '1111111111'\nSDK_VERSION = '10.0.26100.0'\n")
            result = self.run_check(root)
            self.assertEqual(result.returncode, 2)
            self.assertIn("TOOLCHAIN_HASH differs", result.stderr)
            self.assertEqual(result.stdout, "")


if __name__ == "__main__":
    unittest.main()
