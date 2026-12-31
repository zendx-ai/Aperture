# Aperture `persona-chromium` engine recipe

`persona-chromium` is Aperture's Chromium-only (100% CDP, no Gecko/Firefox) owned-source persona engine recipe. It builds on pinned Chromium 150 (`150.0.7871.186`), ungoogled Chromium base/platform patches, admitted BSD 3-Clause Clearcote patches tracked individually in [ADMISSION.json](ADMISSION.json), and Aperture's own C++ patches under `patches/`.

## Architecture & separation of concerns

- **Aperture Go runtime owns:** session orchestration, profile/persona storage (`internal/persona/`), proxy exit verification (`--webrtc-ip` only when a fresh route check matches `ExpectedProxyIP`), `motorPersona` trajectory generation, `naturalRhythm`, challenge solving, leases, Proposals/Receipts, and `FieldOwner` single-writer CDP guards.
- **`persona-chromium` C++ engine owns:** deterministic draw-time canvas text invariance (`001-aperture-canvas-text-invariant.patch`), persona/hardware/font/media/WebGL/WebGPU/TLS identity coherence (admitted Clearcote series), single-RTT mouse-move batch injection (`230-aperture-input-coalescing.patch`), and blocking public non-loopback origins from probing loopback ports (`240-aperture-loopback-portscan-guard.patch`).
- **Excluded upstream patches:** `130-humanized-input.patch` (would double-humanize Aperture's `motorPersona` trajectories) and `200-agent-and-humanized-input.patch` (embeds an untrusted in-browser LLM agent). Proprietary CloakBrowser binaries are excluded due to `BINARY-LICENSE.md` restrictions.

## Rebase policy

Track Chromium Extended Stable majors only. When rebasing onto a new Extended Stable major:
1. Update the pinned source SHA-256 and `inputs` metadata; never advertise a Chrome major version the binary is not built from (`persona.Lint` blocks `MAJOR_MISMATCH`).
2. Re-apply `ADMISSION.json` entries in series order with `patch -p1 --fuzz=0 --batch` against a clean checkout; keep each finished build tree unchanged.
3. Recompute SHA-256 digests in `ADMISSION.json` and run `python3 -m unittest discover -s engine/persona-chromium/tools -p 'test_*.py'`.
4. Pass both `engine/tests/coherence.mjs --persona-chromium` (Tier-1 rendering & coherence gate) and `engine/tests/run.mjs` before exporting a schema-v3 release.

## Patch dry-run verification (read-only)

```sh
patch --dry-run -p1 --fuzz=0 -d "$CHROMIUM_SRC" < engine/persona-chromium/patches/230-aperture-input-coalescing.patch
patch --dry-run -p1 --fuzz=0 -d "$CHROMIUM_SRC" < engine/persona-chromium/patches/240-aperture-loopback-portscan-guard.patch
```

## Exporting & installing schema-v3 bundles

`tools/export-persona.py` produces a tamper-evident schema-v3 export containing `build-receipt.json`, `bundle-manifest.json`, `build-recipe.json`, `license-manifest.json`, and the signed platform bundle (`Chromium.app` on macOS, `chrome-linux64` on Linux, `chrome-win64` on Windows):

```sh
python3 engine/persona-chromium/tools/export-persona.py \
  --bundle /path/to/Chromium.app \
  --platform darwin-amd64 \
  --version 150.0.7871.186 \
  --source-sha256 "$SOURCE_SHA256" \
  --admission engine/persona-chromium/ADMISSION.json \
  --recipe /path/to/args.gn \
  --output /path/to/export-dir
```

Install the verified bundle into Aperture's private workspace:

```sh
aperture setup-persona-chromium /path/to/export-dir
```

Note on network-service forwarding: when integrating `240-aperture-loopback-portscan-guard.patch` into the full series, forward `--aperture-allow-loopback-origin` in `utility_process_host.cc` `kSwitchNames[]` alongside the switches from `000-fingerprint-switches.patch`.

## Platform availability

Availability in `EngineDescriptor` reflects whether a verified schema-v3 build is installed on the host. No host ships a fabricated binary; Windows/Linux/macOS builds must be compiled and verified on their target build hosts.

## License separation

Every admitted upstream patch retains its BSD 3-Clause attribution in [../licenses/CLEARCOTE-LICENSE](../licenses/CLEARCOTE-LICENSE). Chromium and ungoogled-chromium licenses live in `engine/licenses/`. `license-manifest.json` records every license text bundled with an export, and `THIRD_PARTY_NOTICES.md` documents the Clearcote provenance and CloakBrowser exclusion.
