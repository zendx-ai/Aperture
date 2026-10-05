#!/usr/bin/env python3
"""Verify, ad-hoc sign and export a pinned ARM64 macOS engine without replacement."""
from __future__ import annotations

import argparse
import datetime
import hashlib
import json
import os
from pathlib import Path, PurePosixPath
import plistlib
import stat
import sys
import tarfile

from export_common import (digest, export, export_destination, run, verify_build,
                           verify_digest, walk_bundle)


IDENTITY_KEYS = ('schemaVersion', 'engine', 'version', 'platform', 'executable',
                 'bundle', 'bundleManifestSha256', 'sourceSha256',
                 'canvasPatchSha256', 'recipeSha256')
MACHO_MAGIC = {bytes.fromhex(value) for value in (
    'feedface', 'cefaedfe', 'feedfacf', 'cffaedfe',
    'cafebabe', 'bebafeca', 'cafebabf', 'bfbafeca')}


def verify_target_std(build_root: Path, source: Path, asset: dict) -> dict:
    target = 'aarch64-apple-darwin'
    output = 'third_party/rust-toolchain/rustc/lib/rustlib/' + target
    if asset['target'] != target or asset['output_path'] != output:
        raise RuntimeError('Unexpected ARM64 target standard-library path')
    component = PurePosixPath(asset['componentPath'])
    if component.is_absolute() or '..' in component.parts or not component.parts:
        raise RuntimeError('Unsafe target standard-library archive component path')
    link = source / output
    if not link.is_symlink():
        raise RuntimeError('ARM64 target standard library must use the expected symlink')
    resolved = link.resolve(strict=True)
    root = build_root.resolve(strict=True)
    if not resolved.is_dir() or not resolved.is_relative_to(root) or resolved == root:
        raise RuntimeError('ARM64 target standard-library symlink escapes the private build root')
    # Ask the same rustc executable used by the recipe for its actual sysroot.
    # A different lib alias must not silently select a different target library.
    sysroot_text = run([str(source / 'third_party/rust-toolchain/bin/rustc'),
                        '--print', 'sysroot']).strip()
    sysroot = Path(sysroot_text).resolve(strict=True)
    if not Path(sysroot_text).is_absolute() or not sysroot.is_relative_to(root):
        raise RuntimeError('Effective Rust compiler sysroot escapes the private build root')
    if (sysroot / 'lib/rustlib' / target).resolve(strict=True) != resolved:
        raise RuntimeError('Effective Rust compiler target standard library differs from the expected link')
    archive = build_root / 'downloads' / asset['download_filename']
    if 'bytes' in asset and archive.stat().st_size != asset['bytes']:
        raise RuntimeError('Unexpected ARM64 target standard-library archive size')
    verify_digest(archive, asset['sha256'])
    expected = {}
    seen = set()
    # Read members without extraction; reject traversal even outside the selected
    # component. Links and special files inside the component are never followed.
    with tarfile.open(archive, mode='r|*') as package:
        for member in package:
            path = PurePosixPath(member.name)
            if path.is_absolute() or '..' in path.parts or not path.parts:
                raise RuntimeError('Unsafe target standard-library archive member path')
            if not path.is_relative_to(component):
                continue
            relative = path.relative_to(component).as_posix()
            if relative in seen:
                raise RuntimeError('Duplicate target standard-library archive member')
            seen.add(relative)
            if member.isdir():
                continue
            if relative == '.' or not member.isfile():
                raise RuntimeError('Target standard-library archive component must contain only regular files')
            with package.extractfile(member) as stream:
                file_hash = hashlib.file_digest(stream, 'sha256').hexdigest()
            expected[relative] = {'path': relative, 'size': member.size, 'sha256': file_hash}
    if not expected:
        raise RuntimeError('Target standard-library archive component contains no files')
    actual = {}
    for directory, dirs, files in os.walk(resolved, followlinks=False):
        for name in sorted(dirs + files):
            path = Path(directory) / name
            info = path.lstat()
            if stat.S_ISDIR(info.st_mode):
                continue
            if not stat.S_ISREG(info.st_mode):
                raise RuntimeError('Effective ARM64 target standard library contains a link or special file')
            relative = path.relative_to(resolved).as_posix()
            actual[relative] = {'path': relative, 'size': info.st_size, 'sha256': digest(path)}
    if actual != expected:
        raise RuntimeError('Effective ARM64 target standard-library files differ from the pinned archive')
    return {'outputPath': output, 'resolvedTarget': resolved.relative_to(root).as_posix(),
            'compilerSysroot': sysroot.relative_to(root).as_posix(),
            'archiveComponent': str(component), 'files': [expected[name] for name in sorted(expected)]}


