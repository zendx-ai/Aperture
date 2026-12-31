#!/usr/bin/env python3
"""Export a schema-v3 persona-chromium bundle matching internal/browser/persona_chromium.go."""
from __future__ import annotations

import argparse
import hashlib
import json
import os
from pathlib import Path
import shutil
import stat
import sys
import tempfile

_ENGINE_TOOLS = str(Path(__file__).resolve().parents[2] / "tools")
if _ENGINE_TOOLS not in sys.path:
    sys.path.insert(0, _ENGINE_TOOLS)

import export_common  # noqa: E402

ENGINE_NAME = "aperture-persona-chromium"
SCHEMA_VERSION = 3

PLATFORMS = {
    "darwin-amd64": {
        "bundle": "Chromium.app",
        "executable": "Chromium.app/Contents/MacOS/Chromium",
    },
    "darwin-arm64": {
        "bundle": "Chromium.app",
        "executable": "Chromium.app/Contents/MacOS/Chromium",
    },
    "linux-amd64": {
        "bundle": "chromium",
        "executable": "chromium/chrome",
    },
    "windows-amd64": {
        "bundle": "Chromium",
        "executable": "Chromium/chrome.exe",
    },
}


def sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def sha256_file(path: Path) -> str:
    return export_common.digest(path)


def is_sha256(value: str) -> bool:
    return (
        isinstance(value, str)
        and len(value) == 64
        and all(c in "0123456789abcdef" for c in value)
    )


def parse_version_major(version: str) -> int:
    head = version.strip().split(".", 1)[0]
    if not head.isdigit() or int(head) <= 0:
        raise ValueError(f"invalid Chromium version: {version!r}")
    return int(head)


def build_bundle_manifest(bundle: Path) -> bytes:
    if not bundle.is_dir() or bundle.is_symlink():
        raise ValueError(f"bundle must be a regular directory: {bundle}")
    entries = []
    try:
        for rel, path, info in export_common.walk_bundle(bundle):
            if stat.S_ISLNK(info.st_mode):
                entries.append({"path": rel, "type": "symlink", "target": os.readlink(path)})
            else:
                entries.append(
                    {
                        "path": rel,
                        "type": "file",
                        "size": info.st_size,
                        "mode": stat.S_IMODE(info.st_mode),
                        "sha256": sha256_file(path),
                    }
                )
    except RuntimeError as exc:
        raise ValueError(str(exc)) from exc
    if not entries:
        raise ValueError("bundle contains no files")
    return (json.dumps(entries, sort_keys=True, separators=(",", ":")) + "\n").encode("utf-8")


def load_admission(admission_path: Path) -> tuple[list[dict], str]:
    raw = admission_path.read_bytes()
    doc = json.loads(raw.decode("utf-8"))
    patches = doc.get("patches")
    if not isinstance(patches, list) or not patches:
        raise ValueError("ADMISSION.json must contain a non-empty 'patches' list")
    manifest: list[dict] = []
    for entry in patches:
        name = str(entry.get("name", "")).strip()
        action = str(entry.get("action", "")).strip()
        lic = str(entry.get("license", "")).strip()
        reason = str(entry.get("reason", "")).strip()
        digest = entry.get("sha256", "")
        if not name or not lic or not reason:
            raise ValueError(f"incomplete ADMISSION entry: {entry!r}")
        if action not in {"included", "modified", "excluded"}:
            raise ValueError(f"invalid action for {name}: {action!r}")
        if digest and not is_sha256(digest):
            raise ValueError(f"invalid sha256 for {name}: {digest!r}")
        item = {"name": name, "action": action, "license": lic, "reason": reason}
        if digest:
            item["sha256"] = digest
        manifest.append(item)
    return manifest, sha256_bytes(raw)


def compute_build_id(identity: dict) -> str:
    # Must match Go's json.Marshal(personaChromiumIdentity) byte-for-byte:
    # struct field order preserved, compact separators, no trailing newline.
    ordered = {
        "schemaVersion": identity["schemaVersion"],
        "engine": identity["engine"],
        "version": identity["version"],
        "platform": identity["platform"],
        "executable": identity["executable"],
        "bundle": identity["bundle"],
        "bundleManifestSha256": identity["bundleManifestSha256"],
        "sourceSha256": identity["sourceSha256"],
        "patchSeriesSha256": identity["patchSeriesSha256"],
        "recipeSha256": identity["recipeSha256"],
        "licenseManifestSha256": identity["licenseManifestSha256"],
    }
    encoded = json.dumps(ordered, sort_keys=False, separators=(",", ":")).encode("utf-8")
    return sha256_bytes(encoded)


def build_license_manifest(licenses_dir: Path) -> bytes:
    records = []
    for name in (
        "CHROMIUM-LICENSE",
        "UNGOOGLED-CHROMIUM-LICENSE",
        "UNGOOGLED-MACOS-LICENSE",
        "CLEARCOTE-LICENSE",
    ):
        p = licenses_dir / name
        if p.is_file():
            records.append({"file": name, "sha256": sha256_file(p)})
    if not records:
        raise ValueError(f"no license texts found under {licenses_dir}")
    payload = {
        "schemaVersion": SCHEMA_VERSION,
        "engine": ENGINE_NAME,
        "licenses": records,
        "excluded": [
            {
                "component": "CloakBrowser binary",
                "reason": "Proprietary BINARY-LICENSE.md forbids redistribution, reverse engineering, and API/MCP exposure.",
            }
        ],
    }
    return (json.dumps(payload, indent=2) + "\n").encode("utf-8")


