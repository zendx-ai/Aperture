# Validation record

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
