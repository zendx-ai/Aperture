# Canvas and WebGL investigation

Dates: 2026-10-03–04 (Asia/Singapore). Scope: the native rendering repair (detailed planning record kept local-only). The maintained native build, rendering matrix and installed-engine application flows passed on the current Intel Mac. The diagnostic controls and final acceptance evidence are recorded separately below.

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

The ordinary-native controller regression reproduced CDP `Chrome/154.0.8037.95` with page UA `Chrome/114.0.0.0` before the correction. The October 3 repair then passed with the actual engine's major version and `MacIntel`. That historical headless UA included a `HeadlessChrome` marker; the expansion supersedes that behavior. Native headless sessions now replace that marker with `Chrome` and remove `Headless` from both client-hint brand lists, preserving the probed versions and other identity values. Headed sessions retain their probed UA. The expansion regression checks the running major and full client-hint version, including a profile without a locale. It is written and compile-checked, but browser execution remains pending with the parent. The installed-engine test separately requires the exact CDP version to match its receipt. Ordinary-Chrome evidence does not replace testing the source-built engine.

Pinned-build availability and installer tests pass in both the isolated repair tree and integrated primary workspace. The installer tests also pass under a restrictive `umask 077`; regular file permissions are preserved and symlink permission differences do not invalidate a bundle.

## Expansion WebRTC policy, 2026-10-10

The expansion probe on Chrome 154 found that `--force-webrtc-ip-handling-policy=disable_non_proxied_udp` still allowed STUN `srflx` candidates through a proxy. Setting the profile preferences instead produced zero ICE candidates in that probe. This is one engine and network observation, not a guarantee against every leak.

Before each proxied launch, Aperture writes these keys in the profile's `Default/Preferences`:

```json
{"webrtc":{"ip_handling_policy":"disable_non_proxied_udp","multiple_routes_enabled":false,"nonproxied_udp_enabled":false}}
```

Before each direct launch, Aperture removes those three keys. Launch preparation preserves unrelated preferences and replaces the file atomically with mode `0600`. It creates a missing `Default` directory with mode `0700`. Invalid existing JSON blocks launch without replacing the file. Native Chromium, the native Canvas engine and the Linux worker use this same preparation step; the worker mounts the host profile directory. The ineffective WebRTC flag has been removed.

Browser-free regressions cover the shared preparation through the public regular-native Launch boundary with a synthetic executable: preference preservation, private permissions, repeated proxy/direct preparation and invalid-file rejection. Policy resolution precedes preference preparation, so a fresh profile is not mistaken for legacy browser state. Workspace regressions preserve actionable repair guidance without changing invalid preferences. The real-browser regression uses an HTTPS loopback fixture through a local HTTP CONNECT proxy and a public STUN server. It requires no `srflx` or raw host candidate and reports an inconclusive result when the direct baseline has no `srflx`. The regression is written but has not been run by this implementer. Parent browser qualification remains pending, separately for each affected engine.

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

To compare two builds, also set `APERTURE_TEST_NATIVE_CANVAS_V1_EXPORT` to the unchanged, published Intel export. With different directories, the input and workspace lifecycle tests run `published-v1` and `configured` in separate temporary workspaces. Both must pass. The lifecycle test checks the actual default pointer, simulates its loss and verifies that a pinned profile and a restored checkpoint can still launch. Run the [rendering contracts](../engine/tests/README.md) independently for each build.

Set `APERTURE_NATIVE_EXPORT` to the verified export directory first. The standard suite without that variable explicitly skips the installed-engine lifecycle case. Optional Docker worker, live browser-download and separate headed Go scenarios were not enabled in this final suite. The independent rendering matrix above did exercise the native engine in headed mode. New-engine video recording, WebGPU rendering, other OS/architecture/GPU/font combinations, external platform accounts and detector acceptance were not tested in this repair.

## Sources

