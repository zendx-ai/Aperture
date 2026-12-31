# Source-built Chromium: build recipe

This recipe builds [`persona-chromium`](persona-chromium/README.md) from Chromium **150.0.7871.186** on Intel macOS. It combines ungoogled Chromium, its required macOS build patches, the admitted Clearcote patches and Aperture's own patches. No other platform has a completed build.

## Inputs

[inputs.macos-x64.json](inputs.macos-x64.json) records the URLs, hashes and repository commits in machine-readable form. Preserve the [license notices](NOTICE.md). Set `APERTURE_REPO` to the checkout containing this guide before using the commands below.

| Input | Pin |
| --- | --- |
| Official Chromium lite source | `150.0.7871.186`; SHA-256 `4ff4b64971c8097631a4f17d2f7fb050e8ede62b1b3c0f1ef0a1fffcac11bbb7`; 1,668,536,212 bytes |
| ungoogled Chromium | tag `150.0.7871.186-1`; commit `fd0378e4f20fa09e21b09beca71573d435d787cf` |
| ungoogled Chromium macOS tooling | tag `150.0.7871.46-1.1`; commit `eac6746277461b4f4a747340ad11910ddcfa9120` |
| Aperture Canvas text patch | [the owned Canvas patch](persona-chromium/patches/001-aperture-canvas-text-invariant.patch); SHA-256 `33f01a111bb7178dd4cd3f9271227e46b5649f94486b6652cc386c6cdbb7a306` |
| LLVM | `22.1.0-x86-64`; SHA-512 from the pinned macOS `downloads-x86-64.ini` |
| Node | `24.12.0-darwin-x64`; SHA-512 from the same pinned manifest |
| Rust | nightly `2026-04-09`, rustc `1.96.0-nightly (900485642 2026-04-08)`; SHA-256 `de447019e51d8b215f53b4c38b9226d42af6d098f767930cea626808fd7a1712` |
| bindgen | source commit `d874de8d646d9b8a3e7ba2db2bcd52f2fba8f1f5` (`0.72.1`), built locally by Chromium's macOS-patched build script |
| esbuild | Darwin x64 `0.25.1`, verified with Chromium DevTools' package-lock integrity |
| Ninja | `1.13.2` in the private Python virtual environment |
| Local SDK | Xcode `26.3` (`17C529`), macOS SDK `26.2`, Metal toolchain `17C7003j` |

Sources and platform patches retain their upstream licenses. Do not distribute build caches, profile state or unreviewed experimental patches.

## Prepare a new private tree

Use a new empty working directory **outside any npm workspace and any ancestor containing `node_modules`**. The current build uses `~/.cache/aperture-persona-chromium/150.0.7871.186/build/native`. Chromium's TypeScript tools can otherwise resolve unrelated ancestor type packages and fail. Keep the supplied vendored Node input set: adding the package-lock's omitted transitive `@types/estree` package did not fix that resolution issue, while isolating the untouched inputs did. The commands below use `APERTURE_ENGINE_BUILD` to represent its absolute path; they do not change `HOME` or system developer-tool selection. This build uses Python 3.14.6. Verify `PYTHON_CPU_COUNT=4 python3 -c "import multiprocessing; print(multiprocessing.cpu_count())"` prints `4` before compiling. The supported override prevents Blink generators from each spawning 64 workers; older Python interpreters can ignore it.

1. Create `downloads`, `tooling`, `logs`, `cache/tmp` and `src` inside that directory. Put `*` in its local `.gitignore` so generated assets cannot be added accidentally.
2. Clone the two pinned repositories into `tooling/ungoogled-chromium` and `tooling/ungoogled-chromium-macos`. Verify both resolved commit IDs against the table before applying their contents.
3. Download the official archive from `https://commondatastorage.googleapis.com/chromium-browser-official/chromium-150.0.7871.186-lite.tar.xz`. Verify its size and SHA-256, then extract with `tar -xJf <archive> -C <src> --strip-components=1`.
4. Create a private Python virtual environment and install `ninja==1.13.2`, `PySocks==1.7.1` and `httplib2==0.32.0`. Keep that environment on the build process's local `PATH`.
5. Run `utils/prune_binaries.py <src> <core>/pruning.list` on the extracted source. Complete pruning before installing any toolchain binaries.
6. Run the pinned core `utils/downloads.py retrieve` with the pinned macOS `downloads-x86-64.ini`. It verifies the LLVM and Node SHA-512 values. Also verify the Rust archive against its pinned SHA-256 above. Create each manifest `output_path` and run `utils/downloads.py unpack` into the already-pruned source tree. The official archive does not contain these precompiled tools.
7. Apply the core patches in `patches/series`, then the complete macOS `patches/series`, using [apply-series.py](tools/apply-series.py). It performs a dry-run and requires `--fuzz=0` before each mutation. To resume, use `--start-at` with an entry in the effective series after any `--skip` options. Unknown or skipped starting entries fail before any patch runs. Do not apply the Windows overlay.
8. Run the core `utils/domain_substitution.py apply` with the pinned `domain_regex.list` and `domain_substitution.list`.
9. Apply the `persona-chromium` series in the order of [ADMISSION.json](persona-chromium/ADMISSION.json), skipping entries marked `excluded`, with `patch -p1 --batch --forward --fuzz=0`. Check each patch against its recorded SHA-256 first. Verify the series reverse-applies cleanly with `--dry-run --reverse` before building. See the [engine recipe](persona-chromium/README.md).
10. Complete the Rust layout as in the pinned macOS retrieval script: `bin/rustc`, `bin/cargo` and `bin/rustfmt` point to their extracted component binaries; `rustc/lib/rustlib/x86_64-apple-darwin/lib` points to the matching `rust-std` directory; `rustfmt-preview/lib` points to `rustc/lib`. Add an `install_name_tool` link to the LLVM bundle's `llvm-install-name-tool`.
11. Install the exact esbuild 0.25.1 Darwin x64 binary under `third_party/devtools-frontend/src/third_party/esbuild/esbuild`. Verify the package archive's SHA-512 against `node_modules/@esbuild/darwin-x64` in Chromium's DevTools `package-lock.json`, then extract `package/bin/esbuild` and retain mode0755. This binary is a build input only.
12. Confirm `xcrun metal -v` works. If Xcode lacks its optional Metal component, Apple's supported `xcodebuild -downloadComponent MetalToolchain -exportPath <private-download-path>` obtains it. Apple's command also caches/mounts the component in its normal system/user asset locations even when an export path is supplied; it does not edit the project's Xcode settings.

