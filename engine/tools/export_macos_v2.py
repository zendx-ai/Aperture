"""Common Intel and Apple Silicon schema-v2 bundle verification and metadata."""
from __future__ import annotations

import datetime
import hashlib
import json
from pathlib import Path
import plistlib
import stat

import export_common as common
from export_common import VerifiedBuild, digest, export, walk_bundle


IDENTITY_KEYS = ('schemaVersion', 'engine', 'version', 'platform', 'executable',
                 'bundle', 'bundleManifestSha256', 'sourceSha256',
                 'canvasPatchSha256', 'recipeSha256')
MACHO_MAGIC = {bytes.fromhex(value) for value in (
    'feedface', 'cefaedfe', 'feedfacf', 'cffaedfe',
    'cafebabe', 'bebafeca', 'cafebabf', 'bfbafeca')}


def build_id(receipt: dict) -> str:
    # This order is shared with the Go schema-v2 receipt identity struct.
    encoded = json.dumps({key: receipt[key] for key in IDENTITY_KEYS},
                         separators=(',', ':'), ensure_ascii=False).encode('utf-8')
    return hashlib.sha256(encoded).hexdigest()


def verify_architectures(bundle: Path, expected: str) -> list[dict]:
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
        architectures = common.run(['/usr/bin/lipo', '-archs', str(path)]).strip().split()
        if architectures != [expected]:
            raise RuntimeError(f'Expected {expected.upper()}-only Mach-O binary: {path.name}')
        observations.append({'path': path.relative_to(bundle.resolve(strict=True)).as_posix(),
                             'architectures': architectures})
    return observations


def export_v2(build: VerifiedBuild, destination: Path, engine: Path, inputs_bytes: bytes,
              recipe_args: bytes, *, target_std: dict | None = None) -> dict:
    inputs = json.loads(inputs_bytes)
    architecture = {'darwin-arm64': 'arm64', 'darwin-amd64': 'x86_64'}[inputs['platform']]
    if (architecture == 'arm64') != (target_std is not None):
        raise RuntimeError('Target standard-library evidence does not match the build platform')
    source, version = build.source, build.version
    build_root = source.parent
    repositories, patches = build.repositories, build.patches
    architectures = verify_architectures(build.bundle, architecture)

    observed = {
        'clang': common.run([str(source / 'third_party/llvm-build/Release+Asserts/bin/clang'), '--version']).splitlines()[0],
        'rustc': common.run([str(source / 'third_party/rust-toolchain/bin/rustc'), '-V']).strip(),
        'xcode': common.run(['/usr/bin/xcodebuild', '-version']).strip(),
        'sdk': common.run(['/usr/bin/xcrun', '--sdk', 'macosx', '--show-sdk-version']).strip(),
        'python': common.run([str(build_root / 'tooling/venv/bin/python3'), '--version']).strip(),
        'ninja': common.run([str(build_root / 'tooling/venv/bin/ninja'), '--version']).strip(),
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
            **({'effectiveTargetStdFilesAgainstPinnedArchive': 'verified'} if target_std is not None else {}),
            'effectiveCompilerFiles': 'not independently checked; archive hashes verified and version strings observed only',
            'toolingPinnedCommitsAndTrackedFiles': 'verified',
            'ownedCanvasPatchReverseDryRun': 'passed',
            'gnArgumentsMatchRecipe': 'verified',
            'completeUpstreamPatchApplication': 'not independently checked',
            'additionalSourceEdits': 'not independently audited',
            'esbuildAndBindgenSource': 'declared inputs; not independently checked',
        },
        'observedToolchain': observed,
    }
    if target_std is not None:
        recipe['effectiveTargetStd'] = target_std

    def check_copy(bundle):
        if verify_architectures(bundle, architecture) != architectures:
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

    return export(build, destination, engine, inputs,
                  'build-recipe.json and build-receipt.json separate verified checks from declared inputs.',
                  write_metadata, check_copy=check_copy)
