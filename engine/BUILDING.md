# Native Chromium with Canvas text privacy: build recipe

This source recipe covers Intel macOS and an Apple Silicon cross-build of Chromium **150.0.7871.186**. It contains ungoogled Chromium, the required ungoogled macOS build patches, and Aperture's independent two-file Canvas text patch. The completed runtime validation below covers Intel macOS; Apple Silicon runtime qualification remains pending.

This document records the final effective steps. The first Intel macOS build completed on 2026-10-04, passed the public no-work build check, and exported a complete app with an ad-hoc signature and verified bundle manifest. Its rendering contracts passed in both headless and headed mode; this local validation does not provide commercial notarization or external-platform acceptance.

## Validated local build

The validated export's manifest SHA-256 is `c504eb5ff4a2b2232ef83bc05dbfb4ce43fedf39f0e2c1a959c7a6f5cf67bf81`, covering all 474 bundle entries. The [rendering contracts](tests/README.md) ran each configuration twice at one fixture origin:

| Configuration | Headless checks | Headed checks |
| --- | ---: | ---: |
| Unseeded | 824 passed | 824 passed |
| Seed `1000`, compared with unseeded | 905 passed | 905 passed |
| Seed `1001`, compared with unseeded and seed `1000` | 910 passed | 910 passed |

All 5,278 checks passed across 12 browser launches. The actual AMD Radeon RX 6800 XT rendered through ANGLE Metal. WebGL1 and WebGL2 float readback was supported in all 96 recorded context/version samples, with no unsupported branch reported. Canvas text hashes differed between the selected seeds and remained stable across restarts; native TextMetrics, non-text readback, PNG exports and WebGL comparisons passed. The transform checks stayed within their documented raster bounds.

These results cover this Intel macOS host, installed fonts and GPU. WebGPU rendering, other hardware and external-platform acceptance require separate evidence. Keep raw reports in the private build tree; see the [rendering evidence](../docs/rendering-validation.md) for the maintained validation record.

## Inputs

[inputs.macos-x64.json](inputs.macos-x64.json) records the URLs, hashes and repository commits in machine-readable form. Preserve the [license notices](NOTICE.md). Set `APERTURE_REPO` to the checkout containing this guide before using the commands below.

| Input | Pin |
| --- | --- |
| Official Chromium lite source | `150.0.7871.186`; SHA-256 `4ff4b64971c8097631a4f17d2f7fb050e8ede62b1b3c0f1ef0a1fffcac11bbb7`; 1,668,536,212 bytes |
| ungoogled Chromium | tag `150.0.7871.186-1`; commit `fd0378e4f20fa09e21b09beca71573d435d787cf` |
| ungoogled Chromium macOS tooling | tag `150.0.7871.46-1.1`; commit `eac6746277461b4f4a747340ad11910ddcfa9120` |
| Aperture Canvas text patch | [the owned Canvas patch](patches/0001-canvas-text-privacy.patch); SHA-256 `33f01a111bb7178dd4cd3f9271227e46b5649f94486b6652cc386c6cdbb7a306` |
| LLVM | `22.1.0-x86-64`; SHA-512 from the pinned macOS `downloads-x86-64.ini` |
| Node | `24.12.0-darwin-x64`; SHA-512 from the same pinned manifest |
| Rust | nightly `2026-04-09`, rustc `1.96.0-nightly (900485642 2026-04-08)`; SHA-256 `de447019e51d8b215f53b4c38b9226d42af6d098f767930cea626808fd7a1712` |
| bindgen | source commit `d874de8d646d9b8a3e7ba2db2bcd52f2fba8f1f5` (`0.72.1`), built locally by Chromium's macOS-patched build script |
| esbuild | Darwin x64 `0.25.1`, verified with Chromium DevTools' package-lock integrity |
| Ninja | `1.13.2` in the private Python virtual environment |
| Local SDK | Xcode `26.3` (`17C529`), macOS SDK `26.2`, Metal toolchain `17C7003j` |

Sources and platform patches retain their upstream licenses. Do not distribute build caches, profile state or unreviewed experimental patches.

## Prepare a new private tree

Use a new empty working directory **outside any npm workspace and any ancestor containing `node_modules`**. This first build ultimately uses `~/.cache/aperture-native-rendering/150.0.7871.186/build/native`; the repo scratch path is only a convenience symlink. Chromium's TypeScript tools can otherwise resolve unrelated ancestor type packages and fail. Keep the supplied vendored Node input set: adding the package-lock's omitted transitive `@types/estree` package did not fix that resolution issue, while isolating the untouched inputs did. The commands below use `APERTURE_ENGINE_BUILD` to represent its absolute path; they do not change `HOME` or system developer-tool selection. This build uses Python 3.14.6. Verify `PYTHON_CPU_COUNT=4 python3 -c "import multiprocessing; print(multiprocessing.cpu_count())"` prints `4` before compiling. The supported override prevents Blink generators from each spawning 64 workers; older Python interpreters can ignore it.