## Configure and compile

Set the checkout and private build paths, then configure from `src`:

```sh
APERTURE_REPO="/absolute/path/to/fingerprint-borwser"
APERTURE_ENGINE_BUILD="$HOME/.cache/aperture-persona-chromium/150.0.7871.186/build/native"
export PATH="$APERTURE_ENGINE_BUILD/tooling/venv/bin:$APERTURE_ENGINE_BUILD/src/third_party/llvm-build/Release+Asserts/bin:$PATH"
export PYTHON_CPU_COUNT=4
cd "$APERTURE_ENGINE_BUILD/src"
mkdir -p out/Default
CC=/usr/bin/clang CXX=/usr/bin/clang++ python3 tools/gn/bootstrap/bootstrap.py \
  -o out/Default/gn -j 24 --skip-generate-buildfiles
python3 tools/rust/build_bindgen.py --skip-test
cat "$APERTURE_REPO/engine/args.macos-x64.gn" "$APERTURE_REPO/engine/release.macos-x64.gn" > out/Default/args.gn
out/Default/gn gen out/Default --fail-on-unused-args
ulimit -n 65536
"$APERTURE_REPO/engine/tools/compile-macos.sh" "$APERTURE_ENGINE_BUILD"
```

GN itself uses the installed Xcode compiler because that driver automatically finds the installed SDK. Browser compilation uses the pinned LLVM 22 bundle selected by the macOS patches. [args.macos-x64.gn](args.macos-x64.gn) records the final complete configuration: macOS x64, system Xcode, non-official non-component build, no PGO, no remote execution, no ThinLTO and no debug symbols. Optional precompiled headers are disabled because LLVM 22 treats Chromium150's module-name flag on PCH input as a C++ module interface. It preserves native GPU rendering rather than forcing SwiftShader.

[compile-macos.sh](tools/compile-macos.sh) takes the private build root as its first argument and runs the final Ninja step with private temporary files, 32 Ninja jobs by default and a 4-worker cap for each Python process pool, a process-local file limit and a process-scoped sleep assertion. Set `APERTURE_NINJA_JOBS` to a positive integer to match available CPU and memory; the first build varied its outer concurrency with measured resource pressure. The outer Ninja limit does not constrain a generator's internal process pool; both limits are required on this host. It can resume a failed build after the concrete error is fixed. Build fixes must be captured as explicit patches before they enter the final receipt.

[release.macos-x64.gn](release.macos-x64.gn) turns off `dcheck_always_on`, which also turns off the inherited expensive debug assertions. [args.macos-arm64.gn](args.macos-arm64.gn) and its [input manifest](inputs.macos-arm64.json) record the settings of an earlier Apple Silicon cross-build. They have not been used for `persona-chromium`.

## Package and verify

Wait for the complete `chrome` target to finish, then follow [Exporting and installing](persona-chromium/README.md#exporting--installing-schema-v3-bundles). Choose a new destination outside the private build root. The exporter copies the app, embeds the license notices, signs the copy ad hoc and records a hash of every file. An existing destination is preserved.

Run the [rendering checks](tests/README.md) and the coherence check named in the engine recipe before relying on a build. An ad-hoc signature is for local use; it does not notarize a commercial release.

Every build fix must remain an explicit patch. Rendering correctness and external-platform acceptance need their own evidence.

## Check the build tools

Run the fixture suites from the repository root with Python 3.14 or later:

```sh
npm run test:engine-tools
python3 -m unittest discover -s engine/persona-chromium/tools -p 'test_*.py'
```

They cover patch-series selection, exclusive publication, bundle inspection, Windows prerequisites and the exporter. They do not access a private Chromium build or check browser rendering.
