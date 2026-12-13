# Validation record

## Runtime optimization, modularization & dual review · 2026-12-13

Optimized hot action, observation, document-state, coordinator setup, and native-canvas verification/install paths in `internal/browser/` on top of `44eb043`, replaced the context-threaded target guard with an explicit `*targetGuard`, and split `locator.go`/`actions.go` (`action_primitives.go` removed) into focused files ([document_state.go](../internal/browser/document_state.go), [node_refs.go](../internal/browser/node_refs.go), [node_handle.go](../internal/browser/node_handle.go), [input_guard.go](../internal/browser/input_guard.go), [action_element.go](../internal/browser/action_element.go), [action_pointer.go](../internal/browser/action_pointer.go), plus Darwin APFS clone/quarantine handling in [native_canvas_clone_darwin.go](../internal/browser/native_canvas_clone_darwin.go)).

- **Runtime & setup optimizations**:
  - **Setup & verification**: parallel largest-first SHA-256 verification across up to 8 workers while scanning the bundle directory (preserving every-launch full hashing under `SameFile`/regular-file checks), single-stage APFS `clonefile(..., CLONE_NOFOLLOW)` with FD-based `Fstat`/`Fchmod`/extended-attribute (`com.apple.quarantine`) cleanup on macOS, and overlapping macOS `hostMainDisplay` discovery behind `resolvePolicy`.
  - **Coordinator, document identity & action fusion**: pipelined paused-target configuration (`Target.setAutoAttach`, identity overrides, `Page.enable`, `Network.enable`) over `orderedSocket`, single-RTT `documentTree` (`Page.getFrameTree` + isolated-world `__apertureDoc`/`__apertureRoot` identity probe), single `Target.getTargets` reuse across observation sync, direct isolated-world node resolution, fused fill pre-checks + focus/document verification (plus `isDownload` and redirect loader tracking in `waitDocumentFor`), fused click/hover readiness polling, and pipelined `DOM.getContentQuads` + `Page.getLayoutMetrics`.
- **Provenance & review resolution**:
  - Optimization architecture and implementation driven on `main`; initial Stage 1 modular split by `gpt-6.3-astra`; independent read-only ultra reviews by `gpt-6.3-astra` (`ultra`) and `claude-opus-5-5` (`ultrathink`). Every Must-Fix/High and Medium finding was resolved (redirect/`isDownload` handling, immediate `document.open()` invalidation without awaiting async events, slow-path counter fence, unconditional `Evaluate` document recheck after world acquisition, manual geolocation permission strictly gated on override success, `WithoutCancel` drain removal on split waits, focus verification before empty Backspace and after natural-typing pauses, FD-safe cloning and `com.apple.quarantine` stripping), with dedicated regressions added in [coordinator_regression_test.go](../internal/browser/coordinator_regression_test.go), [dispatch_tracking_test.go](../internal/browser/dispatch_tracking_test.go), [input_regression_test.go](../internal/browser/input_regression_test.go), [evaluate_integration_test.go](../internal/browser/evaluate_integration_test.go), and [native_canvas_clone_darwin_test.go](../internal/browser/native_canvas_clone_darwin_test.go). Build verification (`npm run build`, `go build ./cmd/... ./desktop/...`, `tests/external/*.ts` typecheck) completed by `gpt-6.3-astra` (`ultra`).
- **Verified checks (post-final-code-edit, 2026-12-13)**:
  - **Static & docs**: `gofmt -l ./cmd ./desktop ./internal` clean, `go vet ./...` passed, `npm run check` (97 formatted, 93 linted), `npm run typecheck`, `npm run docs:check` (61 files), `npm run docs:test` (Chromium `153.0.8010.12`), and `npm run test:engine-tools` (22 tests) all passed.
  - **Build (`gpt-6.3-astra`)**: `npm run build` (1,942 modules), `go build ./cmd/... ./desktop/...`, and `tests/external/*.ts` `tsc` passed (exit 0).
  - **Non-browser Go `-race` suites (`-p 1 -count=1`)**: `cmd/aperture` (`3.323s`), `cmd/aperture-desktop` (`3.333s`), `desktop` (`2.581s`), `internal/domain` (`1.227s`), `internal/tzdata` (`1.116s`), `internal/proxyrelay` (`1.188s`), `internal/uploads` (`1.156s`), `internal/release` (`10.871s`), `internal/launch` (`1.433s`), `internal/store` (`80.909s`), `internal/api` (`44.515s`), `internal/agent` (`168.461s`), and `internal/workspace` with `APERTURE_TEST_DISPLAY=headless APERTURE_TEST_NATIVE_CANVAS_V1_EXPORT=... APERTURE_TEST_DISPATCH_CLASSIFICATION=1` (`295.677s`) all passed cleanly.
  - **`internal/browser`**:
    - `go test -v -count=1 -timeout 35m ./internal/browser` with `APERTURE_TEST_DISPLAY=headless APERTURE_TEST_FINGERPRINT=1 APERTURE_FFMPEG_PATH=$HOME/Library/Caches/ms-playwright/ffmpeg-1011/ffmpeg-mac APERTURE_TEST_RECORDING=1 APERTURE_TEST_NATIVE_CANVAS_V1_EXPORT=$HOME/.cache/aperture-native-rendering/150.0.7871.186/build/native/export` passed completely (`766.182s`, zero failures; the 4 subprocess helper tests, 5 visible/headed desktop-gated tests, and online `TestOfficialChromeForTestingSetup` skipped).
    - Earlier full `-race` run (`970.840s`) reported zero data races and passed every test except one dual-browser launch deadline timeout in `TestReviewBRealDownloadPublishingDoesNotBlockOtherSession` (`31.73s` under higher host load `16.86`), which subsequently passed 3/3 under `-race` (`7.44s`, `7.11s`, `6.59s`); `TestDarwinCloneStripsQuarantineAndRejectsSymlinkTarget` passed (`1.212s`, `-race`), and the 11-group focused `-race` regression suite passed (`39.219s`).
  - **Playwright E2E & external CDP**: `APERTURE_TEST_DISPLAY=headless APERTURE_TEST_NATIVE_CANVAS_EXPORT=... npm run test:e2e` passed **49/49 (`6.2m`)**; isolated `tests/external/qualification.spec.ts` against `./build/aperture` passed **3/3 (`17.3s`)**.