1. Create `downloads`, `tooling`, `logs`, `cache/tmp` and `src` inside that directory. Put `*` in its local `.gitignore` so generated assets cannot be added accidentally.
2. Clone the two pinned repositories into `tooling/ungoogled-chromium` and `tooling/ungoogled-chromium-macos`. Verify both resolved commit IDs against the table before applying their contents.
3. Download the official archive from `https://commondatastorage.googleapis.com/chromium-browser-official/chromium-150.0.7871.186-lite.tar.xz`. Verify its size and SHA-256, then extract with `tar -xJf <archive> -C <src> --strip-components=1`.
4. Create a private Python virtual environment and install `ninja==1.13.2`, `PySocks==1.7.1` and `httplib2==0.32.0`. Keep that environment on the build process's local `PATH`.
5. Run `utils/prune_binaries.py <src> <core>/pruning.list` on the extracted source. Complete pruning before installing any toolchain binaries.
6. Run the pinned core `utils/downloads.py retrieve` with the pinned macOS `downloads-x86-64.ini`. It verifies the LLVM and Node SHA-512 values. Also verify the Rust archive against its pinned SHA-256 above. Create each manifest `output_path` and run `utils/downloads.py unpack` into the already-pruned source tree. The official archive does not contain these precompiled tools.
7. Apply the core patches in `patches/series`, then the complete macOS `patches/series`, using [apply-series.py](tools/apply-series.py). It performs a dry-run and requires `--fuzz=0` before each mutation. To resume, use `--start-at` with an entry in the effective series after any `--skip` options. Unknown or skipped starting entries fail before any patch runs. Do not apply the Windows overlay or any Clearcote patch.
8. Run the core `utils/domain_substitution.py apply` with the pinned `domain_regex.list` and `domain_substitution.list`.
9. Verify and apply the owned Canvas patch with `patch -p1 --batch --forward --fuzz=0`. Verify it reverse-applies cleanly with `--dry-run --reverse` before building.
10. Complete the Rust layout as in the pinned macOS retrieval script: `bin/rustc`, `bin/cargo` and `bin/rustfmt` point to their extracted component binaries; `rustc/lib/rustlib/x86_64-apple-darwin/lib` points to the matching `rust-std` directory; `rustfmt-preview/lib` points to `rustc/lib`. Add an `install_name_tool` link to the LLVM bundle's `llvm-install-name-tool`.
11. Install the exact esbuild 0.25.1 Darwin x64 binary under `third_party/devtools-frontend/src/third_party/esbuild/esbuild`. Verify the package archive's SHA-512 against `node_modules/@esbuild/darwin-x64` in Chromium's DevTools `package-lock.json`, then extract `package/bin/esbuild` and retain mode0755. This binary is a build input only.
12. Confirm `xcrun metal -v` works. If Xcode lacks its optional Metal component, Apple's supported `xcodebuild -downloadComponent MetalToolchain -exportPath <private-download-path>` obtains it. Apple's command also caches/mounts the component in its normal system/user asset locations even when an export path is supplied; it does not edit the project's Xcode settings.

## Configure and compile

Set the checkout and private build paths, then configure from `src`:

```sh
APERTURE_REPO="/absolute/path/to/fingerprint-borwser"
APERTURE_ENGINE_BUILD="$HOME/.cache/aperture-native-rendering/150.0.7871.186/build/native"
export PATH="$APERTURE_ENGINE_BUILD/tooling/venv/bin:$APERTURE_ENGINE_BUILD/src/third_party/llvm-build/Release+Asserts/bin:$PATH"
export PYTHON_CPU_COUNT=4
cd "$APERTURE_ENGINE_BUILD/src"
mkdir -p out/Default
CC=/usr/bin/clang CXX=/usr/bin/clang++ python3 tools/gn/bootstrap/bootstrap.py \
  -o out/Default/gn -j 24 --skip-generate-buildfiles
python3 tools/rust/build_bindgen.py --skip-test
cp "$APERTURE_REPO/engine/args.macos-x64.gn" out/Default/args.gn
out/Default/gn gen out/Default --fail-on-unused-args
ulimit -n 65536
"$APERTURE_REPO/engine/tools/compile-macos.sh" "$APERTURE_ENGINE_BUILD"
```

GN itself uses the installed Xcode compiler because that driver automatically finds the installed SDK. Browser compilation uses the pinned LLVM 22 bundle selected by the macOS patches. [args.macos-x64.gn](args.macos-x64.gn) records the final complete configuration: macOS x64, system Xcode, non-official non-component build, no PGO, no remote execution, no ThinLTO and no debug symbols. Optional precompiled headers are disabled because LLVM 22 treats Chromium150's module-name flag on PCH input as a C++ module interface. It preserves native GPU rendering rather than forcing SwiftShader.

