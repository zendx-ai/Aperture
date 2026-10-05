"""Shared macOS exporter helpers; receipt schemas remain platform-specific."""
from __future__ import annotations

from collections.abc import Callable, Iterator
import ctypes
from dataclasses import dataclass
import hashlib
import json
import os
from pathlib import Path
import plistlib
import shutil
import stat
import subprocess
import tempfile


def run(command: list[str], *, cwd: Path | None = None, env=None) -> str:
    result = subprocess.run(command, cwd=cwd, env=env, text=True, capture_output=True)
    if result.returncode:
        raise RuntimeError(f'{command[0]} failed:\n{result.stdout}{result.stderr}')
    return result.stdout + result.stderr


def digest(path: Path, algorithm: str = 'sha256') -> str:
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, algorithm).hexdigest()


def verify_digest(path: Path, expected: str, algorithm: str = 'sha256') -> None:
    actual = digest(path, algorithm)
    if actual != expected:
        raise RuntimeError(f'{algorithm} mismatch for {path.name}: {actual}')


def series(folder: Path) -> list[str]:
    return [name for line in (folder / 'series').read_text().splitlines()
            if (name := line.split('#', 1)[0].strip())]


def chromium_version(source: Path) -> str:
    parts = dict(line.split('=', 1) for line in
                 (source / 'chrome/VERSION').read_text().splitlines() if '=' in line)
    return '.'.join(parts[key] for key in ('MAJOR', 'MINOR', 'BUILD', 'PATCH'))


def toolchain_env(build_root: Path, python_cpu_count: int) -> dict[str, str]:
    return {**os.environ,
            'PATH': ':'.join([str(build_root / 'tooling/venv/bin'),
                              str(build_root / 'src/third_party/llvm-build/Release+Asserts/bin'),
                              '/usr/local/bin', '/usr/bin', '/bin', '/usr/sbin', '/sbin']),
            'PYTHON_CPU_COUNT': str(python_cpu_count)}


@dataclass(frozen=True)
class VerifiedBuild:
    source: Path
    output: Path
    bundle: Path
    version: str
    repositories: dict
    patches: list[dict]


def verify_build(engine: Path, build_root: Path, inputs: dict, gn_recipe: bytes,
                 output_name: str, *, recipe_name: str = 'engine') -> VerifiedBuild:
    source = build_root / 'src'
    output = source / output_name
    archive = build_root / 'downloads' / f'chromium-{inputs["version"]}-lite.tar.xz'
    if archive.stat().st_size != inputs['source']['bytes']:
        raise RuntimeError('Unexpected Chromium source archive size')
    verify_digest(archive, inputs['source']['sha256'])
    patch = engine / inputs['canvasPatch']['path']
    verify_digest(patch, inputs['canvasPatch']['sha256'])
    run(['/usr/bin/patch', '-p1', '--batch', '--reverse', '--dry-run', '--fuzz=0',
         '-i', str(patch)], cwd=source)
    patches = []
    repositories = {}
    for name, spec in inputs['repositories'].items():
        checkout = build_root / 'tooling' / name
        revision = run(['/usr/bin/git', '-C', str(checkout), 'rev-parse', 'HEAD']).strip()
        if revision != spec['commit']:
            raise RuntimeError(f'Unexpected {name} revision: {revision}')
        run(['/usr/bin/git', '-C', str(checkout), 'diff', '--quiet', 'HEAD'])
        repositories[name] = {**spec, 'verifiedCommit': revision}
        folder = checkout / 'patches'
        run(['/usr/bin/git', '-C', str(checkout), 'ls-files', '--error-unmatch',
             '--', 'patches/series'])
        for relative in series(folder):
            patch_file = (folder / relative).resolve(strict=True)
            if not patch_file.is_relative_to(folder.resolve(strict=True)):
                raise RuntimeError('Upstream patch path escapes its pinned repository')
            run(['/usr/bin/git', '-C', str(checkout), 'ls-files', '--error-unmatch',
                 '--', 'patches/' + relative])
            patches.append({'set': name, 'path': relative, 'sha256': digest(patch_file)})
    patches.append({'set': 'aperture', 'path': inputs['canvasPatch']['path'], 'sha256': digest(patch)})
    for asset in inputs['assets'].values():
        archive = build_root / 'downloads' / asset['download_filename']
        algorithms = [name for name in ('sha256', 'sha512') if name in asset]
        if not algorithms:
            raise RuntimeError('Every toolchain archive must have a pinned digest')
        for algorithm in algorithms:
            verify_digest(archive, asset[algorithm], algorithm)
    if (output / 'args.gn').read_bytes() != gn_recipe:
        raise RuntimeError(f'The built GN arguments differ from the reviewed {recipe_name} recipe')
    version = chromium_version(source)
    if version != inputs['version']:
        raise RuntimeError(f'Unexpected source version: {version}')
    dry_run = run([str(build_root / 'tooling/venv/bin/ninja'), '-C', str(output), '-n', 'chrome'],
                  env=toolchain_env(build_root, inputs['concurrency']['pythonCpuCount']))
    if dry_run.strip().splitlines()[-1:] != ['ninja: no work to do.']:
        raise RuntimeError('The Chrome target has pending build work; finish compilation before export')
    bundle = output / 'Chromium.app'
    with (bundle / 'Contents/Info.plist').open('rb') as stream:
        info = plistlib.load(stream)
    if info.get('CFBundleShortVersionString') != version:
        raise RuntimeError('The app Info.plist version does not match the pinned source')
    return VerifiedBuild(source, output, bundle, version, repositories, patches)


