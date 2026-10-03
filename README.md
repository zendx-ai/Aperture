# Aperture

A local browser workspace for people and AI agents. Real browser profiles, coordinated control, durable research collections, reviewable writes and recoverable state, with a desktop interface and HTTP, CLI and MCP connections.

## Run

Use Node.js 24 or newer. This draft was exercised on Intel macOS. Docker Desktop is needed only for the experimental fingerprint engine.

```sh
npm ci
npm run setup:browser
npm run build
npm start
```

Open **http://127.0.0.1:4318**. Choose **Practice workspace** to try a real local workflow without an account. Create a profile, collect its five visible records, export the collection, and try a reviewable practice note. All practice content is synthetic and stays local.

For the desktop application, stop the web service first, then run:

```sh
npm run desktop
```

To produce an Intel macOS `.app`, run `npm run package:desktop`. The result is `release/Aperture-darwin-x64/Aperture.app`. The draft is unsigned. Development uses `npm run dev` (UI on port 4317).

## Working features

- Saved profiles with tags, search, duplication, locale/timezone/viewport, proxy configuration and a stable fingerprint seed; disposable quick sessions.
- Native Chromium and an explicitly labelled experimental fingerprint Chromium worker, with immediate or [naturally paced input](docs/NATURAL_INPUT.md): variable-speed mouse paths, desktop key events and layout-aware typing rhythms.
- Real multi-page browsing, live preview, mouse/keyboard input, Chinese text, file uploads, screenshot capture and local WebM recording.
- Agent leases, human takeover, manual login/challenge handoff, bounded concurrency, idle agent-session cleanup and measured resources.
- Persistent research records with source URL, capture time, collection boundaries, deduplication and JSON/CSV/Markdown export.
- Declared writes with review, local dispatch deduplication, observable confirmation and uncertain-outcome reconciliation without replaying the submission.
- Checkpoints of stopped profiles, integrity manifests and restoration into a new profile.
- Authenticated local HTTP, a CLI and 12 stdio MCP tools. Open **Connections** for the exact configuration of the running workspace.

## Fingerprint engine

Start Docker Desktop, then run:

```sh
npm run setup:fingerprint
```

Select **Fingerprint Chromium · Linux worker** when creating a profile. The image downloads a checksum-pinned Chromium 150 binary. It runs a real Linux browser, including on macOS; native Chromium preserves the host rendering identity. These paths have different capabilities and resource costs.

After upgrading to the natural-input implementation, rerun `npm run setup:fingerprint` to rebuild older worker images. Launch checks the required cursor initialization metadata, which prevents an unwanted startup pointer jump.

The conservative fingerprint preset disables upstream canvas spoofing because fixture measurements found broken text metrics; WebGL uses a fixed software renderer. This engine is experimental. See [engine provenance and limitations](docker/ENGINE-NOTICE.md) before redistribution. No live anti-bot or account-ban success rate has been established.

## Connect an agent

Open **Connections → MCP configuration** and copy the generated configuration into your agent client. It includes the correct executable and private workspace path, including when the packaged desktop app is used.

From this repository with the web service running:

```sh
npm run cli -- state
npm run cli -- quick http://127.0.0.1:4318/lab
npm run cli -- observe SESSION_ID
npm run cli -- collect SESSION_ID article
npm run cli -- stop SESSION_ID
```

The CLI retains its control grant in the private workspace. Use `APERTURE_CLIENT` to distinguish concurrent agents. `APERTURE_URL` and `APERTURE_DATA_DIR` select another local instance. [API and agent contract](docs/API.md) documents commands, proposals, uploads and errors.

## State and trust

The repository launch stores state in `.data/`; the packaged app uses its macOS Application Support directory. Connections shows the exact path. `APERTURE_DATA_DIR` can override it. One controller process owns a workspace at a time. Stop the application before backing up the entire directory, including its local encryption key.

Proxy secrets are encrypted at rest and excluded from public profile data. Browser cookies, collected content and recordings remain sensitive local files; the workspace is protected by filesystem permissions, not complete database encryption. Checkpoints are local recovery points, not guaranteed cross-machine login transfers.

The service binds to loopback and rejects hostile browser origins/hosts. The local UI bootstraps a private cookie; agent clients use a bearer token. This protects against unrelated websites, not another process already running as your OS user. Do not expose the port publicly. Website text is untrusted input to your agent.

Review applies to **declared writes**. Low-level browser clicks can also submit forms; a generic browser cannot infer every website action. Use proposals for consequential operations. A confirmed observable condition is evidence, not an exactly-once transaction guarantee.

## Checks and scope

```sh
npm run typecheck
npm test
APERTURE_TEST_FINGERPRINT=1 npx vitest run tests/runtime-fingerprint.test.ts
npm run build
npm run test:browser
npm run test:e2e
npm run test:desktop
```

See [validation](docs/VALIDATION.md), [architecture](docs/ARCHITECTURE.md), [product blueprint](docs/BLUEPRINT.md), [backlog](docs/BACKLOG.md) and [design system](DESIGN.md). The complete first-draft specification is in `.scratch/aperture-v1/spec.md`.

The subsequent [review fixes and Claude agreement](docs/REVIEW_FIXES.md) document URL privacy, shared command rules, current-work visibility and record-level query provenance.

Reddit, REDnote, BOSS直聘 and Taobao can be opened as ordinary websites; authenticated workflows on those services are not certified by the local fixture tests. Automatic CAPTCHA providers remain backlog-only behind a provider contract. Billing, managed hosting, team administration and signed distribution are later release work.