[compile-macos.sh](tools/compile-macos.sh) takes the private build root as its first argument and runs the final Ninja step with private temporary files, 32 Ninja jobs by default and a 4-worker cap for each Python process pool, a process-local file limit and a process-scoped sleep assertion. Set `APERTURE_NINJA_JOBS` to a positive integer to match available CPU and memory; the first build varied its outer concurrency with measured resource pressure. The outer Ninja limit does not constrain a generator's internal process pool; both limits are required on this host. It can resume a failed build after the concrete error is fixed. Build fixes must be captured as explicit patches before they enter the final receipt.

## Optional Intel release configuration

Use this separate output to test the normal release setting for Chromium's development assertions. The original Intel recipe is a non-official build. Its upstream GN defaults include always-on and expensive debug assertions. The [Intel override](release.macos-x64.gn) turns off `dcheck_always_on`, which also turns off the inherited expensive debug assertions on this source revision. It leaves the existing Canvas patch, sandbox configuration, source, toolchain, original Intel export and Apple Silicon recipe unchanged.

Start from the prepared Intel tree with the same environment and GN executable as above. Use a new output directory. Keep the separator newline so the combined arguments match the reviewed digest.

```sh
cd "$APERTURE_ENGINE_BUILD/src"
mkdir -m 700 out/ReleaseIntel
{
  cat "$APERTURE_REPO/engine/args.macos-x64.gn"
  printf '\n'
  cat "$APERTURE_REPO/engine/release.macos-x64.gn"
} > out/ReleaseIntel/args.gn
out/Default/gn gen out/ReleaseIntel --fail-on-unused-args
APERTURE_BUILD_OUTPUT=out/ReleaseIntel \
  "$APERTURE_REPO/engine/tools/compile-macos.sh" "$APERTURE_ENGINE_BUILD"
python3 "$APERTURE_REPO/engine/tools/export-macos.py" --release-build \
  "$APERTURE_ENGINE_BUILD" "$APERTURE_ENGINE_BUILD/../export-release-intel"
```

Expected combined GN argument SHA-256 is `aeedf91ffe4a9b1fc797ec9ecb2657976676ad5c717c4dc8409ae506722c7cb7`. The version 2 receipt binds the build ID to both the bundle and the complete recipe. Install into a separate private workspace for testing. Run the [rendering checks](tests/README.md), the installed-engine tests and the [browser workloads](../docs/agent-benchmarks.md) for these exact bytes before relying on a performance or rendering claim. This local configuration has no Apple distribution signature or automatic upgrade path.

## Cross-build for Apple Silicon on Intel macOS

Chromium's pinned `src/docs/mac_arm64.md` supports cross-building on an Intel Mac with `target_cpu = "arm64"`. Use the same patched source, Xcode SDK, host LLVM, Node, Rust compiler and esbuild inputs as the Intel build. Keep the separate [ARM64 arguments](args.macos-arm64.gn) and [input manifest](inputs.macos-arm64.json); the GN arguments differ from Intel only in `target_cpu`. This recipe creates a separate `out/Arm64` and preserves `out/Default` and the existing Intel export.

The host Rust package contains only the Intel standard library. Download the official matching `rust-std-nightly-aarch64-apple-darwin.tar.xz` component from the ARM64 manifest's dated URL. Verify SHA-256 `6209ba4c0985fb88a9fab6213c14de3b909993acfa8a10522fb281a17b5b659f` against both the pinned manifest and the official nightly channel manifest. Its version must match the host compiler: `1.96.0-nightly (900485642 2026-04-08)`. Extract it privately and link its `rust-std-aarch64-apple-darwin/lib/rustlib/aarch64-apple-darwin` directory at `src/third_party/rust-toolchain/rustc/lib/rustlib/aarch64-apple-darwin`; preserve the existing Intel library and compiler. Do not install an ARM64 host compiler into the Intel toolchain.

After this prerequisite passes, configure and build:

```sh
cd "$APERTURE_ENGINE_BUILD/src"
mkdir -p out/Arm64
cp "$APERTURE_REPO/engine/args.macos-arm64.gn" out/Arm64/args.gn
out/Default/gn gen out/Arm64 --fail-on-unused-args
APERTURE_BUILD_OUTPUT=out/Arm64 APERTURE_NINJA_JOBS=16 \
  "$APERTURE_REPO/engine/tools/compile-macos.sh" "$APERTURE_ENGINE_BUILD"
```

