#!/usr/bin/env python3
"""Read-only Windows Chromium prerequisite check; never downloads or builds."""
import argparse
import json
import os
from pathlib import Path
import re
import sys

from export_common import chromium_version

VERSION = "150.0.7871.186"
TOOLCHAIN_HASH = "e66617bc68"
SDK_DIRECTORY_VERSION = "10.0.26100.0"


class SourceMismatch(ValueError):
    pass


def check(source):
    actual = chromium_version(source)
    if actual != VERSION:
        raise SourceMismatch("Chromium source version differs from the reviewed Windows prerequisites")
    config = (source / "build/vs_toolchain.py").read_text()
    for key, expected in (("TOOLCHAIN_HASH", TOOLCHAIN_HASH),
                          ("SDK_VERSION", SDK_DIRECTORY_VERSION)):
        found = re.search(r"^" + key + r"\s*=\s*['\"]([^'\"]+)['\"]", config, re.MULTILINE)
        if found is None or found.group(1) != expected:
            raise SourceMismatch(key + " differs from the reviewed Windows prerequisites")

    metadata = source / "build/win_toolchain.json"
    if not metadata.is_file():
        raise ValueError("prepared VS/Windows SDK metadata build/win_toolchain.json is absent. "
                         "Package an installed Visual Studio 2026 + SDK 10.0.26100.7705 on Windows "
                         "using depot_tools/win_toolchain/package_from_installed.py, then provision "
                         "that package through the pinned upstream win_cross.md route")
    data = json.loads(metadata.read_text())
    if data.get("version") != "2026":
        raise ValueError("prepared toolchain must declare Visual Studio 2026")
    paths = {}
    for key in ("path", "win_sdk"):
        value = data.get(key)
        if not isinstance(value, str) or not value or not Path(value).is_absolute():
            raise ValueError("prepared toolchain requires an absolute " + key)
        paths[key] = Path(value)
    if (paths["path"] / "VS_VERSION").read_text().strip() != "2026":
        raise ValueError("prepared toolchain VS_VERSION disagrees with its metadata")
    mapped_hash = os.environ.get("GYP_MSVS_HASH_" + TOOLCHAIN_HASH, TOOLCHAIN_HASH)
    if not re.fullmatch(r"[a-f0-9]{10,40}", mapped_hash):
        raise ValueError("mapped Windows toolchain package identity is invalid")
    if paths["path"].name != mapped_hash:
        raise ValueError("prepared toolchain directory differs from the pinned/mapped package identity")

    # These are input presence checks, not executable/toolchain provenance proof.
    requirements = [
        (paths["path"], "VC", True),
        (paths["path"], "DIA SDK/bin/amd64/msdia140.dll", False),
        (paths["path"], "sys64", True),
        (paths["win_sdk"], "Include/" + SDK_DIRECTORY_VERSION + "/um/Windows.h", False),
        (paths["win_sdk"], "Include/" + SDK_DIRECTORY_VERSION + "/ucrt", True),
        (paths["win_sdk"], "Lib/" + SDK_DIRECTORY_VERSION + "/um/x64/kernel32.lib", False),
        (paths["win_sdk"], "Lib/" + SDK_DIRECTORY_VERSION + "/ucrt/x64/ucrt.lib", False),
        (paths["win_sdk"], "bin/" + SDK_DIRECTORY_VERSION + "/x64/rc.exe", False),
        (paths["win_sdk"], "bin/SetEnv.x64.json", False),
        (paths["win_sdk"], "Debuggers/x64/dbghelp.dll", False),
    ]
    for root, relative, directory in requirements:
        path = root / relative
        if not (path.is_dir() if directory else path.is_file() and path.stat().st_size > 0):
            raise ValueError("prepared Windows toolchain input is missing or empty: " + relative)
    return {
        "status": "INPUT_PATHS_PRESENT", "target": "windows-amd64", "chromium": VERSION,
        "upstreamToolchainHash": TOOLCHAIN_HASH, "mappedToolchainHash": mapped_hash,
        "visualStudioDeclared": "2026", "sdkRequired": "10.0.26100.7705",
        "sdkDirectoryVersion": SDK_DIRECTORY_VERSION, "debuggingToolsRequired": ">=10.0.26100.3323",
        "limits": "Input presence only: package integrity, effective tool versions, GN generation, "
                  "Chromium compilation, runtime, rendering, installation and distribution remain unverified. "
                  "No recipe or receipt is generated.",
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source", type=Path, help="private pinned Chromium src directory")
    args = parser.parse_args()
    try:
        result = check(args.source.resolve())
    except SourceMismatch as error:
        print("BLOCKED(source): Windows Chromium prerequisites: " + str(error), file=sys.stderr)
        return 2
    except (OSError, ValueError, KeyError, TypeError) as error:
        print("BLOCKED(external): Windows Chromium prerequisites: " + str(error), file=sys.stderr)
        return 2
    print(json.dumps(result, indent=2))
    return 0


if __name__ == "__main__":
    sys.exit(main())
