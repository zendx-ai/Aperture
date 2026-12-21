# Aperture

A local browser workspace for people and AI agents. Aperture keeps saved Chromium profiles, coordinates human and agent control, stores source-backed research, and makes consequential browser actions reviewable.

Start with the [documentation index](docs/index.md), check [feature coverage and status](docs/FEATURES.md), follow the [illustrated practice guide](docs/guide.md), or explore [how write outcomes work](docs/explainers/write-outcomes.html). Maintainers use the [contributor workflow](docs/CONTRIBUTING.md).

## Run locally

Development needs Go 1.26+ with the repository-selected 1.27.5 toolchain, Node.js matching `^22.18.0 || ^24.11.0 || >=26.0.0`, npm 11.17.0, and installed regular Google Chrome. The Node.js range comes from the locked Vite+ dependency; npm is pinned in `package.json`. Node.js is a build tool; the controller and desktop app run in Go. Historical Wails 3 desktop validation covers Intel macOS 15+; later expansion changes need their own candidate qualification. Docker is needed only for the experimental fingerprint Chromium worker.

```sh
npm ci
npm run build
npm start
```

Open the **Open Aperture** address it prints. Its `#bootstrap=` fragment grants this browser window the local operator's authority; the bare `http://127.0.0.1:4318` address alone does not, so a browser controlled by an agent cannot claim it. The **Practice workspace** is a synthetic local website: create a profile, collect five visible records, export them, and try a reviewed practice post without using an external account.

For repeatable work, open **Tasks → Set up practice task** and follow the [Tasks guide](docs/tasks.md): collect and export a first Run, accept its result as a baseline, then repeat and compare. Partial data keeps its limitations. The native runtime prefers installed regular Chrome. `npm run setup:browser` installs a separate Chrome for Testing build for explicit testing use; it is not a maintained everyday-browser substitute.

For the Wails 3 desktop app, stop the standalone server first, then run `npm run desktop`. `npm run dev` starts the Go service and the Vite+ development server on ports 4318 and 4317 and prints the development UI's launch address. To build a local macOS app:

```sh
npm run package:desktop
open release/Aperture.app
```

The resulting `release/Aperture.app` is an unsigned candidate until the [release gates](docs/RELEASE.md) pass. The packager creates an inventory and exact file hashes; Chrome and optional FFmpeg are installed separately. The app preserves the former Electron app's `~/Library/Application Support/aperture-browser/workspace` data directory. Set `APERTURE_DATA_DIR` to use an isolated workspace. Both executables accept `serve --data-dir <directory> --port <port> --asset-dir <directory>`. Each flag is optional. For tests, choose a separate data directory and port explicitly. Port `0` selects a free port. Invalid arguments stop startup before storage opens.

## Working scope

