# Canvas and WebGL investigation

Dates: 2026-10-03–04 (Asia/Singapore). Scope: the native rendering repair in [its spec](../.scratch/native-rendering/spec.md). The maintained native build, rendering matrix and installed-engine application flows passed on the current Intel Mac. The diagnostic controls and final acceptance evidence are recorded separately below.

## Why the existing switch stays disabled

The pinned Linux fingerprint binary, Chromium 150.0.7871.186, measured `MMMM` at 24px as **0.0003934843210836262px** with Canvas spoofing enabled, compared with **82.828125px** when disabled. The publicly inspectable source lineage passes a perturbation near zero as a multiplier to text metrics. Turning on the binary's broad Canvas category is therefore unsafe for normal page layout. The binary's corresponding version-150 patch set is not publicly available for direct source verification.

Owned local fixtures completed 188 checks with that category disabled. Enabling it caused a reproducible renderer crash under both tested worker user IDs. This is a rendering defect reproduction, not a detector evaluation.

## Candidate and control evidence

| Browser and configuration | Observed result | Decision |
| --- | --- | --- |
| Existing pinned Linux worker, Canvas disabled | 188 rendering checks passed; WebGL reports SwiftShader | Retain its existing profile identity and explicit software-rendering capability. |
| Existing pinned Linux worker, Canvas enabled | Near-zero text metrics; comprehensive fixture crashed the renderer | Keep the broken broad switch disabled. |
| Signed Clearcote pre.23, Chromium 150.0.7871.114 | 5 failures among 188 checks: read/export pixels disagree and repeated worker exports vary. Page GPU identity differed from browser SystemInfo. | Do not adopt this candidate or its wider persona patch stack. |
| Ordinary native Chrome, headed | 905 checks passed across two launches, reporting AMD Radeon RX 6800 XT through ANGLE Metal | Functional native control. |
| Ordinary native Chrome, headless | 905 checks passed across two launches, reporting the same actual GPU | Functional headless control. |
| Deliberately flawed user-space offset control | 24 transform checks failed; large scale/skew amplified the offset to tens of pixels | Confirms fixtures detect a transform-dependent implementation error. |

Docker Desktop's Linux worker on this Mac does not expose the physical Mac GPU. Changing a WebGL vendor string cannot supply that GPU's rendering behavior. The native engine is an explicit alternative for actual host graphics, with existing Linux profiles preserved.

## Verified native build

The source-built Chromium **150.0.7871.186** export completed compilation and the no-work build check, then passed Intel architecture, ad-hoc signing and strict signature checks. The export contains 474 manifest entries, including the framework and embedded notices. Its whole-bundle manifest SHA-256 is `c504eb5ff4a2b2232ef83bc05dbfb4ce43fedf39f0e2c1a959c7a6f5cf67bf81`. Source, patch and toolchain inputs are pinned in the [build recipe](../engine/BUILDING.md).

| Mode | Unseeded reference | Seed 1000 | Seed 1001 | Failures |
| --- | ---: | ---: | ---: | ---: |
| Headless | 824 | 905 | 910 | 0 |
| Headed | 824 | 905 | 910 | 0 |

The matrix passed **5,278 checks across 12 browser launches**, with two launches per configuration. Canvas output stayed stable for each selected seed and differed between seeds 1000 and 1001. Native measurements, transformed drawing bounds, crops, individual pixels, externally decoded PNG exports and frame/worker consistency passed. WebGL1 and WebGL2 used the actual **AMD Radeon RX 6800 XT through ANGLE Metal**, with consistent typed and packed readbacks. All 96 WebGL1/WebGL2 float-readback context samples were supported; none took an unsupported-capability branch. The largest observed transformed centroid change was 0.26337 pixels per axis and the largest edge change was one pixel, within the documented raster regression limits. These raster measurements are separate from the source patch’s strict quarter-pixel geometric offset bound.

The bundle is signed for local use with an ad-hoc identity; it is not notarized. Export integrity and this host's runtime checks do not establish publisher attestation, clean-machine qualification or production distribution readiness.

## Maintained engine contract

The new engine applies only profile-seeded Canvas text variation at the shared text drawing boundary. The offset is bounded in backing pixels even under transforms. TextMetrics and image/WebGL readback implementations are unchanged. Source review and the completed seeded/unseeded runtime comparisons cover transform handling, worker switch forwarding and the declared native rendering scope.

The [test driver](../engine/tests/README.md) uses owned loopback fixtures, compares cropped/pixel/full reads, decodes PNG outside the browser, covers main document/iframe/worker contexts, and inspects browser-level GPU information. Repeated launches reuse the same profile and origin. These tests establish rendering contracts only. They do not establish anti-bot acceptance, platform account safety or arbitrary device emulation.

