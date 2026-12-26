#!/usr/bin/env python3
"""Verify, ad-hoc sign and export a pinned ARM64 macOS engine without replacement."""
from __future__ import annotations

import argparse
import hashlib
import json
import os
from pathlib import Path, PurePosixPath
import stat
import sys
import tarfile

from export_common import digest, export_destination, run, verify_build, verify_digest
from export_macos_v2 import export_v2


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
    target_std = verify_target_std(build_root, build.source, inputs['assets']['rustTargetStd'])
    print(json.dumps(export_v2(build, destination, engine, inputs_bytes, recipe_args,
                               target_std=target_std)))


if __name__ == '__main__':
    try:
        main()
    except (OSError, RuntimeError, ValueError, KeyError, IndexError, tarfile.TarError) as error:
        print(str(error), file=sys.stderr)
        raise SystemExit(1)
