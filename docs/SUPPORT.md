# Supported scope and evidence

The current implementation uses Go for the controller and Wails 3 for the desktop shell. Target websites run in separate native Chromium or Linux fingerprint Chromium processes. The desktop webview does not determine website fingerprint behavior.

## Environment matrix

| Surface | Documented local evidence | Limits |
| --- | --- | --- |
| Local HTTP/CLI/MCP and React UI | Go migration and subsequent defect checks on Intel macOS | Loopback, one workspace owner; remote hosting and team roles are future work. |
| Packaged Wails desktop | Intel macOS 15+ package smoke in the migration record | Unsigned; Windows, Linux desktop and Apple Silicon distribution are not certified here. |
| Native browser | Actual Chromium, actions, persistence, uploads, captures and proxy fixtures | Uses the actual host/engine identity. Installed engine versions can differ. |
| Fingerprint browser | Pinned Linux Chromium worker in Docker, seed and browser fixtures | Experimental preset, disabled upstream canvas spoofing, software rendering; see [engine notice](../docker/ENGINE-NOTICE.md). |
| Recording | Opt-in WebM checks with an external FFmpeg executable | FFmpeg must be available; it is not bundled. Availability is shown by the running engine. |
| External platforms | Generic browsing capability | Account-specific Reddit, REDnote, BOSS直聘 and Taobao workflows have no certification from local fixture tests. |

## Find the evidence for a workflow

| Workflow | Repeatable check | Owning evidence/source |
| --- | --- | --- |
| Profiles, leases, durable outcomes and restore | `npm test` | [Workspace tests](../internal/workspace/workspace_test.go), [Go validation](VALIDATION.md) |
| Real native browser actions and upload | `npm run test:browser` | [Browser tests](../internal/browser/runtime_test.go) |
| Worker behavior | `npm run test:fingerprint` with Docker and the built image | [Browser tests](../internal/browser/runtime_test.go), [engine notice](../docker/ENGINE-NOTICE.md) |
| WebM capture | `npm run test:recording` with FFmpeg configured | [Browser tests](../internal/browser/runtime_test.go) |
| User workflow, exports and uncertain recovery | `npm run test:e2e` | [UI journeys](../tests/e2e/), [Go validation](VALIDATION.md) |
| Native desktop package and connections | `npm run test:desktop` in an interactive Intel macOS 15+ session | [Packaged smoke](../cmd/aperture-desktop-smoke/main_darwin.go) |
| Reader instructions and interactive explanation | `npm run docs:check`, `npm run docs:test` | [Documentation verification](documentation-validation.md) |

The commands identify repeatable checks; a row is not a claim that every command ran on every revision. [VALIDATION.md](VALIDATION.md) records the dated scopes and separates the earlier Electron evidence. The subsequent [defect review](review-2026-10-03.md) records its own working-tree status. [Documentation verification](documentation-validation.md) states exactly what this documentation change reran.

Read the [backlog](BACKLOG.md) for release gates: signed distribution, engine rights/updates, external workflow validation and commercial work. Automatic CAPTCHA providers remain backlog-only; manual attention and resume are available now.