- **Post-fix A/B & `ego-browser` benchmark (`44eb043` vs `./build/aperture`, macOS Intel, local form + 500-`.dup` fixture, matched load `10.26 -> 10.03`, 0 retries)**:

| Workload | Baseline (`44eb043`) | Optimized (`main`) | `ego-browser` (`0.6.4.33`) | Canvas FNV-1a |
| --- | ---: | ---: | ---: | --- |
| `setup-native-fingerprint` (N=3 median) | 6572.05 ms | **2522.43 ms** (2.61x) | — | — |
| `chromium` cold launch (N=3 median) | 2465.10 ms | **2419.33 ms** | 950.60 ms (resident) | `d565bc1d` |
| `chromium` HTTP `observe` (N=9 median) | 25.15 ms | **16.98 ms** (min 14.95) | 55.05 ms in-proc / 529.04 ms CLI | `d565bc1d` |
| `chromium` HTTP 500-match (N=9 median) | 8.83 ms | **6.38 ms** | 23.89 ms in-proc | `d565bc1d` |
| `chromium` HTTP `form_turn` (N=9 median) | 251.06 ms | **151.56 ms** (1.66x) | 377.89 ms in-proc / 856.56 ms CLI | `d565bc1d` |
| `chromium` MCP / CLI `form_turn` (N=5) | — | **197.40 ms MCP / 309.35 ms CLI** | 856.56 ms CLI | `d565bc1d` |
| `native-fingerprint` cold launch (N=3) | 6436.03 ms | **5750.29 ms** | — | `fcec5b62` / `f701a08a` |
| `native-fingerprint` HTTP `observe` (N=9) | 92.07 ms | **66.91 ms** | 55.05 ms in-proc / 529.04 ms CLI | `fcec5b62` |
| `native-fingerprint` HTTP 500-match (N=9) | 13.65 ms | **9.06 ms** | 23.89 ms in-proc | `fcec5b62` |
| `native-fingerprint` HTTP `form_turn` (N=9) | 864.88 ms | **603.67 ms** (1.43x) | 377.89 ms in-proc / 856.56 ms CLI | `fcec5b62` |
| Docker `fingerprint` HTTP (`window`, N=5) | — | **132.65 ms observe / 1991.13 ms form_turn** (5528.84 ms cold) | — | `d96413ae` |

