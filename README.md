# Aperture

A local browser workspace for people and AI agents. Aperture keeps saved Chromium profiles, coordinates human and agent control, stores source-backed research, and makes consequential browser actions reviewable.

Start with the [documentation index](docs/index.md), follow the [illustrated practice guide](docs/guide.md), or explore [how write outcomes work](docs/explainers/write-outcomes.html). Maintainers use the [contributor workflow](docs/CONTRIBUTING.md).

## Run locally

Development needs Go 1.26+, Node.js/npm for the React build, and an installed Chromium engine. Node.js is a build tool; the controller and desktop app run in Go. The current Wails 3 desktop build is validated on Intel macOS 15+. Docker is needed only for the experimental fingerprint Chromium worker.

```sh
npm ci
npm run setup:browser
npm run build
npm start
```

Open **http://127.0.0.1:4318**. The **Practice workspace** is a synthetic local website: create a profile, collect five visible records, export them, and try a reviewed practice post without using an external account.

For the Wails 3 desktop app, stop the standalone server first, then run `npm run desktop`. `npm run dev` starts the Go service and the Vite+ development server on ports 4318 and 4317. To build a local macOS app:

```sh
npm run package:desktop
open release/Aperture.app
```

The resulting `release/Aperture.app` is unsigned. On this Intel Mac it measures about 23 MB; Chrome and optional FFmpeg are installed separately. The app preserves the former Electron app's `~/Library/Application Support/aperture-browser/workspace` data directory. Set `APERTURE_DATA_DIR` to use an isolated workspace.

## Working scope

- Persistent profiles with search, tags, duplication, proxy configuration, locale, timezone, viewport and stable seed; disposable quick sessions.
- Native Chrome for Testing and an explicitly labelled experimental fingerprint Chromium worker. Target websites run in these separate browsers, never inside the Wails interface webview.
- [Fast, Natural or website-based input pacing](docs/NATURAL_INPUT.md), multiple pages, live preview, Unicode text, file uploads, PNG screenshots and optional WebM recording. Recording requires `ffmpeg` on `PATH` or `APERTURE_FFMPEG_PATH`.
- Revocable agent leases, human takeover, manual login/challenge handoff, capacity limits, idle agent-session cleanup and measured resources.
- Durable collections with source URLs, capture time, per-record query context, deduplication and JSON/CSV/Markdown export.
- Reviewed declared writes, local request deduplication, observable confirmation and uncertain-outcome reconciliation without automatic replay.
- Integrity-checked checkpoints of stopped profiles and restoration into a new profile.
- Authenticated loopback HTTP, a Go CLI and stdio MCP tools. **Connections** shows the configuration for the running workspace; the [command reference](docs/reference/commands.md#mcp-mapping) lists every tool.

## Fingerprint engine

Start Docker Desktop and run `npm run setup:fingerprint`, then choose **Fingerprint Chromium · Linux worker** for a profile. The image uses a separately pinned Chromium 150 binary. Native Chromium preserves its real host rendering identity; the Linux worker has a different, seed-based identity and resource cost. Engine capabilities are shown in the UI. See [engine provenance and limitations](docker/ENGINE-NOTICE.md) before redistribution. No live anti-bot pass rate or account-ban safety has been established.

## Agent connection

Open **Connections → MCP configuration** and copy the generated command into your agent client. It points to the Go executable and keeps the private workspace path with the connection. The CLI uses the same local API and retains its lease privately:

```sh
npm run cli -- state
npm run cli -- quick http://127.0.0.1:4318/lab
npm run cli -- observe SESSION_ID
npm run cli -- collect SESSION_ID article
npm run cli -- stop SESSION_ID
```

`APERTURE_CLIENT` distinguishes concurrent agents; `APERTURE_URL` and `APERTURE_DATA_DIR` select another local instance. See the [API and agent contract](docs/API.md) for commands, proposals and errors.

## State and trust

The repository service stores private state in `.data/`; the packaged app uses its macOS Application Support directory. Only one controller process may own a workspace at a time. Stop the app before backing up the complete directory, including its encryption key. Proxy passwords are encrypted at rest and excluded from public state. Browser cookies, collections and recordings are sensitive local files; the workspace does not encrypt the entire database.

The service binds to loopback, authenticates clients and rejects hostile web origins. Target-page content is untrusted agent data. Review applies to declared writes; generic low-level clicks can also submit forms, so use proposals for consequential actions. A confirmed page condition is evidence, not an exactly-once transaction guarantee.

## Verify

```sh
npm run typecheck
npm run check
npm test
npm run build
npm run test:browser
npm run test:recording    # optional; set APERTURE_FFMPEG_PATH or install ffmpeg
npm run test:e2e
npm run test:fingerprint    # requires Docker Desktop and the worker image
npm run test:desktop        # requires an interactive Intel macOS 15+ session
```

The [validation record](docs/VALIDATION.md) separates controlled local evidence from untested external platforms. Read the [architecture](docs/ARCHITECTURE.md), [migration review](docs/wails-go-review.md), [product blueprint](docs/BLUEPRINT.md), [backlog](docs/BACKLOG.md), and [design system](DESIGN.md) for scope and rationale. The focused 40-story spec is in `.scratch/aperture-v1/spec.md`.

Reddit, REDnote, BOSS直聘 and Taobao can be opened as ordinary websites, but authenticated workflows there are not certified by the local tests. Automatic CAPTCHA providers are backlog-only. Billing, managed hosting, team administration and signed commercial distribution are later work.
