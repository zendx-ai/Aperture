#!/usr/bin/env python3
"""Sign and export a completed, pinned Intel macOS engine build atomically."""
from __future__ import annotations

import argparse
import datetime
import json
from pathlib import Path
import sys

from export_common import digest, export, export_destination, run, verify_build
from export_macos_v2 import export_v2


def verify_architectures(bundle: Path) -> None:
    executable = bundle / 'Contents/MacOS/Chromium'
    framework = bundle / 'Contents/Frameworks/Chromium Framework.framework/Chromium Framework'
    for binary in (executable, framework):
        if run(['/usr/bin/lipo', '-archs', str(binary)]).strip() != 'x86_64':
            raise RuntimeError(f'Expected an Intel macOS binary: {binary.name}')


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('build_root', type=Path, help='Private source/toolchain build directory')
    parser.add_argument('output', type=Path, help='New export directory; must not already exist')
    parser.add_argument('--release-build', action='store_true',
                        help='Export the separate out/ReleaseIntel build with a v2 receipt')
    args = parser.parse_args()
    if sys.platform != 'darwin':
        raise RuntimeError('This exporter requires macOS codesign and lipo')
    engine = Path(__file__).resolve().parents[1]
    inputs_bytes = (engine / 'inputs.macos-x64.json').read_bytes()
    inputs = json.loads(inputs_bytes)
    if inputs['platform'] != 'darwin-amd64':
        raise RuntimeError('Expected the pinned Intel macOS recipe')
    build_root = args.build_root.resolve(strict=True)
    destination = export_destination(args.output, build_root)
    recipe_args = (engine / 'args.macos-x64.gn').read_bytes()
    if args.release_build:
        recipe_args += b'\n' + (engine / 'release.macos-x64.gn').read_bytes()
        build = verify_build(engine, build_root, inputs, recipe_args, 'out/ReleaseIntel',
                             recipe_name='Intel release')
        print(json.dumps(export_v2(build, destination, engine, inputs_bytes, recipe_args)))
        return

    build = verify_build(engine, build_root, inputs, recipe_args, 'out/Default')
    source, version = build.source, build.version
    gn_args = build.output / 'args.gn'
    repositories, patches = build.repositories, build.patches
    verify_architectures(build.bundle)
    clang = run([str(source / 'third_party/llvm-build/Release+Asserts/bin/clang'),
                 '--version']).splitlines()[0]
    rust = run([str(source / 'third_party/rust-toolchain/bin/rustc'), '-V']).strip()
    xcode = run(['/usr/bin/xcodebuild', '-version']).strip()
    sdk = run(['/usr/bin/xcrun', '--sdk', 'macosx', '--show-sdk-version']).strip()

    def write_metadata(staging, manifest_sha256, signing_details):
        receipt = {
            'schemaVersion': 1,
            'engine': 'aperture-native-canvas',
            'version': version,
            'platform': inputs['platform'],
            'executable': 'Chromium.app/Contents/MacOS/Chromium',
            'bundle': 'Chromium.app',
            'sourceSha256': inputs['source']['sha256'],
            'canvasPatchSha256': inputs['canvasPatch']['sha256'],
            'bundleManifestSha256': manifest_sha256,
            'builtAtUTC': datetime.datetime.now(datetime.timezone.utc).isoformat(),
            'source': inputs['source'],
            'repositories': repositories,
            'declaredRecipePatches': patches,
            'sourceChecks': {
                'sourceArchiveHashAndSize': 'verified',
                'toolchainArchiveHashes': 'verified',
                'toolingPinnedCommitsAndTrackedFiles': 'verified',
                'ownedCanvasPatchReverseDryRun': 'passed',
                'gnArgumentsMatchRecipe': 'verified',
                'completeUpstreamPatchApplication': 'not independently checked',
                'additionalSourceEdits': 'not independently audited',
            },
            'toolchain': {'assets': inputs['assets'], 'clang': clang, 'rustc': rust,
                          'xcode': xcode, 'sdk': sdk, 'python': sys.version.split()[0],
                          'bindgenSourceRevision': inputs['bindgenSourceRevision'],
                          'esbuild': inputs['esbuild']},
            'configuration': {'gnArgs': gn_args.read_text(), 'gnArgsSha256': digest(gn_args)},
            'signing': {'mode': 'ad-hoc', 'identity': '-', 'notarized': False,
                        'verified': True, 'details': signing_details},
            'buildVerification': {'chromeTargetUpToDate': True,
                                  'renderingContracts': 'Run separately; export does not claim runtime acceptance'},
        }
        (staging / 'build-receipt.json').write_text(json.dumps(receipt, indent=2) + '\n')
        return {'bundleManifestSha256': receipt['bundleManifestSha256']}

    print(json.dumps(export(build, destination, engine, inputs,
        'build-receipt.json beside Chromium.app separates verified checks from declared recipe inputs.',
        write_metadata, check_copy=verify_architectures)))


if __name__ == '__main__':
    try:
        main()
    except (OSError, RuntimeError, ValueError, KeyError, IndexError) as error:
        print(str(error), file=sys.stderr)
        raise SystemExit(1)
