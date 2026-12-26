"""Pin the schema-v1 export bytes without accessing a private Chromium build."""
import contextlib
import ctypes
import datetime
import importlib.util
import io
import json
import os
from pathlib import Path
import shutil
import sys
import tempfile
import unittest
from types import SimpleNamespace
from unittest.mock import patch

import test_export_macos_arm64 as arm64_tests
import export_common

EXPORTER = Path(__file__).with_name('export-macos.py')
TESTDATA = Path(__file__).with_name('testdata')
spec = importlib.util.spec_from_file_location('intel_exporter', EXPORTER)
exporter = importlib.util.module_from_spec(spec)
spec.loader.exec_module(exporter)


class FrozenDatetime(datetime.datetime):
    @classmethod
    def now(cls, tz=None):
        return cls(2026, 10, 4, 12, 0, 0, tzinfo=datetime.timezone.utc)


@contextlib.contextmanager
def fixture_umask():
    previous = os.umask(0o022)
    try:
        yield
    finally:
        os.umask(previous)


def export_fixture(engine, private, output, module=exporter, override=None, *, real_publication=False, release_build=False):
    def run(command, **kwargs):
        if override is not None:
            result = override(command)
            if result is not None:
                return result
        if command[0] == '/usr/bin/git':
            return 'pinned\n' if 'rev-parse' in command else ''
        if command[0] == '/usr/bin/patch':
            return 'dry-run fixture\n'
        if command[0] == '/usr/bin/lipo':
            return 'x86_64\n'
        if '-n' in command:
            return 'ninja: Entering directory fixture\nninja: no work to do.\n'
        if command[0] == '/usr/bin/codesign':
            return 'Signature=adhoc\nIdentifier=org.chromium.Chromium\n' if '--display' in command else ''
        return 'fixture toolchain version\n'

    publication = contextlib.nullcontext() if real_publication else patch.object(
        export_common, 'publish_exclusive', side_effect=lambda stage, destination: stage.rename(destination))
    with publication, \
         patch.object(module, '__file__', str(engine / 'tools/export-macos.py')), \
         patch.object(sys, 'argv', ['export', str(private), str(output)] + (['--release-build'] if release_build else [])), \
         patch.object(sys, 'platform', 'darwin'), \
         patch.object(sys, 'version', '3.14.6 (fixture)'), \
         patch.object(module.datetime, 'datetime', FrozenDatetime), \
         patch.object(export_common, 'run', side_effect=run), \
         patch.object(module, 'run', side_effect=run), \
         contextlib.redirect_stdout(io.StringIO()):
        module.main()