`native-fingerprint` remains slower on navigation than stock Chrome 159 primarily because [engine/args.macos-x64.gn](../engine/args.macos-x64.gn#L38) overrides `is_official_build` to `false` (enabling DCHECKs with ThinLTO and PGO off). Explicit gated visible/headed desktop checks and Apple Developer ID signing remain unchanged.

## Selector performance and desktop qualification · 2026-12-13

### Agent commands

Compared local builds of `c1de458` and the selector change through `POST /api/command` on macOS Intel. The two services used separate private data directories, warm browser sessions, instant input and `omitState`. Each pair alternated execution order. Medians exclude one warmup per workload and build. The fingerprint profiles used seed 1000. Other checks shared the host, so small differences are inconclusive.

| Engine | Samples per build | 500 matches, before → after | Form turn, before → after |
| --- | ---: | ---: | ---: |
| Chromium headless | 15 | 310.8 → 8.7 ms | 255.8 → 258.4 ms |
| Native fingerprint headless | 7 | 718.2 → 15.5 ms | 804.6 → 797.7 ms |
| Docker fingerprint | 7 | 2009.2 → 33.2 ms | 2445.5 → 2556.0 ms |

The local fixture had four inputs, a button that appended a digit on each click and 500 identical inert elements. The broad `session.act` click had to return `target_ambiguous`. The `session.batch` turn navigated, filled all four fields, clicked twice and observed the resulting button label. The speedup applies to rejecting broad selectors. Ordinary turns showed no consistent improvement. The earlier ego-browser comparison below used a different run.

### Regression checks

The first parallel Go run failed three browser setup checks, one moving-frame click check and a migration test. All four browser cases passed together on retry. The migration test now starts with a fresh collecting browser after restart and waits for completion, so an earlier launch cannot satisfy its credential assertion. It passed eight times under `-race`. The full `APERTURE_TEST_DISPLAY=headless go test -p 1 -timeout 35m ./cmd/... ./desktop/... ./internal/...` run passed, including fresh browser and workspace packages. The parallel failures remain a reliability concern. `go vet ./...`, `npm run docs:check` and `npm run docs:test` passed.

### Desktop and takeover

- With `APERTURE_TEST_HEADED=1` and `APERTURE_TEST_DISPLAY_VISIBLE=1`, all five headed Go tests passed. They covered background selection and Show, scoped launch, natural input, sequential Runs with polling, and load-more provenance.
- Two completed `go run ./.scratch/aperture-expansion/probes/joint -set visible` probes on Chrome 159 agreed. Both no-startup-window and offscreen variants rendered, preserved focus at launch and navigation, and activated on Show. Neither passed the full focus test for popups, alerts and new tabs. Show preserved the corrected 1280 × 720 content area. A separate attempt had failed focus sampling under load. Background stays opt-in.
- Playwright exercised the live Browser desk against an isolated service. Show preserved verified geometry from both window and background. A Docker worker page reported exactly one click from the screencast, and releasing human control removed the viewer. This automated check replaced hand interaction. The final run passed all three flows and launch setup after correcting the initial control assumption and retrying a browser launch failure.
- Packaged to a temporary directory with `go run ./cmd/aperture-package --output <app>` and ran `go run ./cmd/aperture-desktop-smoke --app <app>`. The repaired harness provides a fresh launch secret and verifies 28 MCP tools. WebKit boundaries, Wails window, second-launch handoff, startup error window, external opener stub, CLI and shutdown passed.
- External distribution remains blocked. Keychain reported zero valid code-signing identities. Developer ID signing, notarization, Gatekeeper, signed notification delivery and clean-machine installation remain unverified.
- Implementation and verification by `gpt-6.3-astra`. Sol delegation was unavailable in this session. No new independent review.

## Post-Wave 4 worker activation fix, gated verification & benchmark · 2026-12-12

Completed remaining non-visible verification gates, resolved latent failures exposed by running previously skipped Docker `fingerprint` and Native Canvas suites, fixed the Wave 4 screencast zero-frame race, and benchmarked Aperture against `ego-browser` (`ego-lite` `v2.2.1`):

- **Runtime & test repairs**:
  - **Docker `fingerprint` startup & tab activation**: `docker/entrypoint.sh` starts Chrome with an initial `about:blank` tab while [launch.go](../internal/browser/launch.go) opened a new `retainedTarget` via [session.go](../internal/browser/session.go) without retiring startup `about:blank` or activating non-background worker/headless tabs, leaving the active session page with `document.visibilityState === "hidden"` and `outerWidth/outerHeight === 0` (stalling `Input.dispatchMouseEvent(mouseMoved)` ~5s/call and dropping clicks). Retired worker startup `about:blank` targets alongside scoped Runs via shared [retireRestoredTargets](../internal/browser/run_scope.go), activated worker/headless tabs in `openPage` (with bounded cleanup on failure) and deterministic fallback activation in `closePage` (`syncPages` before activating), restricted cancellation `Page.stopLoading` in [actions.go](../internal/browser/actions.go) to the actively navigated target, and extended unit + live worker regression tests (`worker_test.go`, `launch_integration_unit_test.go`, `dispatch_tracking_test.go`). Implemented and updated by `gpt-6.2-sol` (`high`); reviewed by `gpt-6.3-astra` (`ultra`) and `claude-opus-5-5` (`ultrathink`), with all review findings resolved and retested.
  - **Screencast recording (`capture.go`, `screencast_test.go`)**: unified frame counting under atomic `recorder.frames`, prioritized zero-frame `RECORDING_ERROR` messages ahead of empty-input `ffmpeg` exit failures, and replaced fixed 350ms test sleep with bounded atomic frame polling.
  - **Native Canvas workspace test (`native_canvas_integration_test.go`)**: removed legacy `"mode": "persistent"` from `profile.create` test input so strict `ProfileInput` validation exercises the full native Canvas lifecycle.
- **Wave 3 & Wave 4 status sync**: Confirmed Wave 3 (`28f9df5`, Tickets `16-0`–`23`: proxy entity/paste/rotation/strict mode, native credential relay, groups/bulk/templates/trash, cookie/CSV/archive transfer, What Sites See) and Wave 4 (`3e6c735`, Tickets `24`–`27`: element picker, SSE stream, retention settings, takeover display) qualification in [.scratch/aperture-expansion/issues/](../.scratch/aperture-expansion/issues/) (`16-0`–`26` done in headless/isolated/worker suites; `27` done headless with visible batch pending user go-ahead).
- **Verified checks (post-final-code-edit, 2026-12-12)**:
  - `gofmt -l ./cmd ./desktop ./internal` and `go vet ./...`: clean.
  - `go test -race -count=1` across all non-browser packages: `cmd/aperture` (`3.876s`), `cmd/aperture-desktop` (`3.805s`), `desktop` (`3.059s`), `internal/agent` (`168.001s`), `internal/api` (`48.249s`), `internal/domain` (`1.343s`), `internal/launch` (`1.764s`), `internal/proxyrelay` (`1.368s`), `internal/release` (`13.568s`), `internal/store` (`101.322s`), `internal/tzdata` (`1.227s`), `internal/uploads` (`1.247s`), and `internal/workspace` (`297.067s`): all passed.
  - `APERTURE_TEST_DISPLAY=headless APERTURE_TEST_FINGERPRINT=1 APERTURE_FFMPEG_PATH=$HOME/Library/Caches/ms-playwright/ffmpeg-1011/ffmpeg-mac APERTURE_TEST_RECORDING=1 APERTURE_TEST_NATIVE_CANVAS_V1_EXPORT=$HOME/.cache/aperture-native-rendering/150.0.7871.186/build/native/export APERTURE_TEST_BROWSER_SETUP=1 go test -v -count=1 -timeout 35m ./internal/browser`: **passed (`924.161s`)**; only the 4 subprocess helper tests (`TestHungEncoderHelper`, `TestRuntimeCloseExitHelper`, `TestCrashBeforeNativeOwnerPublicationHelper`, `TestSlowDockerHelper`) and 5 visible/headed desktop-gated tests (`TestBackgroundPageSelectionDoesNotActivateNativeWindow`, `TestHeadedWorkspaceLoadMorePreservesDetailBudgetAndProvenance`, `TestNaturalSequentialPracticeFieldsHeaded`, `TestHeadedScopedNativeLaunch`, `TestHeadedWorkspaceSequentialRunsWithStatePolling`) skipped.
  - `APERTURE_TEST_DISPLAY=headless APERTURE_TEST_NATIVE_CANVAS_V1_EXPORT=... APERTURE_TEST_DISPATCH_CLASSIFICATION=1 go test -v -count=1 ./internal/workspace -run 'TestRealNativeCanvasWorkspaceLifecycle|TestRealActDispatchClassification'`: **passed (`111.816s`; `12.48s` + `99.19s`)**.
  - `APERTURE_TEST_DISPLAY=headless APERTURE_TEST_NATIVE_CANVAS_EXPORT=$HOME/.cache/aperture-native-rendering/150.0.7871.186/build/native/export npm run test:e2e`: **49 passed, 0 skipped (`6.0m`)** (including `native-canvas.spec.ts`, Wave 3 `proxies`, `groups-bulk-templates-trash`, `transfer-identity`, and Wave 4 `picker`, `events`, `retention` specs).
  - Isolated external CDP qualification (`npx playwright test --config tests/external/playwright.config.ts --reporter=list` against ephemeral `aperture serve`): **3 passed (`18.5s`)**.
- **Head-to-head agent benchmark vs `ego-browser` (`ego-lite` `v2.2.1`, local form fixture, 7 runs/metric, `errors: 0` across all engines)**:
  - **Interactive observe/snapshot**: Aperture `chromium` headless HTTP `session.observe` (`interactiveOnly`, `omitState: true`) `20.1ms` median (`16.2–26.7ms`) vs `ego-browser` in-process JS timer `30.4ms` median, `ego-browser --session snapshot` `318.8ms` median (`15.9x` faster), and `ego-browser` cold CLI `561.5ms` median (`27.9x` faster).
  - **Full turn (navigate + 4 fills + 2 clicks + trailing observe)**: Aperture `chromium` headless HTTP `session.batch` `258.2ms` median (`233.8–360.3ms`), MCP stdio `298.8ms` median (`249.3–344.6ms`), cold CLI `519.1ms` median (`481.8–624.8ms`) vs `ego-browser nodejs` in-process timer `351.2ms` median, `--session nodejs` `631.0ms` median (`2.4x` faster HTTP, `2.1x` faster MCP), and cold CLI `930.3ms` median (`1.8x` faster).
  - **Cold launch**: Aperture `session.quick` (`chromium`) `3813.4ms` (spawns isolated Chromium process) vs `ego-browser` first-turn `TaskSpace` creation `1522.3ms` (reuses resident `/Applications/ego lite.app`).
  - **Fingerprint engines (0 errors)**: `native-fingerprint` headless (`seed=1000` Canvas `ac8e6daf`, `seed=1001` Canvas `97bb4c40`) achieved `36.5ms`/`36.3ms` observe median and `767.0ms`/`854.6ms` full HTTP batch median (`8541.1–10385.5ms` cold launch); Docker `fingerprint` (`seed=1000` Canvas `3363a3cb`) dropped from broken `12012.9ms` (`7` click errors) before the fix to `199.6ms` observe median and `4798.9ms` full batch median (`11480.7ms` cold container+Xvfb launch, `errors: 0`).
- **Remaining explicit gates**:
  - **Visible/headed desktop batch (awaiting explicit user go-ahead per decision 37)**: `APERTURE_TEST_DISPLAY_VISIBLE=1` (`TestBackgroundPageSelectionDoesNotActivateNativeWindow`), `APERTURE_TEST_HEADED=1` (4 headed `internal/browser` tests), joint probe `-set visible`, Ticket 27 live UI Show/screencast inspection, and `npm run package:desktop` + `npm run test:desktop` window smoke.
  - **`BLOCKED(external)`**: Apple Developer ID code signing (`0 valid identities found` in Keychain), notarization, Gatekeeper verification, packaged macOS notification UI delivery on a signed bundle, and clean-machine install attestation.

## Wave 4 qualification (Tickets 24–27) · 2026-12-10

All Wave 4 workspace, browser runtime, API/CDP relay, desktop notification, and React UI features (Tickets 24–27 on top of `28f9df5`) underwent independent dual architecture/security/quality reviews (`gpt-6.2-astra` at `ultra` and `claude-opus-5-5` at `ultrathink`), followed by targeted repairs across every Must-Fix/P1 and Should-Fix/P2 finding and full headless/isolated verification on macOS (`Google Chrome 159.0.8154.59`, `Playwright 1.63.0`, `Puppeteer Core 25.13.0`):

- **Ticket 24 (Element picker)**: added row-relative `within` field candidate generation and cross-row ambiguity rejection in [picker_scripts.go](../internal/browser/picker_scripts.go) and [task.editor.tsx](../src/ui/task.editor.tsx), observation-reference iframe chain reconstruction, direct `elementFromPoint` resolution inside same-origin child iframes, open-shadow propagation along iframe steps, active-page enforcement, timed `Overlay.hideHighlight` cleanup, preview metadata isolation (`?pick=1` via `PreviewWithMeta`), and `allowedOrigins` aligned to `1..32`.
- **Ticket 25 (SSE stream & UI refresh)**: replaced `EventBus` lock-inversion close handling and slice-shift ring with a circular ring buffer, fixed initial `ready` replay cursor semantics (`StartID`) and first-connect refresh, preserved `visibilitychange` refreshes when SSE is healthy, emitted generic `state` events on all non-read commands (including non-replayed partial writes), archive imports, and proxy checks, switched `desktop/notifications.go` to `15s` fallback polling when event wakes are active, fixed `activeProfiles` filtering on fallback selection, omitted read-only `retention` in E2E settings restoration, and isolated pre-Ticket-25 mocked-state polling E2E tests via `/api/events` route abort.
- **Ticket 26 (Retention & compatibility)**: kept legacy stored `CollectionSpec` JSON decoding lenient while validating strict JSON on `task.save` / `task.preview`, recorded `pruned-operation` tombstones for settled proposal prunes so workspace startup recovery never rejects them, extended transitive `RepeatOfRunID` and legacy `Result.ArtifactIDs` protections, unified `90/180/90` defaults and `[1, 3650]` clamping, batched execution in 50-item chunks under `context.WithoutCancel`, allowed matching retries and the scheduler to resume `retention-plan/active`, stripped request tombstones, and ran daily scheduled pruning on a shutdown-tracked goroutine.
- **Ticket 27 (Takeover screencast)**: added atomic `screencastEpoch` frame invalidation on navigation, child-frame origin verification and post-navigation origin revalidation, serialized viewer/input teardown in `ScreencastSession.Close`, a priority WebSocket channel preventing `mouseUp`/`keyUp`/IME drops, `requestAnimationFrame`-throttled hover pointer moves, decoded `<img>` coordinate mapping, and non-passive wheel listeners.
- **External CDP relay (Chrome 159 + Puppeteer `25.13.0`)**: preserved client `Target.setDiscoverTargets` `filter` handling in [cdp_relay.go](../internal/api/cdp_relay.go) so closing Chrome 159 `tab` targets deliver `Target.targetDestroyed` when `filter: [{}]` is active while preserving default filtering for absent filters, and updated [tests/external/qualification.spec.ts](../tests/external/qualification.spec.ts) to `proxyLine`.
- **Verified checks (post-final-code-edit)**:
  - `gofmt -l ./cmd ./desktop ./internal`, `go vet ./...`, `npm run typecheck`, `npm run check` (`97` formatted, `93` linted), `tests/external/*.ts` `tsc`, and `npm run build`: all passed.
  - `go test -race -count=1`: `internal/domain` (`2.17s`), `internal/tzdata` (`1.51s`), `internal/proxyrelay` (`1.73s`), `internal/uploads` (`1.70s`), `internal/store` (`162.08s`), `internal/workspace` (`289.19s`), `internal/launch` (`4.62s`), `internal/agent` (`116.43s`), `internal/api` (`38.20s`), `desktop` (`3.36s`), `cmd/aperture` (`3.55s`), and `cmd/aperture-desktop` (`3.60s`): all passed.
  - `APERTURE_TEST_DISPLAY=headless go test -count=1 -timeout 25m ./internal/browser`: passed (`767.60s`; `TestOfficialChromeForTestingSetup` skipped without `APERTURE_TEST_BROWSER_SETUP=1`).
  - `APERTURE_TEST_DISPLAY=headless npm run test:e2e`: **48 passed, 1 skipped** (`5.7m`; Native Canvas UI case skipped cleanly without installed bundle).
  - Isolated external CDP qualification (`npx playwright test --config tests/external/playwright.config.ts --reporter=list` against ephemeral `aperture serve`): **3 passed (`18.9s`)**.
  - Headless agent workflow microbenchmark (`session.batch` + `omitState: true` + `interactiveOnly: true` on local form fixture): `observe_interactive_omitState` median `17.4ms`, `observe_full_omitState` median `21.7ms`, HTTP `session.batch` (navigate + 6 form actions + observe) median `249.3ms`, MCP stdio batch median `288.9ms`, CLI cold batch median `363.5ms` (cold Chromium `session.quick` launch ~`3.0s`; Go workspace projection benchmarks: `1.49ms/op` / `2.21ms/op`).
- **Remaining explicit gates**: **Ticket 27 headed visible qualification batch remains PENDING** (recorded in [.scratch/aperture-expansion/issues/27-takeover-display.md](../.scratch/aperture-expansion/issues/27-takeover-display.md)), Docker `fingerprint` worker suites require a running Docker daemon, Native Canvas UI verification requires the Native Canvas bundle, and `APERTURE_TEST_BROWSER_SETUP=1` remains opt-in.

## Wave 2 qualification and agent batch optimization · 2026-12-10

All Wave 2 runtime, workspace, HTTP, agent CLI/MCP, Playwright UI, and external CDP features were independently reviewed (`gpt-6.2-astra` at `ultra` and `claude-opus-5-5` at `ultrathink` against baseline `234ae8a` plus Wave 2 / latency changes), corrected across P1/correctness findings, and qualified in headless/isolated execution on macOS:

- **Security, durability, and protocol repairs**: enforced caller `Principal` scope on `GET /api/sessions/{id}/preview.jpg`, unified all `tokenRegistry` disk writes under `saveMu` without pre-write `LastUsedAt` mutation, restored `PRAGMA synchronous=FULL` on the SQLite writer while applying DSN `query_only=1` + `busy_timeout=5000` to all pooled read connections and moving `AttentionSources` reads onto the read pool, removed cached bundle signature skipping so `verifyNativeCanvas` always hashes on launch, bound `requestId` action/batch replay to caller principal while ignoring replayed historical `scope_violation` control revocations, added batch upload secret redaction and partial `dialog` policy prefix persistence, omitted untrusted observation dumps from durable `act-outcome` storage, preserved `batch {completed, total}` and `operationId` across HTTP/CLI/MCP errors, fixed Darwin exiting-child `EIO`/`EINVAL` handling in `enumerateProcessCommands`, switched CDP target relay URL checks to an explicit safe-scheme allowlist, and omitted `state` on `omitState: true` while refreshing live single-session fields.
- **Verified checks (post-fix)**:
  - `go test -race -count=1 -skip TestSuccessfulResponseLargerThanFormerLimit ./internal/domain ./internal/store ./internal/uploads ./internal/api ./internal/agent ./internal/workspace ./cmd/... ./desktop/...` and `go test -count=1 ./internal/agent -run TestSuccessfulResponseLargerThanFormerLimit`: all passed (`domain` 1.2s–1.3s, `store` 56s–67s, `uploads` 1.1s, `api` 35.3s, `agent` 46.1s + 1.97s 10x lock stress, `workspace` 174.8s, `cmd`/`desktop` ok).
  - `APERTURE_TEST_DISPLAY=headless go test -count=1 -timeout 20m ./internal/browser`: passed (`511.970s`; worker/headed-only cases skipped).
  - `APERTURE_TEST_DISPLAY=headless npm run test:e2e`: **42 passed, 1 skipped** (`4.5m`; Native Canvas UI case skipped cleanly without bundle).
  - Isolated external CDP qualification (`npx playwright test --config tests/external/playwright.config.ts` against ephemeral `aperture serve` with Playwright `1.63.0` and Puppeteer Core `25.13.0`): **3 passed (`15.1s`)**, covering popup, OOPIF, dialog, Blob download artifact, download-policy refusal, identity refusal, disconnect, token revoke, and Browser desk takeover.
  - `npm run check` (`79` formatted files, `75` linted), `npm run typecheck`, `npm run docs:check`, `npm run docs:test`, and `npm run build` (`vp build` + `go run ./cmd/aperture-build`): passed.
- **Remaining explicit gates**: headed display/takeover visual checks, packaged macOS app notifications (`desktop/` bundle ID) and Apple Developer ID signing/notarization, Native Canvas runtime E2E with bundle installed, and Docker `fingerprint` worker runs while the local Docker daemon is stopped.

## Documentation and feature coverage · 2026-10-23

The [documentation audit](documentation-validation.md#23-october-2026-current-source-documentation-audit) records corrected instructions, broader link checks and the interactive explorer check. The [earlier feature-coverage review](documentation-validation.md#23-october-2026-feature-coverage-and-product-optimization) records feature mapping, diagrams and the Opus 5.5 product consultation. Neither reruns application, competitor or release qualification. Use [Features](FEATURES.md) and [Support](SUPPORT.md) to distinguish present code from dated acceptance.

## Retained expansion qualification

The October 23 documentation audit found parent-run logs that supersede earlier implementer notes saying the Wave 2 tests were only written. These are retained evidence, not checks rerun by the documentation audit. The logs do not identify a complete source snapshot and cannot qualify the current tree.

| Retained evidence | Recorded outcome and limit |
| --- | --- |
| [External-client suite](../.scratch/aperture-expansion/qualification/wave2-external.txt) | Two attachment cases failed; the Browser desk case passed. Exit 1. Playwright was refused a page CDP session, and Puppeteer could not find a browser target. Download checks did not complete. |
| [UI suite](../.scratch/aperture-expansion/qualification/wave2-e2e.txt) | 36 passed, six failed and one skipped. Failures cover Attention reconciliation, practice feedback, collection paging, pending-save behavior, Task recovery and uncertain-write recovery. |
| [Browser package](../.scratch/aperture-expansion/qualification/wave2-browser.txt) | Failed with multiple test failures and a nil-pointer panic. The [October 11 repair record](../.scratch/aperture-expansion/qualification/wave2-fixes.md) reports targeted fixes and passing individual reruns, explicitly excluding a complete package, UI or external-client rerun. |
| [Workspace, agent and API packages](../.scratch/aperture-expansion/qualification/wave2-workspace-real.txt) | All three packages passed in that recorded run. This does not replace browser or client qualification. |

A final passing suite and exact candidate identity are still required. Keep the older native, UI and packaged evidence below within its original scope.

## Production expansion · 2026-10-03

The [production expansion validation record](../.scratch/aperture-production/validation.md) tracks the current Tasks/Runs, browser, security and release work, including failed attempts and their repairs. It distinguishes controlled local acceptance from the exact candidate's release gates and external qualification. Earlier dated results below retain their original scope.

## Optional input pacing · 2026-10-03

The [input-pacing verification record](input-pacing-validation.md) covers the temporary Fast/Natural choice, saved website rules, effective mode/source and their ergonomic review. The final run passed **71 Go tests**, **7 UI journeys**, selected race checks, vet, frontend/build/docs checks and the rebuilt Wails desktop smoke with **13 MCP tools**. It records four Go skips, prior intermittent failures, Claude consultation timeout and exact review/runtime limits. This is evidence for the optional pacing change in the shared working tree.

## Defect review and optimization · 2026-10-03

The [review report](review-2026-10-03.md) records 30 confirmed regressions in the Wails/Go migration and their repairs. Fixes are uncommitted. The final local browser, UI and package integration checks passed; the intermittent observation below remains unresolved.

- `go test -race ./cmd/... ./desktop/... ./internal/... -count=1 -timeout=180s` passed after integration, including the real native-browser tests. `go vet ./cmd/... ./desktop/... ./internal/...`, `npm run typecheck`, `npm run check`, `gofmt -l cmd desktop internal` and `git diff --check` passed.
- New workspace regressions exercise concurrent lease acquisition, control cancellation, append preservation, proposal retry convergence, independent settings patches, browser-loss recording cleanup, atomic artifact registration, receipt-storage failure, legacy checkpoint ordering, strict tagged commands, Unicode limits, and shutdown during an active command. The concurrent workspace tests also passed ten repetitions under the race detector.
- Native identity tests compare the exposed UA major with the running browser and verify `navigator.language`, Intl locale and HTTP `Accept-Language`. They preserve the engine's low/high entropy UA data, including architecture, bitness, platform version and full version list. A canceled first page configuration is retried by a fresh inspection.
- `npm run test:fingerprint` passed the full native and Docker browser suite after the last fix. `APERTURE_FFMPEG_PATH=... npm run test:recording` passed real WebM creation using an isolated temporary FFmpeg installation, which was then removed. The encoder is not bundled. The hung-encoder regression separately verifies bounded shutdown when the encoder consumes no input.
- `npm run build` and the final `npm run test:e2e` passed, including all **five** UI journeys. `npm run test:desktop` rebuilt the **23 MB**, unsigned Intel macOS app and passed its real Wails window, single-instance activation, visible startup failure, native external-link route, local API/UI, 12 MCP tools, CLI and clean shutdown.
- A matched 1,000-record State benchmark ran 20 iterations three times with each projection/storage implementation and the same fake browser. The original code took **41–46 ms/read**, **8.4–8.5 MB/read**, and about **52,422 allocations/read**. The repaired path took **11–13 ms/read**, about **2.6 MB/read**, and **11,205 allocations/read**. These are controlled projection/storage measurements, not total application memory or end-to-end agent latency.

One initial UI run rejected the second natural fill with `stale_observation` (focus changed). Two subsequent full UI runs passed. A headed reproduction with the same fields/text and concurrent State/PNG polling every 200 ms passed **10/10**, in addition to three earlier runs without polling. A final `APERTURE_TEST_HEADED=1 go test -race ./internal/browser -run TestNaturalSequentialPracticeFieldsHeaded -count=1 -timeout=60s` also passed. The original trace did not capture the target's focused element, so these results do not establish the cause or rule out a product race. The strict focus guard remains; errors now distinguish failed CDP focus inspection from an actual focus mismatch. The UI test explicitly selects natural input and saves target observations/screenshots on failure. The headed regression is opt-in through `APERTURE_TEST_HEADED=1`, with display checks.

Official Chrome for Testing 154.0.8037.92 installation was verified in an isolated directory. A local fixture separately checks repair of a corrupt same-version installation without replacing files used by a running browser. External platform accounts, anti-bot acceptance, paid proxies, signed distribution and other operating systems remain outside this review's runtime evidence.

The repository-wide `npm run docs:check` was also run during concurrent documentation work. Its latest result reports five links to the still-missing `docs/guide.md` and `docs/assets/README.md`. That separate work was preserved; the application integration results above do not imply that the documentation check passed.

## Wails 3 and Go migration · 2026-10-03

Environment: Intel macOS 15.7.5, Go 1.26.5, React 19.3, TypeScript 7.0.2 and Vite+ 1.0.0. Native and fingerprint tests use controlled local pages. External accounts, paid proxies and anti-bot detector benchmarks were not used.

- `npm ci`, `npm run typecheck`, `npm run check` and `npm run build` passed after removing the Electron/Node controller and its dependencies. The app bundle contains the Go/Wails host, React assets and Docker build inputs; it does not ship Node or Electron.
- `npm test` passed Go command, storage, HTTP, MCP, browser and compatibility tests. The workspace suite recreates legacy SQLite/AES-GCM layouts and verifies lock exclusion, lease races, uncertain writes, cleanup, capacity and provenance. A real native browser test covers actions, observation, extraction, verification, PNG, natural input and an authenticated proxy. A separate `APERTURE_FFMPEG_PATH=... npm run test:recording` passed real WebM creation with a temporary local FFmpeg binary; that package was removed again by `npm ci` and is not shipped.
- `npm run test:e2e` passed all **five** Playwright UI journeys against the Go server after the final workspace changes: settings/engine handling and executable setup copy, research provenance and exports, checkpoint restore, and uncertain write verification after session replacement.
- `npm run test:browser` and `npm run test:fingerprint` passed on both engines. Beyond seeded identity, locale/timezone, Unicode action, screenshot, persistent website state and cleanup, controlled tests switched and closed real pages, rejected an old-page reference, and uploaded a named file. The fingerprint path is a real Linux worker, not a detector acceptance test.
- `npm run test:desktop` rebuilt the Intel macOS Wails app and passed a packaged smoke: real window, local API and React UI, 12 packaged MCP tools, CLI and clean shutdown. The app is unsigned and targets macOS 15+. The stripped, unpacked bundle measured **23 MB** with `du -sh` on this host; Chrome and optional FFmpeg are external installations. The production bundle omits frontend source maps.

Additional opt-in tests downloaded and verified official Chrome for Testing 154.0.8037.92 in an isolated directory, routed fingerprint-worker traffic through an authenticated proxy, and compared real QWERTY same-finger versus opposite-hand key intervals. A local empty-workspace measurement after caching engine discovery was about 0.25 seconds for the first `/api/state` request and 0.002–0.004 seconds for four immediate warm requests; these are local request timings, not end-to-end agent latency benchmarks. The tests do not establish equivalent anti-detection behavior, external account safety, cross-OS builds or commercial redistribution readiness.

An architecture review found that Proposal and Receipt rows could be updated separately during dispatch and recovery. The Go port now commits paired transitions atomically; repeated tests inject the two legacy half-written states and race approval against rejection. **After this correction**, `npm run typecheck`, `npm run check`, `npm test`, `go vet`, `go test -race ./internal/...`, `npm run build`, all five Playwright journeys, the Docker fingerprint test and packaged desktop smoke passed again.

## Earlier Electron/TypeScript draft

The original first-draft evidence below describes `c0714af`. The subsequent [review-fix record](REVIEW_FIXES.md) records **98 tests**, five verified UI journeys, both browser engines and the rebuilt packaged desktop app, plus Claude Opus 5.5 cross-verification and final approval for that earlier patch. The natural-input follow-up at the end records the latest **117-test** run; [Natural input](NATURAL_INPUT.md) documents its behavior and scope.

Environment: Intel macOS, Node 26.5.0, Electron 44.5.1, native Chromium 153.0.8010.12 and fingerprint Chromium 150.0.7871.186 in Docker. Local controlled fixtures contain synthetic English/Chinese records and practice notes. No external account posting, CAPTCHA provider, paid proxy or detector benchmark was used.

Final integration status: **passed on 2026-10-03**.

- Production build and TypeScript checks passed.
- `APERTURE_TEST_FINGERPRINT=1 npm test`: **44 tests passed across five files; no skips**.
- `npm run test:browser`: both actual engines passed the full HTTP/browser workflow; results survived workspace restart; zero external-account actions.
- `npm run test:e2e`: **two complete UI journeys passed**.
- Packaged `test:desktop`: real Electron window and Chromium, durable profile/reload, actual PNG/WebM capture, artifact retrieval and generated MCP connection passed.
- Package checks confirmed private/reference/test directories are excluded and packaged executable code matches the final build.
- Independent visual finish verdict: **ship**, after correcting feedback that obscured manual controls.

## Evidence

| Layer | Executed checks |
| --- | --- |
| Workspace | Durable profile/secret handling; launch and capacity races; takeover, cancellation and stale grants; declared-write deduplication, changed drafts, lost responses and killed-controller recovery; provenance, safe exports and corruption-preserving restore; manual-attention idle behavior |
| Native browser | Actual persistence, Unicode, stale references, native selects, upload names/bounds, authenticated HTTP proxy use and no direct fallback; real PNG/WebM; cancellation and scoped orphan cleanup; atomic extraction provenance |
| Fingerprint worker | Actual same-seed restart and different-seed measurements; persisted state; authenticated proxy use; scoped container cleanup; Docker discovery under a Finder-like PATH |
| HTTP/MCP | Host/origin/auth protections, exclusive workspace ownership and real stdio MCP commands through HTTP |
| Complete browser flow | Both engines: create/start/observe, bilingual collection/export, takeover, approved write, duplicate suppression, uncertain commit/readback, screenshot, stopped checkpoint/new-profile restore and application restart |
| UI | Real profile → browser → five records → export/download → reload → screenshot → stop → checkpoint/restore; uncertain-write reconciliation after replacing a session; desktop and narrow layout with no horizontal overflow |
| Desktop | Actual packaged Electron window and browser, local service, durable profile/reload, PNG/WebM creation and retrieval, and generated MCP configuration connecting to an agent client |

## Independent review

Standards and Spec reviews ran independently against the actual implementation and 40-story specification. They identified four material issues, all corrected and verified before final integration:

1. Suppressed browser shutdown errors could release a profile too early. Preserve an explicit cleanup reservation and original control ownership until termination is acknowledged; show Retry stop and block profile mutation/relaunch while cleanup is pending.
2. Profile name limits drifted between core and HTTP, making long duplicated names uneditable. Share one 100-character limit and reserve suffix space for generated names.
3. Truncated public observation values weakened reviewed-draft binding. Use a separate complete internal draft digest and retain bounded public observations.
4. The UI disabled uncertain-outcome verification after replacing a session. Permit read-back in a live session of the same profile; keep approval pinned to the original session.

The review considered local UI bootstrap under the documented same-OS-user trust boundary. It found no concrete hostile-website bypass of Host/Origin/Sec-Fetch protections. The application does not claim protection against another process already running as the workspace owner.

## Interface review

Actual captures are in ignored `.impeccable/review/desktop-empty.png`, `desktop.png` and `mobile.png`. The primary screenshot round was inspected at desktop and narrow widths. The one prescribed detector pass returned no primary findings and 137 advisory design-token documentation notices. The visual system is recorded in DESIGN.md and `.impeccable/design.json`; no stock or generated illustration is used.

The independent visual review initially returned **fix** because transient notifications covered manual controls. Feedback and progress now occupy their own in-flow strip. The post-fix verdict returned **ship** for that scored correction, with no remaining material findings or introduced regressions.

The packaged application keeps application files unpacked so browser/encoder helper executables have real filesystem paths. The packaged smoke specifically validates optional recording; a startup-only test would not establish this capability. Native and worker shutdown failure regressions retain ownership and retry safely. A separate `tsx` child-process test verifies private draft hashing under the development transpiler as well as the production build.

## Coverage and limits

Stories 1–8 are exercised through workspace/runtime/profile UI flows; 9–18 through runtime, control and UI journeys; 19–22 through real collection/export persistence; 23–28 through proposal, failure and restart checks; 29–33 through artifacts/checkpoints/resources/lifecycle; 34–40 through authenticated adapters, manual handoff, UI, setup and desktop checks. This mapping describes tested behavior, not universal coverage of arbitrary websites or operating systems.

Known limitations remain explicit: the experimental fingerprint preset disables broken upstream canvas spoofing and uses software graphics; native Chromium preserves host rendering identity. No external-platform support matrix, anti-bot pass rate, ban-safety outcome, customer demand or commercial advantage has been proven. Source/binary redistribution, worker sandbox hardening, signing/updating, billing and automatic CAPTCHA providers are tracked outside the local first draft.

Repeat the documented commands from README after code/engine changes. Fingerprint tests require Docker and the built worker image. The ordinary test command skips the fingerprint cases deliberately; run the opt-in command for full engine coverage.

## Natural-input follow-up — 2026-10-03

The input follow-up replaces fixed-step pointer movement and uniform text insertion with the behavior documented in [Natural input](NATURAL_INPUT.md).

- Production build, TypeScript checks and worker shell syntax passed.
- Final `APERTURE_TEST_FINGERPRINT=1 npm test`: **117 passed across 11 files, no skips**, including all 19 new input cases against the final source and rebuilt worker.
- `tests/natural-input.test.ts` adds 19 controlled-browser cases: 16 native and three fingerprint-worker cases. The page records actual trusted events; checks cover pointer geometry and distance/time velocity variation, varied key timing, physical US keyboard/Shift events, exact Unicode text, cancellation cleanup, focus changes, navigation, scrolling, and an offscreen bordered click target.
- Both engines passed the complete HTTP/browser smoke workflow with profile interaction changed to `natural` in an isolated copy of `scripts/browser-smoke.ts`: five records, Unicode, stale-control rejection, approved publication, uncertain-write reconciliation, no duplicate submissions, screenshot, checkpoint restore and workspace restart. No external account actions occurred.
- Real worker testing exposed an Xvfb cursor reset that injected an extra event before the first gesture. The rebuilt image initializes the native cursor before Chrome and uses `-noreset`; setup and launch require `io.aperture.input.origin=x11-corner-v1`. The original movement assertions then passed unchanged.
- The complete HTTP flow also reproduced two final-click timeouts in three fresh worker profiles with a 400 ms allowance. Restoring the established 1,500 ms browser actionability budget resolved the failure; the full natural fingerprint workflow then passed.
- Independent source review covered the input module and worker initialization. Isolated browser checks also confirmed shadow-root focus, deliberate navigation, modifier cleanup, retained Shift runs and removal of the initial locator trial-click jump.
- The final packaged desktop smoke passed with a real Electron window/browser, durable profile, PNG/WebM capture and generated MCP connection. Package checks confirmed current server/UI/runtime/worker files and exclusion of private, reference and test directories.

These fixtures verify input behavior and application integration. They do not establish equivalence to a human operator or an anti-bot acceptance rate. The keyboard model currently assumes US-QWERTY; native IME composition and other physical layouts remain outside its modeled behavior.