- [Text metrics patch in the existing engine's public source lineage](https://github.com/adryfish/fingerprint-chromium/blob/148.0.7778.215/patches/extra/fingerprint/015-canvas-measure-text.patch).
- [Docker Desktop GPU support](https://docs.docker.com/desktop/features/gpu/).
- [Clearcote pre.23 release](https://github.com/clearcotelabs/clearcote-browser/releases/tag/v0.1.0-pre.23).
- [Chromium macOS build instructions](https://chromium.googlesource.com/chromium/src/+/main/docs/mac_build_instructions.md).

## Native loopback proxy credential relay

For native engines (`chromium`, `native-fingerprint`), sessions with an authenticated proxy start a per-session HTTP-facing loopback relay bound to `127.0.0.1:<ephemeralPort>` instead of intercepting page requests via `Fetch.authRequired`. Chrome receives `--proxy-server=http://127.0.0.1:<port>` with `--proxy-bypass-list=<-loopback>`, sends all traffic (pages, popups, workers, WebSockets) through the relay, and the relay stops when the session stops, fails, or closes. As recorded in [ADR 0006](adr/0006-native-proxy-credential-relay.md), other processes running under the same OS user can reach that loopback listener while the session runs.

- Supported upstream schemes: `http`, `https` (TLS-verified against trusted CAs, HTTP/1.1 ALPN), and `socks5` (with RFC 1929 credentials and remote DNS ATYP `0x03`).
- Supported proxy authentication: `Basic`, `Digest` (`SHA-256`, `SHA-256-sess`, `MD5`, `MD5-sess`, omitted algorithm, `qop=auth` and legacy no-`qop`) with bounded challenge retries.
- Deliberate reduction from native Chrome: `NTLM`, `Negotiate`, `Digest` `userhash=true`, and unsupported algorithms (such as `SHA-512-256`) are rejected with `proxy_auth_unsupported` rather than delegating ambient OS or Kerberos credentials. Upstream `407` responses are never forwarded back to Chrome.
- The Linux `fingerprint` worker runs the same pure-Go relay (`cmd/aperture-worker-relay`) inside the container's network namespace on `127.0.0.1` from a single-use `0600` mount (`/run/aperture-proxy/proxy.json`), eliminating per-target `Fetch.authRequired` IPC round-trips and supporting HTTP, HTTPS, and authenticated `socks5://` uniformly ([ADR 0006](adr/0006-native-proxy-credential-relay.md)).

## Review-branch documentation boundary

The integrated primary documentation check passes. The isolated repair branch inherits 28 documentation-link/contract failures from base `7a6d720`, involving separately developed pacing/control files and a review record outside that commit. A clean archive of that base reproduces the same 28 failures; this repair introduces none. Those unrelated files were not pulled into the scoped repair commit.

## Expansion contexts and display, 2026-10-10

Ticket 07 implements the mechanisms selected by ticket 06's joint probe (recorded locally). This is source and browser-free verification, not a fresh rendering qualification. The implementation replaces page-only proxy attachment with one recursive coordinator. It preserves the captured engine version and other UA/client-hint values while retaining the agreed native headless label normalization described above. It applies identity overrides while paused, verifies effective locale and timezone after resume, bounds setup calls and releases excluded contexts. Navigation and load waits retain their caller deadlines. A disappearing target is dropped silently; a post-resume iframe or worker mismatch records a gap without closing the top page. Service-worker identity stays a reported qualification gap until the parent executes the regression.

Native sizing uses `--window-size` and CDP window bounds corrected by the measured content delta. Native device-metrics emulation is removed; the Xvfb worker retains it. Headless virtual displays keep physical pixels and DPR distinct. Chromium divides the `--screen-info` size and work-area insets by its `devicePixelRatio`, so Aperture passes the physical size, the DPR and the macOS main display's logical work-area insets scaled to physical pixels, or a recorded 1920×1080, scale-1 fallback. The page then reports the host's logical screen, DPR and work area. The switch syntax and physical/logical distinction follow [Chromium's headless screen configuration documentation](https://chromium.googlesource.com/chromium/src/+/HEAD/components/headless/screen_info/). The worker advertises window mode inside Xvfb. Its container entrypoint has no true headless selector.

`TestProfileIdentityOnFirstScriptInEveryContext` covers top, same-site and cross-site frames, dedicated/shared/service workers and a popup with Honolulu timezone and de-DE locale/language/Accept-Language. `TestHeadlessViewportUsesRealBoundsAndVirtualDisplay` covers 1280×720 content and exact screen dimensions and DPR from the host display reading. `TestHeadlessDisplayKeepsPhysicalPixelsScaleAndWorkAreaDistinct` covers DPR 2 and separate work-area insets. `TestShortLivedWorkersAndFramesKeepSessionAlive` covers rapid worker termination and iframe removal. `TestStartURLKeepsNavigationAndLoadDeadlines` covers commit and load waits longer than 10 seconds. `TestUserCreatedNewTabReceivesIdentityBeforeNavigation` covers a `chrome://newtab` target navigating under the profile identity. `TestWorkerCrossSiteIframeKeepsTopPage` covers worker sizing on a cross-site iframe in the parent-owned worker batch. The existing `TestAuthenticatedProxyPopupAtSessionStart` remains the proxy regression. These tests are **written, not run**, and compile-checked. The UI confirmation regression is **written, not run**, and typechecked.

Background focus and rendering, native Show activation and geometry after Show remain for the approved visible batch. Headless first-script identity, service-worker identity, proxy-popup coexistence and scaled virtual-display behavior require the parent's headless run. Workspace polling now refreshes identity and measured geometry. Browser-free CDP-boundary regressions cover vanished targets, cancelled proxy requests, new-tab classification, iframe sizing, post-resume verification, setup-only deadlines, bounded gaps and proxy-auth history, and background target focus. Maximized and fullscreen geometry is observed without resizing; fresh browser qualification remains outstanding. Historical rendering and engine receipts above do not qualify these new mechanisms.

## Expansion headless qualification, 2026-10-11

The wave 1 headless run of `internal/browser` passed except six tests. Ticket 07's "Qualification fixes (wave 1)" records their causes and fixes. Five passed targeted headless reruns; `TestCancelledFirstPageSetupRetriesOnFreshInspection` was removed because the coordinator now owns page setup. This supersedes the "written, not run" status above for headless behavior. `TestWorkerCrossSiteIframeKeepsTopPage` still needs the worker batch, and visible-window behavior still needs the approved visible batch.

`TestProfileIdentityOnFirstScriptInEveryContext` now passes with service-worker identity, so sessions no longer carry a standing service-worker qualification gap. A service-worker gap records only an actual configuration or verification failure. Worker overrides are written while the worker is paused and their replies are collected after resume, so a paused service worker no longer delays its start by waiting for replies it cannot send. The headless screen now matches the host's logical size, DPR and work area; see the screen-info description above.

## What sites see panel boundary (`profile.identity`)

- `profile.identity` reports a factual inventory of browser signals alongside their provenance (`observed`, `configured`, or `unknown`), observation timestamp, frame/target context, and session coverage (`coverage` + `gaps`).
- On live sessions, values are read from `chrome://version` startup metadata and an isolated world on the active top frame without enabling persistent `Runtime` discovery, enforcing `allowedOrigins` scope and refusing externally attached CDP sessions (`externally_controlled`). On stopped profiles, fields are explicitly labeled `configured, not observed`.
- `webrtc.mode` reflects the profile's configured preference (`disable_non_proxied_udp` when proxied) separately from any live WebRTC leak test (`leakObserved`); it does not guarantee network-level WebRTC leak immunity across arbitrary sites.
- Installed extensions are inventoried read-only from `Default/Preferences` / `Secure Preferences` and active `<id>/<version>/manifest.json` manifests (ignoring unreferenced leftover version directories). This is local software inventory only: sites do not enumerate this list directly, even though extensions can modify page behavior.
- The panel intentionally provides no fraud score or "undetectability" verdict. Passing `profile.identity` checks establishes factual runtime consistency on controlled fixtures, not universal anti-bot acceptance or platform account safety.
