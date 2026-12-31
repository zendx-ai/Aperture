# Source-built Chromium engine

This directory owns the build inputs, tools and rendering tests for **`persona-chromium`**, Aperture's source-built engine. Its patches, admission record and exporter live in [persona-chromium](persona-chromium/README.md). The downloaded Linux fingerprint worker remains in `docker/`.

The engine builds on Chromium **150.0.7871.186** with pinned ungoogled Chromium and macOS platform patches. Follow the [build recipe](BUILDING.md) and retain the [source notices](NOTICE.md). The [input manifest](inputs.macos-x64.json) records exact source and toolchain revisions. Only Intel macOS has a completed build.

## Install a completed build

An export contains `Chromium.app`, `bundle-manifest.json`, `build-receipt.json`, `build-recipe.json` and `license-manifest.json`. Install it into the workspace used by the running service:

```sh
npm run setup:persona-chromium -- '/absolute/path/to/build-export'
```

For another workspace, set `APERTURE_DATA_DIR` to its private data directory. The desktop app's Settings page generates the command with its executable and workspace path. Installation verifies the full bundle before making it current; a failed install preserves existing builds. The installer rejects a build for another host.

Select **Persona Chromium** for a new profile. The first launch pins the installed build inside the profile. Keep that build when updating: a saved profile or restored checkpoint requires the same one. A checkpoint does not include the engine itself. `APERTURE_CHROMIUM_PATH` cannot substitute an ordinary browser.

## Keychain access on macOS

The engine encrypts cookies with the **Chromium Safe Storage** entry in your login keychain. The local build has no developer signature, so macOS asks for your password on first use. Choose **Always Allow**; **Allow** covers one request only. A rebuilt engine asks again. Until you answer, launches and cookie exports wait and can time out.

## Scope and verification

Run `npm run test:engine-tools` with Python 3.14 or later to check the shared build helpers, and `python3 -m unittest discover -s engine/persona-chromium/tools -p 'test_*.py'` for the exporter.

The independent contracts in [tests](tests/README.md) exercise normal browser APIs and decode PNG exports outside the target browser. They are functional rendering tests, not anti-bot acceptance tests. Earlier [rendering evidence](../docs/rendering-validation.md) covers the retired `native-fingerprint` engine, which used the same Canvas text patch ([ADR 0022](../docs/adr/0022-retire-native-fingerprint.md)).

Never commit downloaded source archives, toolchains, build trees, compiled engines, browser profiles or generated evidence. Build caches live outside the repository under `~/.cache/`.
