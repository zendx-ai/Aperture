# TinyJS versus Electron for Aperture

> Historical pre-decision assessment. The user subsequently chose Wails 3 with a Go controller; see [ADR 0001](../adr/0001-wails-go-runtime.md). The comparison below describes the earlier Electron/Node implementation.

Research date: 2026-10-03 (Asia/Singapore). “TinyJS” here means the [TinyJS desktop framework](https://tinyjs.app/) in [`tarwin/tinyjsapp`](https://github.com/tarwin/tinyjsapp), not the unrelated Tiny.js game engine. This is a source and code assessment; TinyJS has not been installed or benchmarked with Aperture.

## Recommendation

Keep Electron for the current working draft. Evaluate TinyJS as a **desktop shell replacement** if measured shell memory, startup time or download size is a real problem for pilot users. Do not plan a direct move of the Node browser controller to txiki.js without a separate porting project. Switching the shell gives no demonstrated anti-bot advantage, because target websites still run in the separate Chromium engines.

## What each framework would run

| | Current Electron draft | TinyJS shell with existing controller | Full TinyJS backend port |
| --- | --- | --- | --- |
| Trusted UI | React/Vite in Electron's bundled Chromium | Same React/Vite assets in the system webview: WebKit on macOS, WebView2 on Windows, WebKitGTK on Linux | Same |
| Local controller | Node: Fastify, `node:sqlite`, MCP SDK, Patchright/Playwright and file/process APIs | Keep Node as a bundled sidecar; TinyJS starts it and shows the local UI | Rewrite the controller and agent transports for txiki.js facilities |
| Target websites | Native Chromium or a Linux fingerprint Chromium worker | The same separate browser engines | The same engines, provided their drivers are ported or kept as a sidecar |
| First-draft compatibility | Already tested end-to-end | Needs UI/WebKit and packaging tests; browser/controller code can largely stay | High compatibility risk and broad retesting |

Aperture's Electron entry (`electron/main.cjs` at `afd5dfa`) starts the existing Node server and loads its loopback page. The server imports Fastify and Node file/crypto/stream APIs (`src/server/app.ts` at `afd5dfa`); the store uses `node:sqlite` and synchronous transactions (`src/core/store.ts` at `afd5dfa`); the browser runtime launches a persistent Chromium context (`src/runtime/index.ts` at `afd5dfa`) or a Docker worker (`src/runtime/worker.ts` at `afd5dfa`), and recording spawns FFmpeg (`src/runtime/recording.ts` at `afd5dfa`). The local API and stdio MCP are customer-facing integration paths, not disposable UI plumbing.

TinyJS uses a [txiki.js/QuickJS backend and a native webview](https://tinyjs.app/). Its first-party documentation supports a React/TypeScript Vite template, macOS 15+ on Intel and Apple Silicon, and builds with signing, notarization and an updater. Its own estimate of **about 6 MB** describes a minimal TinyJS application with its runtime and launcher. It does **not** describe a package that includes Aperture's Node controller, npm dependencies, FFmpeg or browser assets. [TinyJS overview](https://tinyjs.app/), [documentation](https://tinyjs.app/docs.html).

The actual current Aperture Intel macOS `.app` occupies **501 MB on this machine**; `node_modules` within it occupies **207 MB**, including **75 MB** for `ffmpeg-static`. These are local `du -sh` measurements of an unpacked application, not compressed installer/download sizes or peak RAM. The native browser cache and fingerprint Docker image live outside the app. TinyJS could remove Electron's bundled UI engine, but a sidecar still needs Node and the listed dependencies. The resulting product size and runtime memory must be measured, not inferred from TinyJS's minimal example.

## Migration friction that matters here

1. **Node compatibility.** TinyJS's backend is txiki.js, not Node. The vendor documents its own [`tjs:sqlite`](https://tinyjs.app/docs.html) facility and notes that its statement interface lacks `get()`; Aperture's store uses Node's `DatabaseSync` and `get()`. Its process and filesystem functions are also different. Pure JavaScript npm packages may bundle, but that does not make Node built-ins, Fastify or Playwright/Patchright work unchanged. Playwright's documented installation requirements name Node.js versions. [TinyJS overview](https://tinyjs.app/), [Playwright requirements](https://playwright.dev/docs/intro).
2. **UI origin and connections.** The current React UI fetches same-origin `/api/...` with a local cookie. TinyJS normally loads packaged frontend files under `file://` and connects them to its backend over a private socket. A shell-only port must either load the existing loopback server as its page, with an explicit navigation/origin policy, or deliberately replace the UI transport while retaining HTTP/MCP for agents. TinyJS documents a configurable window URL and per-origin native capability gate, so the former is plausible but untested in Aperture. [TinyJS docs](https://tinyjs.app/docs.html).
3. **Rendering and platform coverage.** The React UI was verified in Chromium/Electron. TinyJS's macOS window uses WebKit, and its Windows/Linux ports are described by its maintainers as beta. Test live preview images, artifact downloads, WebM recording preview, forms, focus/keyboard navigation, responsive layout, and the exact app start/quit and secret-storage paths on every supported OS. [TinyJS overview](https://tinyjs.app/), [repository](https://github.com/tarwin/tinyjsapp).
4. **Automation fingerprint.** The desktop shell is not the target browser. Keeping the separate native/fingerprint Chromium engines preserves their website-visible identity whether the local UI is Electron or TinyJS. The existing fingerprint worker has known canvas and software-renderer limitations. Neither shell choice establishes anti-bot acceptance. [Current engine notice](../../docker/ENGINE-NOTICE.md).

## Decision gate for a small prototype

If the current shell's cost is confirmed by pilot users, build a **throwaway shell-only TinyJS prototype** around the existing Node server. Keep the same private test workspace and controlled practice site. Compare the full process tree, not just the window: cold start, idle and active RSS/CPU, installed and compressed size, WebKit UI correctness, local auth/connection behavior, MCP/CLI, screenshot/recording playback and app shutdown. Run the same native and Docker browser workloads on both builds. A TinyJS migration earns its cost only if the whole product improves materially without weakening these flows.

The four independent code-review findings recorded in the architecture review—credential-bearing URL exposure, validation drift, hidden active work and incorrect appended-query attribution—remain in the controller. A shell change does not repair them.
