# Native Chromium rendering build

This directory owns the source recipe and tests for **Native Chromium · Canvas privacy**. The Intel macOS source build and rendering validation completed on 2026-10-04. Its verified export is ready for local installation. A separate Apple Silicon cross-build and exporter are in progress; they do not yet establish Apple Silicon runtime qualification. The downloaded Linux fingerprint worker remains in `docker/`.

The validated build is Chromium **150.0.7871.186** with pinned ungoogled/macOS platform patches and one small owned Canvas text patch. It passed 5,278 rendering checks across 12 headless and headed launches using the actual AMD Radeon RX 6800 XT through ANGLE Metal.

Follow the [pinned build recipe](BUILDING.md) and retain the [source notices](NOTICE.md). The [input manifest](inputs.macos-x64.json) records exact source, patch and toolchain revisions.

The Intel and ARM64 exporters share verification, staging, notices, ad-hoc signing, manifest generation and exclusive atomic publication. The original Intel export keeps its version 1 receipt. Both the [separate Intel release configuration](BUILDING.md#optional-intel-release-configuration) and the Apple Silicon configuration use a version 2 receipt. Choose a new export directory outside the resolved private build root; an existing destination is preserved even if it appears during packaging. See [packaging instructions](BUILDING.md#package-and-verify).

The profile seed varies the actual Canvas text drawing by a bounded fraction of a pixel. TextMetrics, non-text drawing, image readback/encoding and WebGL keep native behavior. This gives all reads of the same backing image the same pixels. The browser uses the host graphics device rather than claiming a different GPU.

## Install a completed build

The validated Intel export contains `Chromium.app`, `bundle-manifest.json` and `build-receipt.json`. New platform exports add `build-recipe.json` and a versioned receipt. Install an export built for the actual host into the workspace used by the running service:

```sh
npm run setup:native-fingerprint -- '/absolute/path/to/build-export'
```

For another workspace, set `APERTURE_DATA_DIR` to its private data directory. The desktop app's Settings page generates the command with its executable and workspace path. Installation verifies the full app bundle before making it current; a failed install preserves existing builds.

Refresh Engines, then select **Native Chromium · Canvas privacy** for a new profile. Its **Canvas text seed** controls the supported variation. Existing Linux and ordinary Chromium profiles keep their engine selection. Only the Intel macOS candidate has completed local runtime and rendering checks so far. The installer rejects a build targeting another host; it cannot qualify an untested platform by copying its artifact.

The first launch pins the installed build inside the profile. Keep that build when updating: restarting a saved profile or restoring its checkpoint requires the same build. A checkpoint preserves the pin and browser state; it does not include the separately installed engine. `APERTURE_CHROMIUM_PATH` cannot substitute an ordinary browser for this engine.

For an unpinned Intel profile, Aperture selects the installed version 2 default (`current.darwin-amd64`) before the older `current` pointer. Installing an older version 1 export leaves the version 2 pointer in place. Use separate private workspaces to compare them. The release configuration needs its own rendering and installation evidence.

Saved profiles show the availability of their own pinned build. If a newer default build is missing, a profile with a healthy older pin can still start. New profiles require a working default. Opening the workspace or editing a profile does not create a build pin.

## Scope and verification

Run `npm run test:engine-tools` with Python 3.14 or later to check the exporter fixtures, Intel byte-stability goldens and shared v2 identity vector. See [tool verification](BUILDING.md#check-the-exporter-tools) for the scope and zero-test failure behavior.

The independent contracts in `tests/` exercise normal browser APIs and decode PNG exports outside the target browser. The validated configurations were unseeded, seed `1000` and seed `1001`, each over two launches in both display modes. They verified stable profile text variation, native TextMetrics, Canvas readback/export consistency and hardware WebGL1/WebGL2, including float readback. See the [build results](BUILDING.md#validated-local-build) and [rendering evidence](../docs/rendering-validation.md) for their exact scope. They are functional rendering tests, not anti-bot acceptance tests. WebGPU rendering and other operating systems, architectures, GPUs and fonts were not exercised. See [the architecture decision](../docs/adr/0002-native-canvas-rendering.md) for the scope and trade-off.

Never commit downloaded source archives, toolchains, build trees, compiled engines, browser profiles or generated evidence. Build caches live outside the repository under `~/.cache/aperture-native-rendering/`; `.scratch/native-rendering-engine` is an ignored convenience symlink.