def build_id(receipt: dict) -> str:
    # This order is shared with the Go schema-v2 receipt identity struct.
    encoded = json.dumps({key: receipt[key] for key in IDENTITY_KEYS},
                         separators=(',', ':'), ensure_ascii=False).encode('utf-8')
    return hashlib.sha256(encoded).hexdigest()


def verify_architectures(bundle: Path) -> list[dict]:
    paths = [path for _, path, info in walk_bundle(bundle) if stat.S_ISREG(info.st_mode)]
    required = [bundle / 'Contents/MacOS/Chromium',
                bundle / 'Contents/Frameworks/Chromium Framework.framework/Chromium Framework']
    # Every nested helper app must also have a real executable. Checking all
    # Mach-O files covers helpers, dylibs and framework versions, without relying
    # on filenames that can change with Chromium releases.
    for path in paths:
        if path.name == 'Info.plist' and path.parent.name == 'Contents' and path.parent.parent.suffix == '.app':
            with path.open('rb') as stream:
                executable = plistlib.load(stream).get('CFBundleExecutable')
            if not isinstance(executable, str) or not executable or Path(executable).name != executable:
                raise RuntimeError('App Info.plist has an invalid executable name')
            required.append(path.parent / 'MacOS' / executable)
    binaries = set()
    for path in paths:
        with path.open('rb') as stream:
            if stream.read(4) in MACHO_MAGIC:
                binaries.add(path.resolve(strict=True))
    for path in required:
        resolved = path.resolve(strict=True)
        if not resolved.is_relative_to(bundle.resolve(strict=True)) or resolved not in binaries:
            raise RuntimeError(f'Missing Mach-O bundle executable: {path.name}')
    observations = []
    for path in sorted(binaries):
        architectures = run(['/usr/bin/lipo', '-archs', str(path)]).strip().split()
        if architectures != ['arm64']:
            raise RuntimeError(f'Expected an ARM64-only Mach-O binary: {path.name}')
        observations.append({'path': path.relative_to(bundle.resolve(strict=True)).as_posix(),
                             'architectures': architectures})
    return observations


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('build_root', type=Path, help='Private source/toolchain build directory')
    parser.add_argument('output', type=Path, help='New export directory; must not already exist')
    args = parser.parse_args()
    if sys.platform != 'darwin':
        raise RuntimeError('This exporter requires macOS codesign and lipo')
    engine = Path(__file__).resolve().parents[1]
    inputs_bytes = (engine / 'inputs.macos-arm64.json').read_bytes()
    inputs = json.loads(inputs_bytes)
    if inputs['platform'] != 'darwin-arm64' or inputs['buildOutput'] != 'out/Arm64':
        raise RuntimeError('Expected the pinned ARM64 recipe and out/Arm64 build output')
    recipe_args = (engine / 'args.macos-arm64.gn').read_bytes()
    build_root = args.build_root.resolve(strict=True)
    destination = export_destination(args.output, build_root)
    build = verify_build(engine, build_root, inputs, recipe_args, 'out/Arm64', recipe_name='ARM64')
    source, version = build.source, build.version
    repositories, patches = build.repositories, build.patches
    target_std = verify_target_std(build_root, source, inputs['assets']['rustTargetStd'])
    architectures = verify_architectures(build.bundle)

    observed = {
        'clang': run([str(source / 'third_party/llvm-build/Release+Asserts/bin/clang'), '--version']).splitlines()[0],
        'rustc': run([str(source / 'third_party/rust-toolchain/bin/rustc'), '-V']).strip(),
        'xcode': run(['/usr/bin/xcodebuild', '-version']).strip(),
        'sdk': run(['/usr/bin/xcrun', '--sdk', 'macosx', '--show-sdk-version']).strip(),
        'python': run([str(build_root / 'tooling/venv/bin/python3'), '--version']).strip(),
        'ninja': run([str(build_root / 'tooling/venv/bin/ninja'), '--version']).strip(),
    }
    recipe = {
        'schemaVersion': 2,
        'engine': 'aperture-native-canvas',
        'version': version,
        'platform': inputs['platform'],
        'sourceSha256': inputs['source']['sha256'],
        'canvasPatchSha256': inputs['canvasPatch']['sha256'],
        'gnArgsSha256': hashlib.sha256(recipe_args).hexdigest(),
        'inputs': inputs,
        'inputsSha256': hashlib.sha256(inputs_bytes).hexdigest(),
        'repositories': repositories,
        'declaredRecipePatches': patches,
        'configuration': {'gnArgs': recipe_args.decode('utf-8'),
                          'gnArgsSha256': hashlib.sha256(recipe_args).hexdigest()},
        'sourceChecks': {
            'sourceArchiveHashAndSize': 'verified',
            'toolchainArchiveHashes': 'verified',
            'effectiveTargetStdFilesAgainstPinnedArchive': 'verified',
            'effectiveCompilerFiles': 'not independently checked; archive hashes verified and version strings observed only',
            'toolingPinnedCommitsAndTrackedFiles': 'verified',
            'ownedCanvasPatchReverseDryRun': 'passed',
            'gnArgumentsMatchRecipe': 'verified',
            'completeUpstreamPatchApplication': 'not independently checked',
            'additionalSourceEdits': 'not independently audited',
            'esbuildAndBindgenSource': 'declared inputs; not independently checked',
        },
        'observedToolchain': observed,
        'effectiveTargetStd': target_std,
    }
    def check_copy(bundle):
        if verify_architectures(bundle) != architectures:
            raise RuntimeError('Bundle architecture inventory changed during copying')

    def write_metadata(staging, manifest_sha256, signing_details):
        recipe_path = staging / 'build-recipe.json'
        recipe_path.write_text(json.dumps(recipe, indent=2, ensure_ascii=False) + '\n', encoding='utf-8')
        if recipe_path.stat().st_size > 1 << 20:
            raise RuntimeError('Build recipe exceeds the installer metadata size limit')
        receipt = {
            'schemaVersion': 2,
            'engine': 'aperture-native-canvas',
            'version': version,
            'platform': inputs['platform'],
            'executable': 'Chromium.app/Contents/MacOS/Chromium',
            'bundle': 'Chromium.app',
            'bundleManifestSha256': manifest_sha256,
            'sourceSha256': inputs['source']['sha256'],
            'canvasPatchSha256': inputs['canvasPatch']['sha256'],
            'recipeSha256': digest(recipe_path),
            'builtAtUTC': datetime.datetime.now(datetime.timezone.utc).isoformat(),
            'signing': {'mode': 'ad-hoc', 'identity': '-', 'notarized': False,
                        'verified': True, 'details': signing_details},
            'buildVerification': {'chromeTargetUpToDate': True,
                                  'machOArchitectures': architectures,
                                  'renderingContracts': 'Run separately; export does not claim runtime acceptance'},
        }
        receipt['buildId'] = build_id(receipt)
        (staging / 'build-receipt.json').write_text(json.dumps(receipt, indent=2) + '\n', encoding='utf-8')
        return {'buildId': receipt['buildId'], 'recipeSha256': receipt['recipeSha256'],
                'bundleManifestSha256': receipt['bundleManifestSha256']}

    print(json.dumps(export(build, destination, engine, inputs,
        'build-recipe.json and build-receipt.json separate verified checks from declared inputs.',
        write_metadata, check_copy=check_copy)))


if __name__ == '__main__':
    try:
        main()
    except (OSError, RuntimeError, ValueError, KeyError, IndexError, tarfile.TarError) as error:
        print(str(error), file=sys.stderr)
        raise SystemExit(1)
