# ADR 0001: Go controller and Wails 3 desktop

Status: accepted
Date: 2026-10-03

## Context

Aperture's first local draft uses Electron for its trusted interface and Node.js for the Workspace controller, local HTTP/MCP/CLI, SQLite storage and browser automation. The user's product priorities include a small, responsive desktop app, a clear architecture and a fully functional Chromium profile browser. The user chose Wails 3 and Go for the controller, with React and current TypeScript tooling for the frontend.

The desktop window is distinct from the target browser. Native Chromium or the pinned Linux fingerprint Chromium worker still handles external websites. A change of desktop framework does not establish detector acceptance.

## Decision

- Use **Wails 3** as the desktop host and **Go** for the persistent Workspace, local HTTP server, CLI, stdio MCP, browser runtime and capture orchestration. Ship no Electron or Node/Bun runtime with the finished desktop app. Build tooling may use Node.
- Keep the React interface and its existing HTTP command contract. The Go host starts the local controller, opens its loopback UI, and shuts down browser resources before exit.
- Preserve supported profile data, SQLite state, encrypted proxy configuration, checkpoints and agent-token semantics where possible. A necessary migration must be explicit and tested; a new app-data default must not silently create an empty workspace.
- Keep real target websites in separate browser engines. Expose actual engine capabilities, meaningful errors and uncertain write outcomes. External CAPTCHA providers remain backlog-only; the local built-in challenge solver is covered by ADR 0014.
- Keep a small exported command interface. Internal Go packages concentrate durable storage, Workspace behavior, real browser execution and transport adapters. Source filenames are lowercase, following `zendx-ai/desktop` conventions; Go platform suffixes and conventional `README.md` names remain idiomatic.
- Pin the Wails 3 beta version and verify its release behavior. Do not market sample Wails bundle-size or startup numbers as measurements of Aperture.

## Consequences

The existing TypeScript controller and Electron shell become redundant **only after** the Go implementation passes equivalent Workspace, HTTP, MCP, CLI, browser, UI and desktop checks. Old source can then be removed while preserving history and read-only reference checkouts. The React UI is tested under the system webview as well as in ordinary browser automation.

Wails 3 is a beta dependency. Engine updates, signing, redistribution rights and external-platform validation remain separate commercial release gates. The decision prioritizes a full functioning product over keeping an unverified alternate runtime in the package.

Research: [Wails comparison](../research/wails3-vs-electron-2026-10-03.md), [Bun comparison](../research/bun-vs-node-2026-10-03.md), [TinyJS comparison](../research/tinyjs-vs-electron-2026-10-03.md).
