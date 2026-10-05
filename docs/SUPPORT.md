# Supported scope and evidence

The current implementation uses Go for the controller and Wails 3 for the desktop shell. Target websites run in separate native Chromium or Linux fingerprint Chromium processes. The desktop webview does not determine website fingerprint behavior.

## Environment matrix

| Surface | Documented local evidence | Limits |
| --- | --- | --- |
| Local HTTP/CLI/MCP and React UI | Go migration and subsequent defect checks on Intel macOS | Loopback, one workspace owner; remote hosting and team roles are future work. |
| Packaged Wails desktop | Historical Intel macOS 15+ migration smoke; new candidate inventory and exact-artifact gate machinery | Unsigned candidates remain developer builds. Final production candidate smoke, signing/notarization and clean-machine install evidence are separate gates. Windows, Linux desktop and Apple Silicon distribution are not qualified here. |
| Native browser | Actual regular Chrome fixtures cover actions, persistence, upload, process recovery and isolated renderer targets | New profiles use regular Chrome and system Keychain. Testing, custom and legacy engines carry explicit qualifications. A maintained engine label is not a release certificate. |
| Fingerprint browser | Historical pinned Linux worker fixtures; current opt-in controls require explicit experimental acknowledgment | Experimental no-sandbox worker; source/redistribution and continuing security qualification remain unresolved. It is excluded from the supported native release gate; see [engine notice](../docker/ENGINE-NOTICE.md). |
| Native Canvas privacy | Passed on the current Intel Mac: source build, 5,278 rendering checks, installed lifecycle and UI | Intel macOS source build only. Canvas text variation retains actual host identity and GPU; see [native engine](../engine/README.md). |
| Native trusted UI boundary | Real WebKit fixtures blocked script/form/popup/redirect/direct and lab navigation; native artifact/blob downloads and cancellation were exercised on the evolving source | Wails beta.27 native delegate adapter fails closed if its expected native surface changes. Repeat exact-candidate smoke after final build/signing. |
| API access and support diagnostics | Real HTTP scope/rotation/revocation persistence tests, input cancellation/lease fencing, privacy allowlist and UI error/export journey | Local-user trust: scoped tokens do not sandbox arbitrary code already running as the workspace owner. Remote hosting and multi-user isolation are unsupported. |
| Recording | Opt-in WebM checks with an external FFmpeg executable | FFmpeg must be available; it is not bundled. Availability is shown by the running engine. |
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
| Release artifact, dependencies and external prerequisites | `npm run release:audit -- --checks --smoke` | [Release guide](RELEASE.md), [release ticket](../.scratch/aperture-production/issues/03-release-security-and-delivery.md) |
| Reader instructions and interactive explanation | `npm run docs:check`, `npm run docs:test` | [Documentation verification](documentation-validation.md) |

The commands identify repeatable checks; a row is not a claim that every command ran on every revision. [VALIDATION.md](VALIDATION.md) records the dated scopes and separates the earlier Electron evidence. The subsequent [defect review](review-2026-10-03.md) records its own working-tree status. [Documentation verification](documentation-validation.md) states exactly what this documentation change reran.

Read the [backlog](BACKLOG.md) for release gates: signed distribution, engine rights/updates, external workflow validation and commercial work. Automatic CAPTCHA providers remain backlog-only; manual attention and resume are available now.

## Distribution and updates

The release gate emits `PASS`, `FAIL` or `BLOCKED(external)` and exits nonzero unless all required gates pass. It verifies complete candidate hashes, exact source/build identity, retained private source snapshot, notices, required native test execution, vulnerability results, final candidate smoke, Developer ID signing, notarization, Gatekeeper and identified clean-machine installation evidence. A zero scanner exit code, absent test match or skipped engine test cannot substitute for its actual result. Optional experimental-engine tests are kept separate and do not establish support when unrun.

There is no automatic updater. Follow the [manual verification, update and rollback procedure](RELEASE.md#update-manually-and-retain-a-recovery-path). Preserve both the previous application and its matching private workspace backup before a schema migration. Never use an older application to force-open a newer workspace schema.
