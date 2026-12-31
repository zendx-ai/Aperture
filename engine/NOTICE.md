# Source-built engine source and license notices

`persona-chromium` is built from the official Chromium 150.0.7871.186 source archive, pinned ungoogled Chromium changes, the required macOS platform build patches, the admitted Clearcote patches and Aperture's own patches. [ADMISSION.json](persona-chromium/ADMISSION.json) lists every patch with its license and hash. Exact inputs and hashes are recorded in [inputs.macos-x64.json](inputs.macos-x64.json); the build procedure is in [BUILDING.md](BUILDING.md).

## Incorporated source

| Material | Pinned source | License record |
| --- | --- | --- |
| Chromium | [Official 150.0.7871.186 source archive](https://commondatastorage.googleapis.com/chromium-browser-official/chromium-150.0.7871.186-lite.tar.xz) | [Chromium BSD-style license](licenses/CHROMIUM-LICENSE); retain upstream third-party credits |
| ungoogled Chromium base patches | [fd0378e4f20fa09e21b09beca71573d435d787cf](https://github.com/ungoogled-software/ungoogled-chromium/tree/fd0378e4f20fa09e21b09beca71573d435d787cf) | [BSD 3-Clause license](licenses/UNGOOGLED-CHROMIUM-LICENSE) |
| ungoogled Chromium macOS platform patches | [eac6746277461b4f4a747340ad11910ddcfa9120](https://github.com/ungoogled-software/ungoogled-chromium-macos/tree/eac6746277461b4f4a747340ad11910ddcfa9120) | [BSD 3-Clause license](licenses/UNGOOGLED-MACOS-LICENSE) |
| Aperture Canvas text privacy change | [Owned patch](persona-chromium/patches/001-aperture-canvas-text-invariant.patch), SHA-256 `33f01a111bb7178dd4cd3f9271227e46b5649f94486b6652cc386c6cdbb7a306` | The patch modifies Chromium files under their preserved BSD-style headers |

The exporter embeds `Contents/Resources/ApertureThirdPartyNotices.txt` in the copied app before signing. It contains the three exact top-level license texts above, pinned source/patch references and a `chrome://credits` pointer, with no repository-relative Markdown links. Chromium's generated dependency-specific credits must also remain in distributed bundles. A full dependency license and release audit remains a separate release gate.

## Build tools

The pinned macOS recipe uses LLVM 22.1.0, Rust nightly 2026-04-09, bindgen 0.72.1, Node 24.12.0, esbuild 0.25.1 and Ninja 1.13.2. Their download hashes are in the input manifest or the pinned upstream toolchain/package manifests. Xcode 26.3, macOS SDK 26.2 and Metal toolchain 17C7003j are supplied by the installed Apple developer tools. Build-tool downloads and caches are not part of Aperture's source checkout or the exported browser bundle.

Each exported engine includes a build receipt and a manifest covering every signed app file and symlink, including the framework binary. The receipt records verified archive hashes, pinned tooling commits and tracked-file checks, the owned Canvas patch reverse-check, configuration and signed-bundle measurements. The intended upstream patch sequence is separately labeled `declaredRecipePatches`; `sourceChecks` states that complete upstream application and additional source edits were not independently audited by the exporter. Build fixes must remain explicit patches with their application/review evidence. The receipt does not replace the [real rendering contracts](tests/README.md).