def export_destination(output: Path, build_root: Path) -> Path:
    destination = output.absolute()
    if destination.exists() or destination.is_symlink():
        raise RuntimeError('Choose a new export directory; an existing export is never replaced')
    if destination.resolve().is_relative_to(build_root):
        raise RuntimeError('Choose an export directory outside the private build root')
    return destination


def sign_adhoc(bundle: Path) -> dict[str, str]:
    run(['/usr/bin/codesign', '--force', '--deep', '--sign', '-', '--timestamp=none', str(bundle)])
    run(['/usr/bin/codesign', '--verify', '--deep', '--strict', str(bundle)])
    signature = run(['/usr/bin/codesign', '--display', '--verbose=4', str(bundle)])
    details = {}
    for line in signature.splitlines():
        if '=' in line:
            key, value = line.split('=', 1)
            if key in {'Identifier', 'TeamIdentifier', 'Signature', 'CDHash'}:
                details[key] = value
    if details.get('Signature') != 'adhoc':
        raise RuntimeError('Expected an ad-hoc signature on the exported app')
    return details


def publish_exclusive(staging: Path, destination: Path) -> None:
    # rename() can replace an empty directory that appears after the preflight.
    # macOS RENAME_EXCL makes publication atomic and non-replacing.
    library = ctypes.CDLL('/usr/lib/libSystem.B.dylib', use_errno=True)
    rename = library.renamex_np
    rename.argtypes = (ctypes.c_char_p, ctypes.c_char_p, ctypes.c_uint)
    rename.restype = ctypes.c_int
    if rename(os.fsencode(staging), os.fsencode(destination), 0x00000004) != 0:
        error = ctypes.get_errno()
        raise OSError(error, os.strerror(error), str(destination))


