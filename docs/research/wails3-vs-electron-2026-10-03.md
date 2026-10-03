# Wails 3 versus Electron for Aperture

> Historical pre-decision assessment. The user subsequently chose Wails 3 with a Go controller; [ADR 0001](../adr/0001-wails-go-runtime.md) records the current architecture. The recommendations and measurements below describe the earlier Electron draft.

Research date: 2026-10-03 (Asia/Singapore). This is a source and code assessment. Wails 3 has not been installed or run against Aperture.

## Decision

Keep the tested Electron shell for the current local release. A **Wails 3 shell around the existing Node controller** is feasible enough to prototype if shell memory or download size becomes an observed customer problem. A full Go rewrite of the controller is a much larger product change. Neither route improves website-visible browser identity: target sites would still run in the separate native Chromium or fingerprint Chromium worker.

Wails 3 is [currently beta](https://v3.wails.io/status/). Its [v3.0.0-beta.27 release](https://github.com/wailsapp/wails/releases/tag/v3.0.0-beta.27) was published on 2026-10-01 and calls itself a prerelease with a stable intended API and possible defects before 3.0. The older Wails v2 is the stable line. The first commercial release should not be tied to a beta shell merely to reduce a framework's nominal binary size.

## Fit with the present product

| Route | What changes | What stays | Main cost |
| --- | --- | --- | --- |
| Current Electron | Nothing | React UI, Node controller, HTTP/CLI/MCP, browser engines | Bundled UI Chromium and Node in the desktop shell |
| Wails 3 shell only | Small Go window/process manager starts a bundled Node controller and opens its loopback URL | React UI, Fastify, SQLite, agent transports, browser engines and private profile format | Bundle Node and npm/FFmpeg dependencies; manage child startup, shutdown, signing and WebKit UI parity |
| Full Go controller | Rewrite the durable Workspace, browser driver, HTTP/CLI/MCP and capture paths in Go | Domain contract and externally visible behavior, if reimplemented and reverified | Broad implementation and regression risk |

The current Electron entry (`electron/main.cjs` at `afd5dfa`) starts a Node Fastify controller (`src/server/app.ts` at `afd5dfa`) in the main process and loads `http://127.0.0.1:<port>`. Wails v3's [window `URL` option](https://v3.wails.io/features/windows/options/) can load an external URL, including an HTTP development server. Thus a Go host could start the existing bundled Node controller, wait for `/api/health`, then show its address. Its [shutdown hooks](https://v3.wails.io/concepts/lifecycle/) would coordinate controller exit and browser cleanup. This exact arrangement remains untested; shutdown hooks are advised to be short, whereas browser shutdown can take longer, so the prototype needs an explicit lifecycle check.

Wails uses the system webview—[WebKit on macOS/Linux and WebView2 on Windows](https://v3.wails.io/concepts/architecture/)—and supports standard web frontends. Its minimal Go app size claims do not include Aperture's Node sidecar, npm packages, FFmpeg, externally installed native Chromium or Docker image. The current unpacked Intel macOS Aperture `.app` occupies **526 MB on this host** (`du -sh`); an earlier package build measured 501 MB in the TinyJS assessment. These are different builds, not installer sizes or matched runtime memory measurements. A Wails shell should reduce the bundled UI engine, but the actual product saving must be measured with the sidecar included.

The development Mac has Go 1.26.5, Xcode tools and x86_64 macOS 15.7.5, meeting Wails v3's documented [Go 1.25+ and Intel macOS requirements](https://v3.wails.io/faq/). Wails's beta desktop contract also covers Windows and Linux, with their platform webview dependencies. This establishes local build feasibility, not cross-platform product compatibility.

## Product boundaries

- The **website-facing** browser is started by BrowserRuntime (`src/runtime/index.ts` at `afd5dfa`), not the desktop window. Replacing the UI shell does not remove automation/fingerprint signals or prove detector acceptance. Rendering target sites inside the Wails webview would change the product's browser engine and would not preserve the current Chromium fingerprint-profile behavior.
- The React interface was validated in Chromium/Electron. A macOS Wails build uses WebKit, so test layout, focus/keyboard handling, collection exports, screenshots, WebM playback and local cookie/origin behavior in the actual app.
- The Workspace (`src/core/workspace.ts` at `afd5dfa`) has durable profile, lease, operation-journal and recovery behavior. Its Store (`src/core/store.ts` at `afd5dfa`) uses `node:sqlite`, and the runtime uses Patchright/Playwright plus process management. Porting this to Go is a separate rewrite with the same public acceptance tests, not a desktop-shell replacement.
- Go builds and frontend assets still require a toolchain. Wails v3 beta updates may require maintenance before general availability. The existing Electron release has already passed packaged desktop, MCP and actual-browser checks; no Wails version has yet passed those checks for Aperture.

## Gate for a shell-only experiment

Build a disposable Wails v3 host that launches the current Node server from a bundled path, waits for readiness, opens the loopback UI with Wails's `URL` option, and stops the controller cleanly. Keep the same controlled practice workflow and temporary profile data. Verify that the host points the controller at the existing private profile directory during migration; a changed default app-data location must not silently create an empty workspace. Compare the **entire product** against Electron: cold start, idle and active RSS/CPU, installed and compressed size, live browser work, UI/WebKit behavior, generated MCP connection and shutdown with an active browser. Test the native and fingerprint engines separately. Avoid using vendor "hello world" speed or memory figures as a forecast for this app.

The [TinyJS](tinyjs-vs-electron-2026-10-03.md) and [Bun](bun-vs-node-2026-10-03.md) assessments cover other shell/runtime choices. Wails is most attractive if Go is desired for the **future controller**, while a shell-only prototype would leave the existing TypeScript controller intact.