Installer and profile-metadata unit tests verify explicit engine selection, full-bundle integrity checks, metadata/path protections, persistence and failure without browser fallback. Their small synthetic installer bundle is never executed and is not evidence of a compiled Chromium engine.

Independent review identified two additional controller issues: Rod's default device emulation changed the page user agent, and a global availability check could hide a healthy profile's pinned build. The native controller now disables that device preset. Profile-specific availability is reported through the workspace, and read-only inspection never creates a pin. The installed-engine lifecycle test also checks page identity and restarts a healthy pinned profile after deliberately removing the global default selection.

The ordinary-native controller regression reproduced CDP `Chrome/154.0.8037.95` with page UA `Chrome/114.0.0.0` before the correction. Afterward it passed with native `HeadlessChrome/154.0.0.0` and `MacIntel`. The assertion accounts for Chromium's reduced UA version and checks the running major; the installed-engine test separately requires the exact CDP version to match its receipt. This ordinary-Chrome result does not replace testing the source-built engine.

Pinned-build availability and installer tests pass in both the isolated repair tree and integrated primary workspace. The installer tests also pass under a restrictive `umask 077`; regular file permissions are preserved and symlink permission differences do not invalidate a bundle.

## Completed application checks

These checks cover the controller and application, including the installed source-built engine:

| Scope | Completed evidence |
| --- | --- |
| Integrated primary Go code | The final suite passed with `APERTURE_TEST_NATIVE_CANVAS_EXPORT` set: 177 passing test/subtest events and no failures. Browser package: 167.439 seconds; Workspace package: 68.377 seconds. |
| Installed native Workspace lifecycle | `TestRealNativeCanvasWorkspaceLifecycle` passed in 54.87 seconds with actual `Chrome/150.0.7871.186`. It covers input, cookies/localStorage, Canvas stability, controller recreation, representative seed variation, checkpoint restoration and healthy pinned builds when the global default is unavailable. |
| Integrated primary UI/API | Both real tests passed with no skips in 46.018 seconds. The installed case passed in 39.235 seconds and launched the native engine twice; the preinstall case passed in 2.885 seconds. Typecheck and documentation checks passed. |
| Isolated repair Go code | The full suite passed with the real export enabled; the installed-native Workspace lifecycle passed in 45.13 seconds. |
| Isolated repair UI | The preinstall regression passed in 20.1 seconds after adding the opt-in installed-engine case; that new case was explicitly skipped. Typecheck and scoped formatting/lint passed. |
| Integrated primary desktop package | Packaging and the real desktop smoke passed: native navigation boundary, Wails window, single-instance focus, visible startup failure, local API/UI, external-link opening, all 18 expected MCP tool names, a workspace tool call, CLI state and clean shutdown. |

The desktop smoke's stale 13-tool expectation was corrected to verify the complete 18-name catalog and reject missing, unexpected or duplicate tools. It reports the observed tool count.

The installed-engine UI test used the public CLI to install the real export, created a native Canvas profile, checked its actual version, observed and typed Chinese through the UI, and stopped/restarted the profile with its saved seed intact. A test locator was corrected for the integrated editor's “Default input pacing” label before the successful run; no application behavior was changed for that correction. The earlier ordinary-Chromium rehearsal remains separate shared-UI evidence.

To repeat the full Go acceptance with a real export:

```sh
APERTURE_TEST_NATIVE_CANVAS_EXPORT="$APERTURE_NATIVE_EXPORT" \
  GOMAXPROCS=2 go test -p 2 ./cmd/... ./desktop/... ./internal/... -count=1
```

Set `APERTURE_NATIVE_EXPORT` to the verified export directory first. The standard suite without that variable explicitly skips the installed-engine lifecycle case. Optional Docker worker, live browser-download and separate headed Go scenarios were not enabled in this final suite. The independent rendering matrix above did exercise the native engine in headed mode. New-engine video recording, WebGPU rendering, other OS/architecture/GPU/font combinations, external platform accounts and detector acceptance were not tested in this repair.

## Sources

- [Text metrics patch in the existing engine's public source lineage](https://github.com/adryfish/fingerprint-chromium/blob/148.0.7778.215/patches/extra/fingerprint/015-canvas-measure-text.patch).
- [Docker Desktop GPU support](https://docs.docker.com/desktop/features/gpu/).
- [Clearcote pre.23 release](https://github.com/clearcotelabs/clearcote-browser/releases/tag/v0.1.0-pre.23).
- [Chromium macOS build instructions](https://chromium.googlesource.com/chromium/src/+/main/docs/mac_build_instructions.md).

## Review-branch documentation boundary

The integrated primary documentation check passes. The isolated repair branch inherits 28 documentation-link/contract failures from base `7a6d720`, involving separately developed pacing/control files and a review record outside that commit. A clean archive of that base reproduces the same 28 failures; this repair introduces none. Those unrelated files were not pulled into the scoped repair commit.
