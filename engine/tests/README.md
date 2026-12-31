# Verify rendering correctness and profile identity

These tests drive public browser APIs on a local HTTP fixture. A separate Go decoder compares PNG exports with browser pixel reads. They verify rendering and identity consistency; they do not certify anti-bot acceptance.

Requirements: Node.js 22 or newer, Go, and the Chromium executable to test. The scripts have no npm dependencies. The runner compiles its PNG helper into a private temporary directory and removes it afterward. Browser state also uses a private temporary directory unless `--profile` explicitly selects a test profile. No browser binary, browser state, PNG, or result report is written into this source directory.

## Run the built engine

First establish an unseeded reference using the same engine build, operating system, installed fonts, GPU and fixture origin that the seeded runs will use:

```sh
node engine/tests/run.mjs \
  --executable "$APERTURE_ENGINE" \
  --label unseeded --fixture-port 47937 \
  --output-dir "$APERTURE_RENDER_RESULTS" \
  --repeat 2 --require-hardware true
```

Then verify the profile seed and its restart behavior:

```sh
node engine/tests/run.mjs \
  --executable "$APERTURE_ENGINE" \
  --browser-arg --aperture-canvas-text-seed=1000 \
  --label seeded-1000 --fixture-port 47937 \
  --output-dir "$APERTURE_RENDER_RESULTS" \
  --repeat 2 --require-hardware true \
  --compare-rendering "$APERTURE_RENDER_RESULTS/unseeded.json"

node engine/tests/run.mjs \
  --executable "$APERTURE_ENGINE" \
  --browser-arg --aperture-canvas-text-seed=1001 \
  --label seeded-1001 --fixture-port 47937 \
  --output-dir "$APERTURE_RENDER_RESULTS" \
  --repeat 2 --require-hardware true \
  --compare-rendering "$APERTURE_RENDER_RESULTS/unseeded.json" \
  --different-from "$APERTURE_RENDER_RESULTS/seeded-1000.json"
```

Define `APERTURE_ENGINE` as the executable path and `APERTURE_RENDER_RESULTS` as a writable diagnostics directory before using these examples. Without `--output-dir`, results go under the system temporary directory in `aperture-rendering-results`.

`--repeat 2` restarts the browser using the same private profile and running fixture origin. Each seed comparison uses the same engine build and fixture origin. A different seed must change the selected text-containing Canvas; TextMetrics, WebGL pixels and GPU metadata must stay unchanged. This selected-seed check does not claim every pair of seeds yields a distinct image: offsets and rasterization have finite resolution.

Use `--headed true` to repeat with a real visible browser window. The default is Chromium's current headless mode. Headed runs own only their temporary browser and fixture tabs, and close them afterward. Both modes still verify WebGL shader output and actual browser GPU metadata when `--require-hardware true` is present.

## Connect to an existing browser

```sh
node engine/tests/run.mjs \
  --endpoint http://127.0.0.1:9222 \
  --label connected-browser
```

This creates and closes one fixture tab; it does not restart or close the external browser. For a Linux Docker worker on macOS, add `--fixture-host host.docker.internal`. The HTTP listener binds loopback by default. `--fixture-port` fixes the fixture site across separately launched sessions. `--fixture-bind` can explicitly select another listener address when an environment requires it.

## What is verified

- Native, nonzero and proportional TextMetrics; drawing leaves measured metrics unchanged.
- Stable Canvas reads; agreement between full images, subrectangles, individual pixels and exact opaque `putImageData` round trips.
- Externally decoded `toDataURL`, `toBlob` and OffscreenCanvas `convertToBlob` pixels match `getImageData`.
- Window, OffscreenCanvas, same-origin iframe and dedicated-worker consistency.
- Real WebGL1/WebGL2 shader compilation, linking, rendering and readback. Float framebuffer reads remain finite, bounded and crop-consistent when the reported extension supports a complete framebuffer.
- WebGL array-view bounds and padding; pack alignment, row lengths, skipped pixels/rows and destination offsets. PNGs match vertically reoriented WebGL pixels.
- Public rendering methods report native implementations. This observation alone cannot prove all possible invisible browser modifications are absent.
- Optional hardware verification checks both page renderer labels and browser `SystemInfo` GPU devices, so a fabricated page label cannot make a known software renderer pass.
- Positive, negative, rotated, skewed and anisotropic transforms; very large scale; singular transforms; `maxWidth`; and stroked text. Transformed reads and PNGs remain consistent.
- Same-build rendering comparison checks native metrics and catches amplified raster displacement. It allows at most one backing-pixel edge change and 0.6-pixel coverage-centroid movement because native raster quantization can turn a subpixel geometric displacement into a one-pixel edge change. This is a raster regression bound, not an independent measurement of the source's strict quarter-pixel geometric limit.

The CLI exits nonzero and writes compact JSON when assertions fail or a renderer crashes. The report records unsupported float framebuffer capability explicitly rather than passing it as exercised coverage.

## Baseline evidence

On 2026-10-03, standard macOS Chrome passed 905 checks in headless mode and 905 in headed mode, each over two launches and compared with the same-build reference. Both used the actual AMD Radeon RX 6800 XT through ANGLE Metal. This validates the harness against ordinary Chromium; it does not validate an Aperture engine build.

A separate temporary negative-control fixture reproduced the original transform error by moving text 0.24 user-space units. It failed 24 displacement checks: roughly 31 backing pixels at scale 128 and 40 pixels with skew. The production fixture does not include that injected offset.

## Tier-1 coherence gate (`coherence.mjs`)

`engine/tests/coherence.mjs` runs nine fast cross-surface checks with zero npm dependencies (reusing `decode-png.go`):

- `measuretext-grid`, `worker-vs-main-text`, `worker-vs-main-pixels`, `blank-solid-canvas-invariance`, `bcr-vs-range`, `read-vs-export-png`, `webgl-webgpu-vendor-match`, `ua-ch-platform-parity`, and `input-coalescing`.
- `--selftest` runs deterministic pass and negative-control checks without launching a browser (`npm run test:coherence`).
- `--baseline` and `--executable <path>` mark `input-coalescing` as `KNOWN_GAP` when `Input.dispatchMouseMoveBatch` is absent; `--persona-chromium` marks it `REQUIRED`.