`APERTURE_BUILD_OUTPUT` defaults to `out/Default` and accepts only `out/<name>` with letters, digits, underscores or hyphens; absolute paths and traversal are rejected. Begin with 16 Ninja jobs and the wrapper's required 4-worker Python cap. Resume with the same command after an interrupted build. A completed build must identify the app executable, framework and helpers as ARM64 with `file` or `lipo -archs`. Cross-compilation on Intel does not establish Apple Silicon runtime or rendering qualification. After a complete build, use the separate [ARM64 exporter](tools/export-macos-arm64.py) with a fresh output directory outside the private build tree:

```sh
python3 "$APERTURE_REPO/engine/tools/export-macos-arm64.py" \
  "$APERTURE_ENGINE_BUILD" "/absolute/private/output/aperture-arm64-export"
```

The ARM exporter emits a schema-v2 recipe, receipt and complete signed app without changing the Intel export. It verifies the effective target Rust standard-library files against the pinned archive and compiler sysroot, all copied Mach-O slices, complete manifest and ad-hoc signature. Source/toolchain archive hashes and observed compiler versions are recorded separately from effective compiler bytes, which are not independently verified. The exporter has focused fixture coverage; a real ARM64 export remains pending until compilation finishes. A self-consistent v2 receipt establishes local artifact integrity and declared input identity, not independent distribution provenance.

## Package and verify

Wait for the complete `chrome` target to finish. Choose a new destination outside the resolved private build root for either architecture. Symlink aliases into that root are also rejected. This Intel example uses a sibling directory:

```sh
python3 "$APERTURE_REPO/engine/tools/export-macos.py" \
  "$APERTURE_ENGINE_BUILD" "$APERTURE_ENGINE_BUILD/../export"
```

The [Intel exporter](tools/export-macos.py) and [ARM64 exporter](tools/export-macos-arm64.py) use one [shared verification and packaging flow](tools/export_common.py). It verifies source archive size and hash, at least one supported digest for each toolchain archive, pinned clean tooling repositories, tracked series and patch files within those repositories, the owned source patch, exact GN arguments, app version and completed Chrome target. Those checks do not independently reconstruct the source tree or prove complete upstream patch application.

The original Intel command copies `src/out/Default/Chromium.app` and writes the original version 1 receipt. Intel with `--release-build` uses `src/out/ReleaseIntel/Chromium.app`. ARM64 uses `src/out/Arm64/Chromium.app`. Both version 2 exports use the [shared recipe writer](tools/export_macos_v2.py), which verifies the architecture of the launcher, framework, helpers and libraries before and after copying. The ARM64 command also verifies its cross-compiled Rust standard library. The shared flow checks the copy, embeds `Contents/Resources/ApertureThirdPartyNotices.txt` with the three exact license texts and pinned source/patch references, ad-hoc signs the copy, verifies the signature and encodes its manifest in process. It publishes the staged directory with an exclusive atomic rename. An existing destination, including one created during packaging, is preserved. Neither exporter changes global signing or toolchain configuration. Intel schema-v1 receipt, manifest and notice bytes remain pinned by golden fixtures; ARM64 retains its separate schema-v2 recipe and receipt.

Each export includes the application and two verification files.

- `Chromium.app`, with all framework code, helpers, resources and the self-contained `ApertureThirdPartyNotices.txt` notice. The notice points to `chrome://credits` for other dependencies and contains no broken repository links.
- `bundle-manifest.json`, a sorted top-level array of every regular file and symlink, including numeric permission bits, content hashes and relative internal link targets.
- `build-receipt.json`, with the engine, version, platform, source and Canvas patch hashes, manifest digest and signing details.

The original Intel receipt includes the declared patch order, source checks, observed toolchain versions and GN arguments directly. Version 2 exports put that information in a separate `build-recipe.json`. Their receipts include its SHA-256 digest, the Mach-O architecture inventory and the build ID. Keep the recipe file with its matching receipt and bundle.

Hashing only `Contents/MacOS/Chromium` is insufficient because the engine code lives in the framework. The shared [bundle walker and manifest encoder](tools/export_common.py) cover the whole signed bundle and reject links outside it. [manifest-bundle.py](tools/manifest-bundle.py) exposes the same encoder as a standalone command. Ad-hoc signing is for local testing; it does not notarize a commercial release.

Use the [installation command](README.md#install-a-completed-build) and run the [real rendering contracts](tests/README.md). Export verifies build completion, the stated input/source checks, packaging and signing. Upstream patch application and absence of other source edits are not independently proven by the exporter. Every build fix must remain an explicit patch in the declared recipe; keep its application/review evidence with the build. Rendering correctness and external-platform acceptance require their own evidence.

## Check the exporter tools

Run the fixture suite from the repository root with Python 3.14 or later:

```sh
npm run test:engine-tools
```

The suite checks Intel golden bytes, the shared v2 identity vector, publication races, input validation, patch-series selection and Windows prerequisites. It does not access a private Chromium build or qualify browser rendering. Python 3.14's unittest discovery exits nonzero when it finds no tests.