def export(build: VerifiedBuild, destination: Path, engine: Path, inputs: dict,
           notice: str, write_metadata: Callable[[Path, str, dict], dict], *,
           check_copy: Callable[[Path], None]) -> dict:
    destination.parent.mkdir(parents=True, exist_ok=True)
    staging = Path(tempfile.mkdtemp(prefix=f'.{destination.name}-', dir=destination.parent))
    try:
        bundle = staging / 'Chromium.app'
        shutil.copytree(build.bundle, bundle, symlinks=True)
        check_copy(bundle)
        resources = bundle / 'Contents/Resources'
        resources.mkdir(parents=True, exist_ok=True)
        if not resources.resolve(strict=True).is_relative_to(bundle.resolve(strict=True)):
            raise RuntimeError('App Resources directory escapes the copied bundle')
        with (resources / 'ApertureThirdPartyNotices.txt').open('xb') as stream:
            stream.write(bundle_notices(engine, inputs, notice))
        signing = sign_adhoc(bundle)
        manifest = bundle_manifest(bundle)
        manifest_path = staging / 'bundle-manifest.json'
        manifest_path.write_bytes(manifest)
        metadata = write_metadata(staging, digest(manifest_path), signing)
        publish_exclusive(staging, destination)
        return {'exportDir': str(destination), 'version': build.version, **metadata,
                'manifestEntries': len(json.loads(manifest))}
    finally:
        if staging.exists():
            shutil.rmtree(staging)


def walk_bundle(bundle: Path) -> Iterator[tuple[str, Path, os.stat_result]]:
    root = bundle.resolve(strict=True)
    entries = []
    for directory, dirs, files in os.walk(root, followlinks=False):
        for name in sorted(dirs + files):
            path = Path(directory) / name
            info = path.lstat()
            relative = path.relative_to(root).as_posix()
            if stat.S_ISLNK(info.st_mode):
                if os.path.isabs(os.readlink(path)):
                    raise RuntimeError(f'Expected relative bundle symlink: {relative}')
                if not path.resolve(strict=True).is_relative_to(root):
                    raise RuntimeError(f'Bundle symlink escapes bundle: {relative}')
            elif stat.S_ISREG(info.st_mode):
                if info.st_mode & 0o6000:
                    raise RuntimeError(f'Unexpected setuid/setgid bundle file: {relative}')
            elif stat.S_ISDIR(info.st_mode):
                continue
            else:
                raise RuntimeError(f'Unexpected special bundle entry: {relative}')
            entries.append((relative, path, info))
    yield from sorted(entries, key=lambda entry: entry[0])


def bundle_manifest(bundle: Path) -> bytes:
    if bundle.suffix != '.app':
        raise RuntimeError('Expected a completed .app bundle')
    entries = []
    for relative, path, info in walk_bundle(bundle):
        if stat.S_ISLNK(info.st_mode):
            entries.append({'path': relative, 'type': 'symlink', 'target': os.readlink(path)})
        else:
            entries.append({'path': relative, 'type': 'file', 'size': info.st_size,
                            'mode': stat.S_IMODE(info.st_mode), 'sha256': digest(path)})
    return (json.dumps(entries, sort_keys=True, separators=(',', ':')) + '\n').encode()


def bundle_notices(engine: Path, inputs: dict, receipt_note: str) -> bytes:
    header = [
        'Aperture native Chromium rendering engine: third-party notices',
        f'Chromium version: {inputs["version"]}',
        f'Chromium source: {inputs["source"]["url"]}',
        f'Chromium source SHA-256: {inputs["source"]["sha256"]}',
    ]
    for name, repository in inputs['repositories'].items():
        header.append(f'{name}: {repository["url"]} at {repository["commit"]}')
    header.extend([
        f'Aperture Canvas text privacy patch: {inputs["canvasPatch"]["path"]}',
        f'Canvas patch SHA-256: {inputs["canvasPatch"]["sha256"]}',
        'The patch identifier above names the source-recipe file, not an app resource.',
        'Additional dependency notices are available by opening chrome://credits in this browser.',
        receipt_note,
    ])
    parts = [('\n'.join(header) + '\n').encode('utf-8')]
    for title, filename in [
            ('Chromium license', 'CHROMIUM-LICENSE'),
            ('ungoogled Chromium license', 'UNGOOGLED-CHROMIUM-LICENSE'),
            ('ungoogled Chromium macOS license', 'UNGOOGLED-MACOS-LICENSE')]:
        parts.append(f'\n===== BEGIN {title} =====\n'.encode('utf-8'))
        parts.append((engine / 'licenses' / filename).read_bytes())
        parts.append(f'\n===== END {title} =====\n'.encode('utf-8'))
    return b''.join(parts)