def export_persona_bundle(
    *,
    bundle_src: Path,
    platform: str,
    version: str,
    source_sha256: str,
    admission_path: Path,
    recipe_path: Path,
    licenses_dir: Path,
    output_dir: Path,
) -> dict:
    if platform not in PLATFORMS:
        raise ValueError(f"unsupported platform: {platform}")
    parse_version_major(version)
    if not is_sha256(source_sha256):
        raise ValueError("source_sha256 must be a lowercase 64-hex SHA-256 digest")
    if output_dir.exists() or output_dir.is_symlink():
        raise ValueError(f"output directory already exists: {output_dir}")

    layout = PLATFORMS[platform]
    expected_bundle_name = layout["bundle"]
    exec_rel = layout["executable"].removeprefix(expected_bundle_name + "/")
    if not (bundle_src / exec_rel).is_file():
        raise ValueError(f"missing executable {exec_rel} inside {bundle_src}")

    patch_manifest, patch_series_sha256 = load_admission(admission_path)
    recipe_raw = recipe_path.read_bytes()
    recipe_obj = {
        "schemaVersion": SCHEMA_VERSION,
        "engine": ENGINE_NAME,
        "platform": platform,
        "version": version,
        "recipeFile": recipe_path.name,
        "recipeSha256": sha256_bytes(recipe_raw),
        "gnArgs": recipe_raw.decode("utf-8", errors="replace"),
    }
    recipe_bytes = (json.dumps(recipe_obj, indent=2) + "\n").encode("utf-8")
    license_bytes = build_license_manifest(licenses_dir)

    output_dir.parent.mkdir(parents=True, exist_ok=True)
    staging = Path(tempfile.mkdtemp(prefix=f".{output_dir.name}-", dir=output_dir.parent))
    try:
        dst_bundle = staging / expected_bundle_name
        shutil.copytree(bundle_src, dst_bundle, symlinks=True)
        manifest_bytes = build_bundle_manifest(dst_bundle)

        manifest_sha = sha256_bytes(manifest_bytes)
        recipe_sha = sha256_bytes(recipe_bytes)
        license_sha = sha256_bytes(license_bytes)
        identity = {
            "schemaVersion": SCHEMA_VERSION,
            "engine": ENGINE_NAME,
            "version": version,
            "platform": platform,
            "executable": layout["executable"],
            "bundle": expected_bundle_name,
            "bundleManifestSha256": manifest_sha,
            "sourceSha256": source_sha256,
            "patchSeriesSha256": patch_series_sha256,
            "recipeSha256": recipe_sha,
            "licenseManifestSha256": license_sha,
        }
        build_id = compute_build_id(identity)
        receipt = {
            **identity,
            "buildId": build_id,
            "patchManifest": patch_manifest,
        }
        (staging / "bundle-manifest.json").write_bytes(manifest_bytes)
        (staging / "build-recipe.json").write_bytes(recipe_bytes)
        (staging / "license-manifest.json").write_bytes(license_bytes)
        (staging / "build-receipt.json").write_bytes(
            (json.dumps(receipt, indent=2) + "\n").encode("utf-8")
        )
        if sys.platform == "darwin":
            export_common.publish_exclusive(staging, output_dir)
        else:
            os.rename(staging, output_dir)
        return {
            "outputDir": str(output_dir),
            "buildId": build_id,
            "version": version,
            "platform": platform,
            "bundleManifestSha256": manifest_sha,
            "patchSeriesSha256": patch_series_sha256,
            "recipeSha256": recipe_sha,
            "licenseManifestSha256": license_sha,
        }
    finally:
        if staging.exists():
            shutil.rmtree(staging)


def main() -> None:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--bundle", type=Path, required=True, help="Path to built platform bundle")
    parser.add_argument("--platform", choices=sorted(PLATFORMS), required=True)
    parser.add_argument("--version", required=True, help="Exact Chromium version string")
    parser.add_argument("--source-sha256", required=True, help="SHA-256 of pinned Chromium source archive")
    parser.add_argument("--admission", type=Path, required=True, help="Path to ADMISSION.json")
    parser.add_argument("--recipe", type=Path, required=True, help="Path to GN args/recipe file")
    parser.add_argument(
        "--licenses-dir",
        type=Path,
        default=Path(__file__).resolve().parents[2] / "licenses",
        help="Directory holding license texts",
    )
    parser.add_argument("--output", type=Path, required=True, help="New export directory")
    args = parser.parse_args()
    result = export_persona_bundle(
        bundle_src=args.bundle.resolve(strict=True),
        platform=args.platform,
        version=args.version,
        source_sha256=args.source_sha256,
        admission_path=args.admission.resolve(strict=True),
        recipe_path=args.recipe.resolve(strict=True),
        licenses_dir=args.licenses_dir.resolve(strict=True),
        output_dir=args.output.absolute(),
    )
    print(json.dumps(result))


if __name__ == "__main__":
    try:
        main()
    except (OSError, RuntimeError, ValueError, KeyError) as error:
        print(str(error), file=sys.stderr)
        raise SystemExit(1)