- Persistent profiles with search, tags, groups, templates, CSV import, duplication, bulk operations, cookie import/export, encrypted archives, trash/restore/purge, proxy configuration, locale, timezone, viewport and stable seed; disposable quick sessions.
- Ephemeral launch-time proxy region matching (`matchProxyTimezone`, `matchProxyLocale`), opt-in strict exit-country checks (`strictProxy`), `enableAllEnhancedDefaults`, and optional `same-class` hardware / `human` motor modes (see [ADR 0007](docs/adr/0007-hardening-and-same-class-options.md)).
- Maintained native Chrome, explicitly classified testing/legacy modes, an experimental Linux fingerprint worker and an explicit source-built native Canvas privacy option. Target websites run in separate browser processes, outside the Wails interface webview.
- [Fast, Natural or website-based input pacing](docs/NATURAL_INPUT.md), multiple pages, live preview, Unicode text, file uploads, PNG screenshots and optional WebM recording. Recording requires FFmpeg with JPEG input, libvpx VP8 and WebM support on `PATH` or at `APERTURE_FFMPEG_PATH`.
- Revocable agent leases, human takeover, manual login/challenge handoff, capacity limits, idle agent-session cleanup and measured resources.
- Durable collections with source URLs, capture time, per-record query context, deduplication and JSON/CSV/Markdown export.
- Versioned Tasks and durable Runs: configurable field schemas, exact-value bindings, pagination, detail pages, bounded progress, human recovery, partial results, baseline comparisons and exports.
- Reviewed declared writes, local request deduplication, observable confirmation and uncertain-outcome reconciliation without automatic replay.
- Integrity-checked checkpoints of stopped profiles and restoration into a new profile.
- Authenticated loopback HTTP, a Go CLI and stdio MCP tools. **Connections** shows the configuration for the running workspace; the [command reference](docs/reference/commands.md#mcp-mapping) lists every tool.
- Named read/run/admin connection tokens, rotation/revocation and a previewable diagnostics export. Scopes coordinate authenticated clients; they do not sandbox arbitrary programs running as the same operating-system user.
- Client configuration generation, `aperture doctor`, private durable grants and recovery notes; the five documented client formats have separate live-client qualification.
- Filtered/diff observations with frame and shadow-root locators, waits/hover/select, dialog policies, bounded file staging/downloads and image responses.
- Lease-controlled JavaScript evaluation, opt-in console capture and bounded redacted network metadata. Isolated-world evaluation does not provide origin or network isolation.
- Attention inbox, human reconciliation, eligible macOS notices, open-in-profile and exclusive external framework attachment. Each retains its authority and qualification limits.

The [feature inventory](docs/FEATURES.md) maps these capabilities to instructions and evidence. See [profile privacy boundaries](docs/privacy-boundaries.md) for what stays separate and what websites may still observe. [Backlog](docs/BACKLOG.md) identifies deferred work.

## Fingerprint engine

Start Docker Desktop and run `npm run setup:fingerprint`, then choose **Fingerprint Chromium · Linux worker** for a profile. The image uses a separately pinned Chromium 150 binary. Native Chromium preserves its real host rendering identity; the Linux worker has a different, seed-based identity and resource cost. Engine capabilities are shown in the UI. See [engine provenance and limitations](docker/ENGINE-NOTICE.md) before redistribution. No live anti-bot pass rate or account-ban safety has been established.

For **Native Chromium · Canvas privacy**, use the separate [native engine build and installation guide](engine/README.md). This Intel macOS option varies Canvas text drawing while preserving native text measurements, image exports and actual host graphics. It requires a verified local build export and stays unavailable until one is installed. The source build, rendering matrix and installed-engine flows passed on the current Intel Mac; see [rendering validation](docs/rendering-validation.md). Existing profiles keep their selected engine.

## Agent connection

Open **Connections → Connect a client**, choose your client and copy its configuration. Each instance receives a separate token with `run` scope by default. The configuration uses a private token-file path and contains no secret. Reconnect reuses that file; Replace and Revoke are explicit actions in Agent access. See the [client setup guide](docs/agents-setup.md) for five client formats, timeouts and Agent Skills (bundled in [`.agents/skills/aperture-browser`](.agents/skills/aperture-browser/SKILL.md) and [`.agents/skills/aperture-tasks`](.agents/skills/aperture-tasks/SKILL.md)).

Run `aperture doctor` with the generated environment to diagnose the connection without launching a browser. The CLI uses the same local API and retains its lease privately:

```sh
npm run cli -- state
npm run cli -- quick http://127.0.0.1:4318/lab
npm run cli -- observe SESSION_ID
npm run cli -- collect SESSION_ID article
npm run cli -- stop SESSION_ID
```

Set `APERTURE_TOKEN_FILE` to the client's private file for scoped CLI access. `APERTURE_TOKEN` takes precedence; an explicitly configured missing or empty file fails without using the legacy default admin token. `APERTURE_CLIENT` distinguishes concurrent agents; `APERTURE_URL` and `APERTURE_DATA_DIR` select another local instance. See the [API and agent contract](docs/API.md) for commands, proposals and errors.

### Agent skills

This repository ships ready-to-use Agent Skills so coding agents can operate all agent-authorized Aperture features (`read`, `run`, and `admin`) without manual UI steps:

- [`.agents/skills/aperture-browser/SKILL.md`](.agents/skills/aperture-browser/SKILL.md) — full end-to-end guide (connection/`doctor`, display rules, observe→act→verify→stop loop, idempotency, error/uncertainty recovery, and operational invariants), with [complete CLI/HTTP recipes](.agents/skills/aperture-browser/references/full-feature-recipes.md) and an [all-28 MCP tools reference](.agents/skills/aperture-browser/references/mcp-tools.md).
- [`.agents/skills/aperture-tasks/SKILL.md`](.agents/skills/aperture-tasks/SKILL.md) — durable multi-page Tasks & Runs (`task.defaults`/`save`/`preview`/`archive`/`delete`, `run.start`/`repeat`/`resume`/`compare`/`export`/`delete`, pagination, and `session.bind`).
- [`docs/agents/aperture-cli/SKILL.md`](docs/agents/aperture-cli/SKILL.md) — compact CLI-only quick-start.

Repositories cloned directly expose `.agents/skills/` to Codex and compatible agents automatically. To install globally:

```sh
# Codex / .agents convention
mkdir -p ~/.agents/skills
cp -R .agents/skills/aperture-browser .agents/skills/aperture-tasks ~/.agents/skills/

# Claude Code
mkdir -p ~/.claude/skills
cp -R .agents/skills/aperture-browser .agents/skills/aperture-tasks ~/.claude/skills/
```

Aperture enforces human-only safety gates that no bearer token can invoke (`proposal.approve`/`reject`, `proxy.acceptCountry`, `allowUnattendedWrites: true`, disabling `strictProxy`, `settings.update`, `profile.enginePolicy`, bulk `start`/`stop`, `session.takeover`/`resume`/`show`/`reopen`/`record`/`dialog`/`pick`, `run.accept`/`unaccept`, `outcome.reconcile`, and interactive logins/2FA/CAPTCHAs). The skills document how to pause for human review and recover cleanly afterward.

## State and trust

The repository service stores private state in `.data/`; the packaged app uses its macOS Application Support directory. Only one controller process may own a workspace at a time. Stop the app before backing up the complete directory, including its encryption key. Missing or mismatched keys fail closed when encrypted state exists. Proxy passwords are encrypted at rest and excluded from public state. Browser cookies, collections and recordings are sensitive local files; the workspace does not encrypt the entire database.

The service binds to loopback, authenticates clients and rejects hostile web origins. Target-page content is untrusted agent data. Review applies to declared writes; generic low-level clicks can also submit forms, so use proposals for consequential actions. A confirmed page condition is evidence, not an exactly-once transaction guarantee. An external agent can send returned page content to its model provider; local browser storage does not guarantee zero data egress.

## Verify

Install the locked Playwright UI browser once with `npx playwright install chromium` before `test:e2e`. It is separate from the regular Chrome engine used by Aperture profiles. See [release prerequisites](docs/RELEASE.md#create-a-reviewable-candidate) for the complete candidate checks.

```sh
npm run typecheck
npm run check
npm test
npm run build
npm run test:browser
npm run test:recording    # optional; set APERTURE_FFMPEG_PATH or install ffmpeg
npm run test:e2e
npm run test:fingerprint    # requires Docker Desktop and the worker image
npm run package:desktop
npm run test:desktop        # requires an interactive Intel macOS 15+ session
```

The [validation record](docs/VALIDATION.md) separates controlled local evidence from untested external platforms. Read the [architecture](docs/ARCHITECTURE.md), [product blueprint](docs/BLUEPRINT.md), [backlog](docs/BACKLOG.md), and [design system](DESIGN.md) for scope and rationale. The current [expansion specification](.scratch/aperture-expansion/spec.md) follows the durable [production core](.scratch/aperture-production/spec.md); the original 40-story draft and [October 3 review](docs/review-2026-10-03.md) are historical.

Reddit, REDnote, BOSS直聘 and Taobao can be opened as ordinary websites, but authenticated workflows there are not certified by the local tests. Automatic CAPTCHA providers are backlog-only. Billing, managed hosting, team administration and signed commercial distribution are later work.

## License

Aperture is source-available under the [MIT + NO CLAUDE License (MITNC-1.0)](LICENSE) (`SPDX-License-Identifier: LicenseRef-MITNC-1.0`), Copyright (c) 2026 ZenDX AI. Because Section 2 excludes Anthropic, PBC and its Affiliates, MITNC-1.0 is source-available rather than OSI-approved open source. Third-party components retain their own licenses; see [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).

## Automated releases

Pushing a version tag matching `v*` (such as `v1.0.0`, `v1`, or `v0.2.0-rc.1`) triggers [`.github/workflows/release.yml`](.github/workflows/release.yml), which validates the UI and docs, cross-compiles CLI/server archives (with bundled `dist/` and `.agents/skills/`) for macOS (`amd64`/`arm64`), Linux (`amd64`/`arm64`), and Windows (`amd64`), builds an **unsigned** macOS Intel desktop bundle (when `internal/buildinfo/VERSION` and `package.json` match the tag; otherwise a raw binary with `dist/`), generates `SHA256SUMS.txt`, and publishes a GitHub Release. Manual dry-runs are available via `workflow_dispatch`. Signed/notarized macOS distribution remains gated on [docs/RELEASE.md](docs/RELEASE.md).
