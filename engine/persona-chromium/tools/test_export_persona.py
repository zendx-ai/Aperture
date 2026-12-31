"""Tests for export-persona.py schema-v3 receipt generation and ADMISSION.json."""
from __future__ import annotations

import hashlib
import importlib.util
import json
from pathlib import Path
import tempfile
import unittest

HERE = Path(__file__).resolve().parent
SPEC = importlib.util.spec_from_file_location("export_persona", HERE / "export-persona.py")
MOD = importlib.util.module_from_spec(SPEC)
assert SPEC and SPEC.loader
SPEC.loader.exec_module(MOD)


class ExportPersonaTests(unittest.TestCase):
    def _make_bundle(self, root: Path, platform: str) -> Path:
        layout = MOD.PLATFORMS[platform]
        bundle = root / layout["bundle"]
        exec_rel = layout["executable"].removeprefix(layout["bundle"] + "/")
        exec_path = bundle / exec_rel
        exec_path.parent.mkdir(parents=True, exist_ok=True)
        exec_path.write_bytes(b"#!/bin/sh\necho ok\n")
        exec_path.chmod(0o755)
        return bundle

    def test_schema_v3_export_and_build_id_order(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            bundle = self._make_bundle(root, "darwin-amd64")
            recipe = root / "args.gn"
            recipe.write_text('is_debug = false\n')
            admission = HERE.parent / "ADMISSION.json"
            licenses = HERE.parents[1] / "licenses"
            out = root / "exported"
            result = MOD.export_persona_bundle(
                bundle_src=bundle,
                platform="darwin-amd64",
                version="150.0.7871.186",
                source_sha256="a" * 64,
                admission_path=admission,
                recipe_path=recipe,
                licenses_dir=licenses,
                output_dir=out,
            )
            receipt = json.loads((out / "build-receipt.json").read_text())
            self.assertEqual(receipt["schemaVersion"], 3)
            self.assertEqual(receipt["engine"], "aperture-persona-chromium")
            self.assertEqual(receipt["buildId"], result["buildId"])
            self.assertEqual(
                hashlib.sha256((out / "bundle-manifest.json").read_bytes()).hexdigest(),
                receipt["bundleManifestSha256"],
            )
            self.assertEqual(
                hashlib.sha256((out / "build-recipe.json").read_bytes()).hexdigest(),
                receipt["recipeSha256"],
            )
            self.assertEqual(
                hashlib.sha256((out / "license-manifest.json").read_bytes()).hexdigest(),
                receipt["licenseManifestSha256"],
            )
            # Re-verify exact Go struct field ordering for buildId.
            ident_json = (
                '{"schemaVersion":3,'
                '"engine":"aperture-persona-chromium",'
                '"version":"150.0.7871.186",'
                '"platform":"darwin-amd64",'
                '"executable":"Chromium.app/Contents/MacOS/Chromium",'
                '"bundle":"Chromium.app",'
                f'"bundleManifestSha256":"{receipt["bundleManifestSha256"]}",'
                f'"sourceSha256":"{receipt["sourceSha256"]}",'
                f'"patchSeriesSha256":"{receipt["patchSeriesSha256"]}",'
                f'"recipeSha256":"{receipt["recipeSha256"]}",'
                f'"licenseManifestSha256":"{receipt["licenseManifestSha256"]}"}}'
            )
            self.assertEqual(
                hashlib.sha256(ident_json.encode("utf-8")).hexdigest(),
                receipt["buildId"],
            )
            # Excluded upstream patches must be explicitly recorded.
            by_name = {p["name"]: p for p in receipt["patchManifest"]}
            self.assertEqual(by_name["130-humanized-input.patch"]["action"], "excluded")
            self.assertEqual(by_name["200-agent-and-humanized-input.patch"]["action"], "excluded")
            self.assertIn("230-aperture-input-coalescing.patch", by_name)
            self.assertIn("240-aperture-loopback-portscan-guard.patch", by_name)
            self.assertIn("250-aperture-canvas-toblob-coherence.patch", by_name)

            # Never overwrite an existing export directory.
            with self.assertRaises(ValueError):
                MOD.export_persona_bundle(
                    bundle_src=bundle,
                    platform="darwin-amd64",
                    version="150.0.7871.186",
                    source_sha256="a" * 64,
                    admission_path=admission,
                    recipe_path=recipe,
                    licenses_dir=licenses,
                    output_dir=out,
                )

    def test_admission_manifest_covers_all_required_fields_and_clears_cloak(self) -> None:
        admission = json.loads((HERE.parent / "ADMISSION.json").read_text())
        self.assertEqual(admission["schemaVersion"], 3)
        self.assertEqual(len(admission["patches"]), 41)
        for p in admission["patches"]:
            self.assertIn(p["action"], {"included", "modified", "excluded"})
            self.assertTrue(p["license"].strip())
            self.assertTrue(p["reason"].strip())
            if p["action"] != "excluded":
                self.assertTrue(MOD.is_sha256(p["sha256"]), f"missing digest for {p['name']}")
        # Verify owned patch digests match disk files.
        for name in (
            "230-aperture-input-coalescing.patch",
            "240-aperture-loopback-portscan-guard.patch",
            "250-aperture-canvas-toblob-coherence.patch",
        ):
            patch_path = HERE.parent / "patches" / name
            actual = hashlib.sha256(patch_path.read_bytes()).hexdigest()
            entry = next(p for p in admission["patches"] if p["name"] == name)
            self.assertEqual(entry["sha256"], actual)

    def test_rejects_invalid_version_and_escaping_symlink(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            bundle = self._make_bundle(root, "linux-amd64")
            self.assertEqual(MOD.PLATFORMS["linux-amd64"]["executable"], "chromium/chrome")
            self.assertEqual(MOD.PLATFORMS["windows-amd64"]["executable"], "Chromium/chrome.exe")
            (bundle / "escape").symlink_to("/etc/passwd")
            with self.assertRaises(ValueError):
                MOD.build_bundle_manifest(bundle)
            with self.assertRaises(ValueError):
                MOD.parse_version_major("not-a-version")


if __name__ == "__main__":
    unittest.main()
