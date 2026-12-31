"""Shared helpers for engine build and export tools."""
from __future__ import annotations

from collections.abc import Iterator
import ctypes
import hashlib
import os
from pathlib import Path
import stat


def digest(path: Path, algorithm: str = 'sha256') -> str:
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, algorithm).hexdigest()


def series(folder: Path) -> list[str]:
    return [name for line in (folder / 'series').read_text().splitlines()
            if (name := line.split('#', 1)[0].strip())]


def chromium_version(source: Path) -> str:
    parts = dict(line.split('=', 1) for line in
                 (source / 'chrome/VERSION').read_text().splitlines() if '=' in line)
    return '.'.join(parts[key] for key in ('MAJOR', 'MINOR', 'BUILD', 'PATCH'))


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
