"""Focused exporter boundary fixtures; no private Chromium build is accessed."""
import contextlib
import hashlib
import importlib.util
import io
import json
from pathlib import Path
import plistlib
import sys
import tarfile
import tempfile
import unittest
from unittest.mock import patch

import export_common
import export_macos_v2 as v2

EXPORTER = Path(__file__).with_name('export-macos-arm64.py')
spec = importlib.util.spec_from_file_location('arm64_exporter', EXPORTER)
exporter = importlib.util.module_from_spec(spec)
spec.loader.exec_module(exporter)


def write(path, data):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_bytes(data)
    return path


def app(root, name='Chromium', version='150.0.7871.186'):
    write(root / 'Contents/Info.plist', plistlib.dumps({
        'CFBundleShortVersionString': version, 'CFBundleExecutable': name}))
    write(root / 'Contents/MacOS' / name, bytes.fromhex('cffaedfe') + b'fixture arm64')
    write(root / 'Contents/Frameworks/Chromium Framework.framework/Versions/A/Chromium Framework',
          bytes.fromhex('cffaedfe') + b'fixture framework')
    (root / 'Contents/Frameworks/Chromium Framework.framework/Chromium Framework').symlink_to(
        'Versions/A/Chromium Framework')


class ExporterTests(unittest.TestCase):
    def test_identity_is_ordered_and_binds_every_identity_field(self):
        vector = json.loads(Path(__file__).with_name('testdata').joinpath('identity-v2.json').read_text())
        receipt, identity = vector['receipt'], vector['buildId']
        self.assertEqual(hashlib.sha256(vector['encoded'].encode('utf-8')).hexdigest(), identity)
        self.assertEqual(v2.build_id(receipt), identity)
        self.assertEqual(v2.build_id(dict(reversed(list(receipt.items())))), identity)
        for key in v2.IDENTITY_KEYS:
            changed = {**receipt, key: 'changed'}
            self.assertNotEqual(v2.build_id(changed), identity, key)
        self.assertEqual(v2.build_id({**receipt, 'builtAtUTC': 'later', 'buildId': 'ignored'}), identity)

    def test_bundle_rejects_escape_before_lipo_or_signing(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            bundle = root / 'Chromium.app'
            app(bundle)
            write(root / 'outside', b'private')
            (bundle / 'Contents/escape').symlink_to('../../outside')
            with patch.object(export_common, 'run') as run:
                with self.assertRaisesRegex(RuntimeError, 'symlink escapes'):
                    v2.verify_architectures(bundle, 'arm64')
                run.assert_not_called()

    def test_architecture_check_includes_nested_helper_and_dylib(self):
        with tempfile.TemporaryDirectory() as directory:
            bundle = Path(directory) / 'Chromium.app'
            app(bundle)
            helper = bundle / 'Contents/Frameworks/Chromium Helper.app'
            app(helper, 'Chromium Helper')
            write(bundle / 'Contents/Frameworks/library.dylib', bytes.fromhex('cffaedfe'))
            with patch.object(export_common, 'run', return_value='arm64\n') as run:
                observed = v2.verify_architectures(bundle, 'arm64')
                self.assertEqual(len(observed), 5)
                self.assertEqual(run.call_count, 5)
            def wrong_helper(command, **kwargs):
                return 'x86_64\n' if 'Chromium Helper.app' in command[-1] else 'arm64\n'
            with patch.object(export_common, 'run', side_effect=wrong_helper):
                with self.assertRaisesRegex(RuntimeError, 'ARM64-only'):
                    v2.verify_architectures(bundle, 'arm64')

    def test_missing_helper_executable_is_rejected(self):
        with tempfile.TemporaryDirectory() as directory:
            bundle = Path(directory) / 'Chromium.app'
            app(bundle)
            helper = bundle / 'Contents/Frameworks/Helper.app'
            app(helper, 'Helper')
            (helper / 'Contents/MacOS/Helper').unlink()
            with self.assertRaises(FileNotFoundError):
                v2.verify_architectures(bundle, 'arm64')

    @unittest.skipUnless(sys.platform == 'darwin', 'macOS exclusive rename primitive')
    def test_publication_never_replaces_existing_empty_directory_or_symlink(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            staging = root / 'stage'
            staging.mkdir()
            write(staging / 'payload', b'new')
            destination = root / 'export'
            destination.mkdir()
            with self.assertRaises(FileExistsError):
                export_common.publish_exclusive(staging, destination)
            self.assertTrue(staging.exists())
            self.assertEqual(list(destination.iterdir()), [])
            destination.rmdir()
            destination.symlink_to('absent')
            with self.assertRaises(FileExistsError):
                export_common.publish_exclusive(staging, destination)
            self.assertTrue(destination.is_symlink())
            destination.unlink()
            export_common.publish_exclusive(staging, destination)
            self.assertFalse(staging.exists())
            self.assertEqual((destination / 'payload').read_bytes(), b'new')

    def fixture(self, root, platform='darwin-arm64'):
        engine = root / 'engine'
        private = root / 'private'
        source = private / 'src'
        source_archive = write(private / 'downloads/chromium-150.0.7871.186-lite.tar.xz', b'source archive')
        owned_patch = write(engine / 'patches/owned.patch', b'owned patch')
        upstream = write(private / 'tooling/upstream/patches/upstream.patch', b'upstream patch')
        write(upstream.parent / 'series', b'upstream.patch\n')
        asset = write(private / 'downloads/asset.tar.xz', b'asset archive')
        component = 'rust-std-nightly-aarch64-apple-darwin/rust-std-aarch64-apple-darwin/lib/rustlib/aarch64-apple-darwin'
        std_root = private / 'toolchain-stage/arm64-rust-std' / component
        std_file = write(std_root / 'lib/libstd-fixture.rlib', b'pinned target std')
        std_archive = private / 'downloads/rust-target-std.tar.xz'
        with tarfile.open(std_archive, 'w:xz') as package:
            package.add(std_file, arcname=component + '/lib/' + std_file.name)
        std_link = private / 'src/third_party/rust-toolchain/rustc/lib/rustlib/aarch64-apple-darwin'
        std_link.parent.mkdir(parents=True, exist_ok=True)
        std_link.symlink_to(std_root)
        inputs = {
            'platform': platform, 'buildOutput': 'out/Arm64' if platform == 'darwin-arm64' else 'out/Default',
            'version': '150.0.7871.186',
            'source': {'url': 'https://example.test/source', 'bytes': source_archive.stat().st_size,
                       'sha256': exporter.digest(source_archive)},
            'canvasPatch': {'path': 'patches/owned.patch', 'sha256': exporter.digest(owned_patch)},
            'repositories': {'upstream': {'url': 'https://example.test/upstream', 'commit': 'pinned'}},
            'assets': {
                'asset': {'download_filename': asset.name, 'sha256': exporter.digest(asset)},
                'rustTargetStd': {'download_filename': std_archive.name, 'sha256': exporter.digest(std_archive),
                                  'bytes': std_archive.stat().st_size, 'target': 'aarch64-apple-darwin',
                                  'output_path': 'third_party/rust-toolchain/rustc/lib/rustlib/aarch64-apple-darwin',
                                  'componentPath': component},
            },
            'concurrency': {'pythonCpuCount': 4},
        }
        if platform == 'darwin-amd64':
            del inputs['assets']['rustTargetStd']
            inputs['bindgenSourceRevision'] = 'd874de8d646d9b8a3e7ba2db2bcd52f2fba8f1f5'
            inputs['esbuild'] = {'version': '0.25.1', 'platform': 'darwin-x64'}
        architecture = 'arm64' if platform == 'darwin-arm64' else 'x64'
        arguments = f'target_cpu = "{architecture}"\n'.encode()
        write(engine / f'inputs.macos-{architecture}.json', json.dumps(inputs).encode())
        write(engine / f'args.macos-{architecture}.gn', arguments)
        write(source / inputs['buildOutput'] / 'args.gn', arguments)
        write(source / 'chrome/VERSION', b'MAJOR=150\nMINOR=0\nBUILD=7871\nPATCH=186\n')
        bundle = source / inputs['buildOutput'] / 'Chromium.app'
        app(bundle)
        for name in ('CHROMIUM-LICENSE', 'UNGOOGLED-CHROMIUM-LICENSE', 'UNGOOGLED-MACOS-LICENSE'):
            write(engine / 'licenses' / name, name.encode())
        return engine, private, bundle

    def test_export_fixture_records_v2_recipe_signs_only_copy_and_preserves_licenses(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            engine, private, bundle = self.fixture(root)
            output = root / 'export'
            signed = []
            def run(command, **kwargs):
                if '--print' in command:
                    return str(private / 'src/third_party/rust-toolchain/rustc') + '\n'
                if command[0] == '/usr/bin/git':
                    return 'pinned\n' if 'rev-parse' in command else ''
                if command[0] == '/usr/bin/patch':
                    return 'dry-run fixture\n'
                if command[0] == '/usr/bin/lipo':
                    return 'arm64\n'
                if '-n' in command:
                    return 'ninja: Entering directory fixture\nninja: no work to do.\n'
                if command[0] == '/usr/bin/codesign':
                    signed.append(Path(command[-1]))
                    return 'Signature=adhoc\nIdentifier=org.chromium.Chromium\n' if '--display' in command else ''
                return 'fixture toolchain version\n'
            with patch.object(exporter, '__file__', str(engine / 'tools/export-macos-arm64.py')), \
                 patch.object(sys, 'argv', ['export', str(private), str(output)]), \
                 patch.object(sys, 'platform', 'darwin'), \
                 patch.object(exporter, 'run', side_effect=run), \
                 patch.object(export_common, 'run', side_effect=run), \
                 patch.object(export_common, 'publish_exclusive', side_effect=lambda stage, dest: stage.rename(dest)), \
                 contextlib.redirect_stdout(io.StringIO()):
                exporter.main()
            receipt = json.loads((output / 'build-receipt.json').read_text())
            recipe = json.loads((output / 'build-recipe.json').read_text())
            self.assertEqual(receipt['schemaVersion'], 2)
            self.assertEqual(receipt['buildId'], v2.build_id(receipt))
            self.assertEqual(receipt['recipeSha256'], exporter.digest(output / 'build-recipe.json'))
            self.assertEqual(receipt['bundleManifestSha256'], exporter.digest(output / 'bundle-manifest.json'))
            self.assertEqual(recipe['sourceSha256'], receipt['sourceSha256'])
            self.assertEqual(recipe['canvasPatchSha256'], receipt['canvasPatchSha256'])
            self.assertEqual(recipe['gnArgsSha256'], hashlib.sha256(b'target_cpu = "arm64"\n').hexdigest())
            self.assertEqual([item['set'] for item in recipe['declaredRecipePatches']], ['upstream', 'aperture'])
            self.assertEqual(recipe['sourceChecks']['effectiveTargetStdFilesAgainstPinnedArchive'], 'verified')
            self.assertIn('not independently checked', recipe['sourceChecks']['effectiveCompilerFiles'])
            self.assertEqual(recipe['effectiveTargetStd']['files'][0]['path'], 'lib/libstd-fixture.rlib')
            self.assertFalse(Path(recipe['effectiveTargetStd']['resolvedTarget']).is_absolute())
            self.assertTrue(signed)
            self.assertTrue(all(not path.is_relative_to(private) for path in signed))
            notice = 'Contents/Resources/ApertureThirdPartyNotices.txt'
            self.assertFalse((bundle / notice).exists())
            notices = (output / 'Chromium.app' / notice).read_text()
            self.assertIn('CHROMIUM-LICENSE', notices)
            self.assertIn('UNGOOGLED-CHROMIUM-LICENSE', notices)
            self.assertIn('UNGOOGLED-MACOS-LICENSE', notices)

    def test_effective_target_std_rejects_tampering_links_extra_files_and_wrong_sysroot(self):
        for mutation in ('tamper', 'extra', 'file_link', 'wrong_link', 'outside_link', 'not_link', 'wrong_sysroot'):
            with self.subTest(mutation=mutation), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                engine, private, _ = self.fixture(root)
                asset = json.loads((engine / 'inputs.macos-arm64.json').read_text())['assets']['rustTargetStd']
                link = private / 'src' / asset['output_path']
                resolved = link.resolve(strict=True)
                sysroot = private / 'src/third_party/rust-toolchain/rustc'
                if mutation == 'tamper':
                    (resolved / 'lib/libstd-fixture.rlib').write_bytes(b'corrupt target std')
                elif mutation == 'extra':
                    write(resolved / 'lib/unpinned.rlib', b'extra')
                elif mutation == 'file_link':
                    (resolved / 'lib/alias.rlib').symlink_to('libstd-fixture.rlib')
                elif mutation in ('wrong_link', 'outside_link'):
                    link.unlink()
                    other = (private if mutation == 'wrong_link' else root) / 'wrong-component'
                    write(other / 'lib/libstd-fixture.rlib', b'wrong target')
                    link.symlink_to(other)
                elif mutation == 'not_link':
                    link.unlink()
                    link.mkdir()
                elif mutation == 'wrong_sysroot':
                    sysroot = private / 'wrong-sysroot'
                    write(sysroot / 'lib/rustlib/aarch64-apple-darwin/lib/libstd-fixture.rlib', b'wrong target')
                with patch.object(exporter, 'run', return_value=str(sysroot)):
                    with self.assertRaises(RuntimeError):
                        exporter.verify_target_std(private, private / 'src', asset)

    def test_target_std_archive_rejects_traversal_links_and_duplicate_members(self):
        for invalid in ('../escape', '/absolute', 'symlink', 'duplicate'):
            with self.subTest(invalid=invalid), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                engine, private, _ = self.fixture(root)
                asset = json.loads((engine / 'inputs.macos-arm64.json').read_text())['assets']['rustTargetStd']
                archive = private / 'downloads' / asset['download_filename']
                with tarfile.open(archive, 'w:xz') as package:
                    name = asset['componentPath'] + '/lib/test.rlib'
                    member = tarfile.TarInfo(invalid if invalid in ('../escape', '/absolute') else name)
                    if invalid == 'symlink':
                        member.type = tarfile.SYMTYPE
                        member.linkname = '/outside'
                    else:
                        member.size = 4
                    package.addfile(member, None if invalid == 'symlink' else io.BytesIO(b'test'))
                    if invalid == 'duplicate':
                        package.addfile(member, io.BytesIO(b'test'))
                asset['sha256'] = exporter.digest(archive)
                asset['bytes'] = archive.stat().st_size
                with patch.object(exporter, 'run', return_value=str(private / 'src/third_party/rust-toolchain/rustc')):
                    with self.assertRaises(RuntimeError):
                        exporter.verify_target_std(private, private / 'src', asset)

    def test_pinned_hash_mismatch_fails_without_creating_an_export(self):
        for target in ('source', 'owned_patch', 'asset'):
            with self.subTest(target=target), tempfile.TemporaryDirectory() as directory:
                root = Path(directory)
                engine, private, _ = self.fixture(root)
                output = root / 'export'
                selected = {
                    'source': private / 'downloads/chromium-150.0.7871.186-lite.tar.xz',
                    'owned_patch': engine / 'patches/owned.patch',
                    'asset': private / 'downloads/asset.tar.xz',
                }[target]
                # Keep the size unchanged so the source hash itself must reject.
                selected.write_bytes(b'x' * selected.stat().st_size)
                with patch.object(exporter, '__file__', str(engine / 'tools/export-macos-arm64.py')), \
                     patch.object(sys, 'argv', ['export', str(private), str(output)]), \
                     patch.object(sys, 'platform', 'darwin'), \
                     patch.object(export_common, 'run', side_effect=lambda cmd, **kw: 'pinned\n' if 'rev-parse' in cmd else ''):
                    with self.assertRaisesRegex(RuntimeError, 'sha256 mismatch'):
                        exporter.main()
                    self.assertFalse(output.exists())

    def test_pending_work_and_wrong_gn_arguments_fail_before_copy_or_sign(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            engine, private, _ = self.fixture(root)
            output = root / 'export'
            def run(command, **kwargs):
                if '--print' in command:
                    return str(private / 'src/third_party/rust-toolchain/rustc') + '\n'
                if 'rev-parse' in command:
                    return 'pinned\n'
                if '-n' in command:
                    return '[1/3] LINK chrome\n'
                return ''
            with patch.object(exporter, '__file__', str(engine / 'tools/export-macos-arm64.py')), \
                 patch.object(sys, 'argv', ['export', str(private), str(output)]), \
                 patch.object(sys, 'platform', 'darwin'), \
                 patch.object(exporter, 'run', side_effect=run), \
                 patch.object(export_common, 'run', side_effect=run) as calls:
                with self.assertRaisesRegex(RuntimeError, 'pending build work'):
                    exporter.main()
                self.assertFalse(any(call.args[0][0] == '/usr/bin/codesign' for call in calls.call_args_list))
                self.assertFalse(output.exists())
                (private / 'src/out/Arm64/args.gn').write_text('target_cpu="x64"\n')
                with self.assertRaisesRegex(RuntimeError, 'GN arguments differ'):
                    exporter.main()
                self.assertFalse(output.exists())


if __name__ == '__main__':
    unittest.main()
