# Bun versus Node for Aperture

> Historical pre-decision assessment. The user subsequently chose a Go controller and Wails 3 desktop host; see [ADR 0001](../adr/0001-wails-go-runtime.md). Node and Bun are no longer shipped controller candidates for this draft.

Research and local probe: 2026-10-03 (Asia/Singapore).

## Decision

**Bun 1.4.2 can run the existing local controller's tested native-Chromium workflow and the generated stdio MCP connection.** It is a credible runtime option for Aperture's controller. The installed Bun 1.3.14 cannot even import the project's `node:sqlite` module, so a minimum version is essential. Switching the **shipped Electron app** from Node to Bun is a separate project: Electron's main process is a Node environment and currently starts the controller in-process. Keeping Electron and adding Bun as a sidecar would add a runtime and process without removing Electron's Node or Chromium.

Recommend keeping Node in the current desktop release. If Bun materially improves a measured customer workflow or forms part of a future smaller desktop shell, isolate the controller in a Bun process and run the full acceptance matrix before replacing it. No migration has been applied to the product.

## Compatibility evidence

| Probe | Result |
| --- | --- |
| Installed Bun `1.3.14`: `node:sqlite` import | **Failed:** `No such built-in module: node:sqlite`. |
| Official Bun `1.4.2` macOS x64 archive | Downloaded to a task-owned temporary directory, checked against GitHub's published SHA-256 `80520d7e17526308c9185d261679ac6d27798d3803a0e9f7ff9121ab8affb012`; global Bun was unchanged. |
| Bun `1.4.2`: `DatabaseSync` | **Passed:** in-memory table creation, parameterized insert and query. |
| Bun `1.4.2`: `scripts/browser-smoke.ts` | **Passed** through actual localhost HTTP and native Chromium: five bilingual records, export, reviewed write, stale-lease rejection, uncertain-write reconciliation without duplicate submission, screenshot, checkpoint/restore and controller restart. Reported `externalAccountActions: 0`. |
| Bun `1.4.2`: generated MCP configuration | **Passed:** Bun-hosted Fastify server generated its own stdio configuration; a real MCP client used it to create a durable profile. |

These probes used disposable private directories and the synthetic practice site. They did not run the fingerprint Docker worker because Docker Desktop's daemon was unavailable during this check. The existing 44-test suite, UI journeys, packaged desktop, Windows/Linux, recording under Bun and comparative performance were **not** rerun under Bun. A successful import alone would not validate those flows.

The documented version boundary matters. Bun's current [Node compatibility table](https://bun.com/docs/runtime/nodejs-compat) lists `node:sqlite` as implemented, and [the 1.4 change list](https://github.com/oven-sh/bun/issues/28792) records it as new. Bun's generated [`node:sqlite` reference page](https://bun.com/reference/node/sqlite) still says “not implemented”; the local probes above resolve that inconsistency for **1.3.14 versus 1.4.2 on this Intel Mac**, not for every Bun version or OS. Bun documents incomplete edges in `node:child_process`, which matters for Docker, browser ownership and FFmpeg, and uses the system SQLite library on macOS. [Compatibility notes](https://bun.com/docs/runtime/nodejs-compat).

## What “switch” could mean

| Choice | Feasibility here | Consequence |
| --- | --- | --- |
| Bun for package scripts and development | Relatively easy to trial | Script runner/install may improve developer workflow, but shebangs can still launch Node unless Bun is explicitly selected. Keep the current lockfile and tests until an alternative is verified. |
| Bun for a standalone local controller, CLI and MCP | Feasible with Bun 1.4.2; native and MCP smoke passed | Pin a supported version, package a Bun executable, run the full tests and lifecycle checks, and adjust startup, logging and release scripts. |
| Bun behind the existing Electron window | Possible as a child process, with untested lifecycle/packaging | Electron still includes its own Node and Chromium; Bun becomes an additional runtime. Aperture currently starts the controller inside Electron's main process (`electron/main.cjs` at `afd5dfa`), and the generated MCP configuration derives from `process.execPath`. |
| Remove Node from the shipped desktop app | Requires another desktop shell | Electron's documented main process runs Node. TinyJS plus a Bun sidecar or a Bun-based shell would require a separate UI and distribution proof. See the [TinyJS comparison](tinyjs-vs-electron-2026-10-03.md). |

Aperture's Store (`src/core/store.ts` at `afd5dfa`) uses `node:sqlite`, the server (`src/server/app.ts` at `afd5dfa`) uses Fastify and Node streams, the runtime (`src/runtime/index.ts` at `afd5dfa`) uses Patchright/Playwright, and recording (`src/runtime/recording.ts` at `afd5dfa`) spawns FFmpeg. Bun `1.4.2` exercised much of this stack in the native browser path. The external target pages still run in Chromium; choosing Bun changes the controller runtime, not the website-visible browser engine or anti-bot effectiveness. [Electron process model](https://www.electronjs.org/docs/latest/tutorial/process-model).

## Gate before a product migration

1. Pin Bun at or above the demonstrated compatible version, with checksums per shipped OS/architecture. Do not silently rely on the locally installed 1.3.14.
2. Repeat Workspace, HTTP, MCP, both browser engines, WebM capture, UI and packaged-app tests under the intended process arrangement. Specifically verify SQLite process ownership, persistence/restore, browser and Docker cleanup, subprocess cancellation, private file permissions and generated agent configuration. Windows needs its own SQLite close/lock checks; [a Bun 1.4.0 report](https://github.com/oven-sh/bun/issues/40001) describes a close/lock discrepancy there.
3. Measure the **full** app's cold start, idle/active memory, agent round-trip latency, CPU and distribution size on the same workloads. The temporary Bun 1.4.2 executable occupies about **66 MB** on this Mac; adding it beside Electron is not a demonstrated size or memory saving. No Node-versus-Bun performance result for Aperture was measured here.

Official release used for the probe: [Bun v1.4.2](https://github.com/oven-sh/bun/releases/tag/bun-v1.4.2). The decision is version-specific and can change as Bun's compatibility improves.