class IntelExporterTests(unittest.TestCase):
    def test_release_build_requires_its_own_output_and_recipe(self):
        with tempfile.TemporaryDirectory() as directory, fixture_umask():
            root = Path(directory)
            engine, private, _ = arm64_tests.ExporterTests().fixture(root, 'darwin-amd64')
            regular = private / 'src/out/Default'
            release = private / 'src/out/ReleaseIntel'
            suffix = b'dcheck_always_on = false\n'
            (engine / 'release.macos-x64.gn').write_bytes(suffix)
            shutil.copytree(regular, release, symlinks=True)
            output = root / 'export'
            with self.assertRaisesRegex(RuntimeError, 'GN arguments differ'):
                export_fixture(engine, private, output, release_build=True)
            self.assertFalse(output.exists())
            base = (regular / 'args.gn').read_bytes()
            expected = base + b'\n' + suffix
            (release / 'args.gn').write_bytes(expected)
            export_fixture(engine, private, output, release_build=True)
            recipe_file = output / 'build-recipe.json'
            recipe = json.loads(recipe_file.read_text())
            receipt = json.loads((output / 'build-receipt.json').read_text())
            self.assertEqual(receipt['schemaVersion'], 2)
            self.assertEqual(receipt['platform'], 'darwin-amd64')
            self.assertEqual(receipt['recipeSha256'], export_common.digest(recipe_file))
            self.assertEqual(recipe['configuration']['gnArgs'].encode(), expected)
            self.assertNotIn('effectiveTargetStd', recipe)
            self.assertEqual((regular / 'args.gn').read_bytes(), base)
            self.assertEqual([entry['architectures'] for entry in
                              receipt['buildVerification']['machOArchitectures']], [['x86_64']] * 2)

    def test_export_matches_schema_v1_golden_bytes(self):
        with tempfile.TemporaryDirectory() as directory, fixture_umask(), \
             patch.object(ctypes, 'CDLL', side_effect=AssertionError('Golden fixture must run without macOS')):
            root = Path(directory)
            engine, private, original = arm64_tests.ExporterTests().fixture(root, 'darwin-amd64')
            output = root / 'export'
            export_fixture(engine, private, output)
            for name in ('build-receipt.json', 'bundle-manifest.json'):
                self.assertEqual((output / name).read_bytes(), (TESTDATA / 'macos-v1' / name).read_bytes(), name)
            notice = 'Contents/Resources/ApertureThirdPartyNotices.txt'
            self.assertEqual((output / 'Chromium.app' / notice).read_bytes(),
                             (TESTDATA / 'macos-v1/ApertureThirdPartyNotices.txt').read_bytes())
            self.assertFalse((original / notice).exists())

    @unittest.skipUnless(sys.platform == 'darwin', 'macOS exclusive rename primitive')
    def test_destination_created_at_publication_is_preserved(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            engine, private, _ = arm64_tests.ExporterTests().fixture(root, 'darwin-amd64')
            output = root / 'export'
            original_rename = Path.rename
            library = ctypes.CDLL('/usr/lib/libSystem.B.dylib', use_errno=True)

            def racing_rename(stage, destination):
                destination.mkdir()
                return original_rename(stage, destination)

            class RacingExclusiveRename:
                def __call__(self, source, destination, flags):
                    Path(os.fsdecode(destination)).mkdir()
                    return library.renamex_np(source, destination, flags)

            with patch.object(Path, 'rename', autospec=True, side_effect=racing_rename), \
                 patch.object(ctypes, 'CDLL', return_value=SimpleNamespace(renamex_np=RacingExclusiveRename())):
                with self.assertRaises(OSError):
                    export_fixture(engine, private, output, real_publication=True)
            self.assertTrue(output.is_dir())
            self.assertEqual(list(output.iterdir()), [])
            self.assertEqual(list(root.glob('.export-*')), [])

    def test_every_asset_requires_a_supported_digest_before_packaging(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            engine, private, _ = arm64_tests.ExporterTests().fixture(root, 'darwin-amd64')
            inputs_path = engine / 'inputs.macos-x64.json'
            inputs = json.loads(inputs_path.read_text())
            inputs['assets']['asset'].pop('sha256')
            inputs['assets']['asset']['md5'] = 'unsupported'
            inputs_path.write_text(json.dumps(inputs))
            output = root / 'export'
            with self.assertRaisesRegex(RuntimeError, 'must have a pinned digest'):
                export_fixture(engine, private, output)
            self.assertFalse(output.exists())

    def test_resolved_destination_must_be_outside_build_root(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            engine, private, _ = arm64_tests.ExporterTests().fixture(root, 'darwin-amd64')
            (root / 'alias').symlink_to(private, target_is_directory=True)
            for output in (private / 'export', root / 'alias/export'):
                with self.subTest(output=output):
                    with self.assertRaisesRegex(RuntimeError, 'outside the private build root'):
                        export_fixture(engine, private, output)
                    self.assertFalse(output.exists())

    def test_ninja_no_work_must_be_the_last_line(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            engine, private, _ = arm64_tests.ExporterTests().fixture(root, 'darwin-amd64')
            with self.assertRaisesRegex(RuntimeError, 'pending build work'):
                export_fixture(engine, private, root / 'export', override=lambda command:
                               'ninja: no work to do.\n[1/3] LINK chrome\n' if '-n' in command else None)

    def test_series_and_each_patch_must_be_tracked(self):
        for untracked in ('patches/series', 'patches/upstream.patch'):
            with self.subTest(untracked=untracked), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                engine, private, _ = arm64_tests.ExporterTests().fixture(root, 'darwin-amd64')

                def reject_untracked(command):
                    if 'ls-files' in command and command[-1] == untracked:
                        raise RuntimeError('fixture untracked input')

                with self.assertRaisesRegex(RuntimeError, 'untracked input'):
                    export_fixture(engine, private, root / 'export', override=reject_untracked)
                self.assertFalse((root / 'export').exists())

    def test_upstream_patch_must_resolve_inside_its_repository(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            engine, private, _ = arm64_tests.ExporterTests().fixture(root, 'darwin-amd64')
            patches = private / 'tooling/upstream/patches'
            outside = arm64_tests.write(root / 'outside.patch', b'outside')
            (patches / 'alias.patch').symlink_to(outside)
            (patches / 'series').write_text('alias.patch\n')
            with self.assertRaisesRegex(RuntimeError, 'patch path escapes'):
                export_fixture(engine, private, root / 'export')
            self.assertFalse((root / 'export').exists())


if __name__ == '__main__':
    unittest.main()
