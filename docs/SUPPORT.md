# Supported scope and evidence

The Go controller serves a shared React UI. The Intel Mac desktop uses Wails 3. The Windows x64 desktop uses WinForms and Microsoft Edge WebView2. Target websites run in separate native Chromium or Linux fingerprint Chromium processes. The desktop webview does not determine website fingerprint behavior.

The historical gate report retained locally at `release/stable/gates.json` was generated on 2026-10-03 and records `productionReady: false`. It does not qualify the current working tree. Source coverage and older passing checks below are dated evidence, not a fresh release assessment.

## Environment matrix

| Surface | Documented local evidence | Limits |
| --- | --- | --- |
| Local HTTP/CLI/MCP and React UI | Go migration and subsequent defect checks on Intel macOS | Loopback, one workspace owner; remote hosting and team roles are future work. |
| Windows x64 desktop | A [Windows runner](RELEASE.md#windows-desktop) checks the archive, WebView2 navigation policy, private storage, CLI and a local Chrome practice session. | Unsigned preview. Requires .NET Framework 4.8, WebView2 Evergreen, Chrome and a private local NTFS workspace. No native Windows ARM build. |
| Packaged Intel Mac desktop | Historical Intel macOS 15+ migration smoke; new candidate inventory and exact-artifact gate machinery | Unsigned candidates remain developer builds. Final production candidate smoke, signing/notarization and clean-machine install evidence are separate gates. Windows, Linux desktop and Apple Silicon distribution are not qualified here. |
| [Linux server without a desktop](server.md) | Clean Ubuntu 24.04 x86-64 systemd containers without a GPU: installer, upgrade, reboot, headless and virtual-display Chrome, crash recovery, Docker worker and the Go browser and workspace suites. [Dated record](VALIDATION.md#linux-server-without-a-desktop--2026-12-31) | Not run on a rented VPS, ARM64, Debian or a GPU server. Packages install automatically on Debian and Ubuntu only. |
| Native browser | Actual regular Chrome fixtures cover actions, persistence, upload, process recovery and isolated renderer targets | New profiles use regular Chrome and system Keychain. Testing, custom and legacy engines carry explicit qualifications. A maintained engine label is not a release certificate. |
| Fingerprint browser | Historical pinned Linux worker fixtures; requires explicit selection of the experimental Linux engine | Experimental no-sandbox worker; source/redistribution and continuing security qualification remain unresolved. It is excluded from the supported native release gate; see [engine notice](../docker/ENGINE-NOTICE.md). |
| `persona-chromium` | Intel macOS source build, exporter checks and a local coherence run | Experimental. Intel macOS only; other platforms have no build. See the [engine guide](../engine/README.md). |
| Windows and voice | Local synthetic recordings, browser speech test doubles and reviewed multi-window collection. Tested local Freefall text adapter. | Recognition varies by language, device and model. Physical microphones, hosted providers and desktop-wide control are outside this evidence. [Setup and scope](voice-workflows.md) |
| Native trusted UI boundary | Real WebKit fixtures blocked script/form/popup/redirect/direct and lab navigation; native artifact/blob downloads and cancellation were exercised on the evolving source | Wails beta.27 native delegate adapter fails closed if its expected native surface changes. Repeat exact-candidate smoke after final build/signing. |
| [Fixed proxy exit IP](proxy-pools.md) | Local authenticated upstream, regular Chrome, agent scope enforcement, IP mismatch and a saved connection beyond the first 500 | Provider APIs were reviewed from documentation. No paid service or continuous IP enforcement was tested. |
| API access and support diagnostics | Real HTTP scope/rotation/revocation persistence tests, input cancellation/lease fencing, privacy allowlist and UI error/export journey | Local-user trust: scoped tokens do not sandbox arbitrary code already running as the workspace owner. Remote hosting and multi-user isolation are unsupported. |
| Recording | Opt-in WebM checks with an external FFmpeg executable | The app checks a synthetic JPEG frame through the VP8/WebM encoder before advertising recording. FFmpeg is installed separately. |
| External platforms | Generic browsing capability | Account-specific Reddit, REDnote, BOSS直聘 and Taobao workflows have no certification from local fixture tests. |

## Find the evidence for a workflow

| Workflow | Repeatable check | Owning evidence/source |
| --- | --- | --- |
| Profiles, leases, durable outcomes and restore | `npm test` | [Workspace tests](../internal/workspace/workspace_test.go), [Go validation](VALIDATION.md) |
| Real native browser actions and upload | `npm run test:browser` | [Browser tests](../internal/browser/runtime_test.go) |
| Worker behavior | `npm run test:fingerprint` with Docker and the built image | [Browser tests](../internal/browser/runtime_test.go), [engine notice](../docker/ENGINE-NOTICE.md) |
| Canvas and WebGL contracts | [Rendering test commands](../engine/tests/README.md) against an explicit browser executable | [Independent fixtures](../engine/tests/) and [rendering investigation](rendering-validation.md) |
| WebM capture | `npm run test:recording` with FFmpeg configured | [Browser tests](../internal/browser/runtime_test.go) |
| User workflow, exports and uncertain recovery | `npm run test:e2e` | [UI journeys](../tests/e2e/), [Go validation](VALIDATION.md) |
| Native desktop package and connections | Build with `npm run package:desktop`, then run `npm run test:desktop` on that unchanged candidate in an interactive Intel macOS 15+ session | [Packaged smoke](../cmd/aperture-desktop-smoke/main_darwin.go) |
| Release artifact, dependencies and external prerequisites | `npm run release:audit -- --checks --smoke` | [Release guide](RELEASE.md) |
| Reader instructions and interactive explanation | `npm run docs:check`, `npm run docs:test` | [Documentation verification](documentation-validation.md) |

The commands identify repeatable checks; a row is not a claim that every command ran on every revision. [VALIDATION.md](VALIDATION.md) records the dated scopes and separates the earlier Electron evidence. The subsequent [defect review](review-2026-10-03.md) records its own working-tree status. [Documentation verification](documentation-validation.md) states exactly what this documentation change reran.

Read the [backlog](BACKLOG.md) for release gates: signed distribution, engine rights/updates, external workflow validation and commercial work. External automatic CAPTCHA providers remain backlog-only; the built-in capability-based challenge solver runs locally for recognized click, slider and passive verification surfaces, and manual attention and resume remain available.

## Distribution and updates

The [engineering acceptance criteria](RELEASE.md#engineering-acceptance) require independent evidence for private data handling, profile separation, configuration integrity and client control. A known unresolved defect in those categories blocks a release recommendation. The external Apple and clean-install gates remain mandatory.

The release gate emits `PASS`, `FAIL` or `BLOCKED(external)` and exits nonzero unless all required gates pass. It verifies complete candidate hashes, exact source/build identity, retained private source snapshot, notices, required native test execution, vulnerability results, final candidate smoke, Developer ID signing, notarization, Gatekeeper and identified clean-machine installation evidence. A zero scanner exit code, absent test match or skipped engine test cannot substitute for its actual result. Optional experimental-engine tests are kept separate and do not establish support when unrun.

There is no automatic updater. Follow the [manual verification, update and rollback procedure](RELEASE.md#update-manually-and-retain-a-recovery-path). Preserve both the previous application and its matching private workspace backup before a schema migration. Never use an older application to force-open a newer workspace schema.

## Expanded agent surface

Current source includes client setup/doctor, credential-bound durable grants, return-to-agent recovery notes, the attention inbox, bounded observation/locators, wait/hover/select/dialog actions, upload/download artifacts, evaluation/diagnostics and exclusive external control. See [Architecture](ARCHITECTURE.md#agent-connections-and-recovery), [commands](reference/commands.md) and [Troubleshooting](TROUBLESHOOTING.md#agent-journey-and-browser-work). Their presence does not establish qualification across every engine or operating system. Re-run real browser, adapter and exact-package checks for the final candidate.

The [retained expansion qualification](VALIDATION.md#retained-expansion-qualification) records failed browser, UI and external-client batches plus bounded repairs. Those failures remain visible until the corresponding full checks pass on an identified candidate.

Proxy, fleet, portability, picker, event-stream, retention, and takeover capabilities from expansion waves 3 and 4 are in source; exact-candidate, visible-window, and signed-distribution qualification remain explicit gates. Native host identity is shared across profiles; profile isolation is not universal fingerprint uniqueness or a guarantee against website detection.
