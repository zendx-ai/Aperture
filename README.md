<div align="center">

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/readme-hero-dark.png" />
  <source media="(prefers-color-scheme: light)" srcset="docs/assets/readme-hero-light.png" />
  <img alt="Aperture — Local browser workspace for people and AI agents" src="docs/assets/readme-hero-light.png" width="100%" />
</picture>

<br />

<p>
  <strong>The local browser workspace built for people and AI agents to work together.</strong><br />
  Isolated Chromium profiles, multi-window voice control, repeatable collections and reviewable writes. Connect agents through the CLI, HTTP or MCP.
</p>

<p>
  <a href="https://github.com/zendx-ai/Aperture/releases"><img alt="Releases" src="https://img.shields.io/badge/Releases-macOS%20%C2%B7%20Linux%20%C2%B7%20Win-265cec?style=flat-square" /></a>
  <img alt="Go 1.26+" src="https://img.shields.io/badge/Go-1.26%2B-00ADD8?style=flat-square&logo=go&logoColor=white" />
  <img alt="Wails 3" src="https://img.shields.io/badge/Wails-3-184fce?style=flat-square" />
  <img alt="React 19" src="https://img.shields.io/badge/React-19-15213a?style=flat-square&logo=react&logoColor=61DAFB" />
  <img alt="MCP Tools" src="https://img.shields.io/badge/MCP-31%20Tools-364561?style=flat-square" />
  <a href="LICENSE"><img alt="License: MITNC-1.0" src="https://img.shields.io/badge/License-MITNC--1.0-52647d?style=flat-square" /></a>
</p>

<p>
  <a href="https://github.com/zendx-ai/Aperture/releases"><strong>Download</strong></a> ·
  <a href="#why-aperture">Why Aperture</a> ·
  <a href="#product-tour">Product Tour</a> ·
  <a href="#architecture">Architecture</a> ·
  <a href="#quick-start">Quick Start</a> ·
  <a href="#agent-skills">Agent Skills</a> ·
  <a href="#security--boundaries">Security</a> ·
  <a href="#documentation">Docs</a>
</p>

</div>

---

## Why Aperture

| Isolated Identities | Built for AI Agents | Evidence Over Guesswork |
| --- | --- | --- |
| Every saved profile keeps separate cookies, storage, viewport, locale, timezone, proxy route, and checkpoint history. Ephemeral launch-time matching aligns timezone and `Intl` locale with the exit proxy without mutating saved settings. | Connect Codex, Claude Code, or any agent over **CLI**, **stdio MCP (40 tools)**, **loopback HTTP (118 commands)**, or exclusive **external CDP**. Scoped `read`, `run`, and `admin` tokens and bundled Agent Skills let agents run end-to-end without manual clicks. | Consequential actions go through **Proposals & Receipts**: local deduplication, postcondition checks, and explicit `uncertain` reconciliation instead of blind retries. Durable **Tasks & Runs** preserve provenance, partial coverage, and baseline diffs. |

---

## Product Tour

All screenshots below were captured from the running workspace against synthetic local practice data. See [image provenance](docs/assets/README.md).

### Windows and Voice Control

Watch live sessions side by side. Say or type **“All windows, scroll down then collect articles”** and review the destinations before running. [Voice workflows](docs/voice-workflows.md) also cover saved profiles, connection assignments, named tasks and the optional Freefall provider integration.

<p align="center">
  <img src="docs/assets/workspace-windows.jpg" alt="Four independent Aperture sessions in a two-by-two layout with a numbered command bar" width="100%" />
</p>

### Browser Desk & Live Session Control

Manage profiles, groups, tags, proxies, live sessions, input pacing, human takeover, element inspection, record collection, and write proposals from one desk.

Use [Website accounts](docs/guide.md#website-accounts) to label a saved profile with a platform and username or email. Find it later from Browser search, **⌘K** or the [agent CLI](docs/agents-setup.md#find-a-profile-by-website-account) without launching a session.

Right-click a profile or select **⋯** to start, edit, duplicate or move it to Trash. The menu names the profile it will affect. [See the shortcuts and recovery steps](docs/guide.md#right-click-menus-and-profile-deletion).

<p align="center">
  <img src="docs/assets/practice-session.jpg" alt="Aperture Browser desk showing a running native Chromium profile, human control, input pacing, and live Identity diagnostics" width="100%" />
</p>

### Page Loading and Overrides

Open the arrow beside **Quick session** and choose **Save bandwidth**. To reuse a policy, choose **Page loading** in the profile editor. Keep image placeholders, skip audio and video, allow an important logo or block a matching request. Test any rule offline before saving.

For text already present in the HTML, **Quick session → Minimal SSR** also skips scripts, styles, fonts and common analytics. Check the content you need before adopting it for recurring work. Review actual response compression under **Page files → Whole page traffic**, and inspect [public cache statistics](docs/page-loading.md#public-read-cache) in **Settings**.

Open **Browser → Details → Page files** to see which requests used the most bandwidth. Copy a block rule for a single website, preview it and save it to a stopped profile. Agents can inspect the same list with `aperture cli files SESSION_ID --limit 20` and [apply a reviewed rule](docs/page-loading.md#block-one-file-with-the-cli).

![Page files showing transfer sizes, decoded sizes, placeholders and blocked requests](docs/assets/page-files.jpg)

On a participating test site, compare the original HTML or JavaScript with a local file or an exact text replacement. Enable the reviewed change for the current session and reload. [Try the local demo](docs/page-loading.md#make-a-test-site-eligible) or follow the [CLI recipes](.agents/skills/aperture-browser/references/page-loading.md).

<table>
  <tr>
    <td width="50%"><img src="docs/assets/page-loading.jpg" alt="Profile editor with Save bandwidth and an offline preview of a script blocking rule" /></td>
    <td width="50%"><img src="docs/assets/page-overrides.jpg" alt="Before and after views of a proposed script replacement on a local test site" /></td>
  </tr>
</table>

### Tasks, Collections, Reviewable Writes & Settings

<table>
  <tr>
    <td width="50%" valign="top">
      <img src="docs/assets/workspace-tasks.jpg" alt="Aperture Tasks view with the New collection task editor" width="100%" />
      <p align="center"><strong>Durable Tasks &amp; Runs</strong> — Versioned collection schemas, exact bindings, pagination recovery, baseline comparison, and exports.</p>
    </td>
    <td width="50%" valign="top">
      <img src="docs/assets/practice-collection.jpg" alt="CSV saved to Artifacts with five synthetic records, Unicode text, source links and a limited coverage notice" width="100%" />
      <p align="center"><strong>Source-Backed Collections</strong> — Visible-record capture with URL provenance, query context, Unicode/Chinese support, and <em>Open in profile</em>.</p>
    </td>
  </tr>
  <tr>
    <td width="50%" valign="top">
      <img src="docs/assets/practice-confirmed.jpg" alt="Aperture Activity view showing a confirmed declared write proposal" width="100%" />
      <p align="center"><strong>Proposals &amp; Activity History</strong> — Declared writes stay pending for review, preserve uncertain outcomes, and verify receipts without re-clicking.</p>
    </td>
    <td width="50%" valign="top">
      <img src="docs/assets/workspace-settings.jpg" alt="Aperture Settings view with enhanced defaults, hardware/behavior modes, and proxy timezone/locale matching" width="100%" />
      <p align="center"><strong>Enhanced Defaults &amp; Policies</strong> — Opt-in <code>same-class</code> hardware coherence, <code>human</code> motor persona, proxy timezone/locale matching, capacity, and retention.</p>
    </td>
  </tr>
</table>

<p align="center">
  <img src="docs/assets/practice-checkpoint.jpg" alt="Aperture Checkpoints view showing explicit coverage, exclusions, integrity hash, and Restore as new profile" width="82%" />
  <br />
  <em>Integrity-checked profile checkpoints with explicit coverage, exclusions, and non-destructive restore into a fresh profile.</em>
</p>

---

## Key Capabilities

| Area | Included in Current Source |
| --- | --- |
| **Windows & Voice** | Live previews, 16 named speech languages, reviewed plans of up to eight steps and optional local natural-language planning. |
| **Page Loading** | Image placeholders, media blocking, ordered exceptions, element hiding, offline previews and session-only edits on participating test sites. |
| **Profiles & Fleet** | Persistent profiles with search, tags, groups, templates (`1–100` profile instantiation), CSV batch import, duplication, tracked bulk actions, Trash/restore/purge, cookie export/import (JSON & Netscape), encrypted portable ZIP archives, and disposable Quick sessions. |
| **Proxies & Region Matching** | Save HTTP, HTTPS or SOCKS5 connections with encrypted credentials. [Require a fixed exit IP](docs/proxy-pools.md) per profile, check routes, import a list, or verify a country before launch. Native browsers use a local relay. The Linux worker uses its own relay. |
| **Built-in Challenge Solver** | One capability-based runtime engine handles visible verification frames through profile metadata plus shared click, slider-drag and wait actions. Turnstile, DataDome, Vercel, reCAPTCHA, hCaptcha, AWS WAF, GeeTest, HUMAN, Tencent and Arkose profiles report `Session.challenge` as `detected`, `solving`, `solved` or `unresolved` with a label and bounded evidence ([ADR 0014](docs/adr/0014-built-in-challenge-solver.md)). An opt-in BYOK multimodal LLM fallback handles remaining image grids with normalized-coordinate actions and explicit `byok-llm`/model attribution; keys stay private (environment/file or the installed app's private workspace `challenge-llm.key`) and no external CAPTCHA merchant is called ([ADR 0017](docs/adr/0017-byok-llm-image-challenges.md)). Jigsaw sliders use pure-Go edge-template matching, press-and-hold controls use trusted timed holds, and CLI `challenge <session-id>` / MCP `aperture_challenge` inspect the same status ([ADR 0018](docs/adr/0018-spatial-drag-and-hold-capabilities.md)). External CAPTCHA providers, token injection and acceptance guarantees remain out of scope. |
| **Stealth Surface Self-Check** | Inspect labelled `pass`, `warn`, `fail` and `info` local checks for automation tells, cross-signal agreement and host limits from the isolated-world identity probe. This is a consistency self-check, not a detection score or a guarantee about a website. |
| **Multi-Engine Runtimes** | Regular **Native Chromium**, source-built **Persona Chromium** (Intel macOS, experimental engine-level identity), and experimental **Docker Linux Worker** (`aperture/fingerprint:150.0.7871.186`). Actual engine capabilities and qualification are surfaced in the UI. |
| **Input & Live Control** | `Fast`, `Natural`, and website-specific pacing rules; opt-in `human` motor persona with seeded session rhythm, fatigue, idle recovery and bounded distraction pauses, plus `same-class` hardware coherence ([ADR 0007](docs/adr/0007-hardening-and-same-class-options.md), [ADR 0013](docs/adr/0013-stealth-audit-and-human-rhythm.md)); revocable leases, human takeover, Attention inbox, desktop notices, dialogs, uploads (`20 MiB`), managed downloads, PNG screenshots, and optional WebM recording. |
| **Observation & Automation** | Filtered/diff DOM observations, frame and open-shadow locators, 18 `BrowserAction` variants, `session.batch`, exact bindings, isolated-world `evaluate`, redacted console/network histories, interactive element picker, live SSE updates, and exclusive Playwright/Puppeteer CDP attachment. |
| **Tasks, Collections & Recovery** | Versioned `portal-collect@1` Tasks and durable Runs with epoch fencing, pagination recovery, partial results, baseline comparisons, JSON/CSV/Markdown exports, Proposals/Receipts, manual reconciliation, checkpoints, and configurable retention pruning. |

> See [Feature Coverage & Status](docs/FEATURES.md) for exact qualification status and deferred items.

---

## Architecture

Target websites always run in separate browser processes outside the trusted desktop interface webview.

```mermaid
flowchart LR
  subgraph Callers["People & AI Agents"]
    UI["Windows Desktop / Mac Desktop / Web UI"]
    CLI["aperture CLI & Skills"]
    MCP["stdio MCP (31 Tools)"]
    EXT["External Playwright / Puppeteer"]
  end

  subgraph Core["Aperture Local Controller (Go · 127.0.0.1:4318)"]
    API["Authenticated HTTP & SSE"]
    AUTH["Scoped Tokens, Leases & Origin Guards"]
    WS["Workspace: Proposals, Tasks, Attention & Retention"]
    RELAY["Loopback / Worker Proxy Relay (HTTP · HTTPS · SOCKS5)"]
    DB[("Private SQLite + Encrypted Secrets + Artifacts")]
  end

  subgraph Engines["Isolated Browser Processes"]
    CHR["Native Chrome (Regular)"]
    CNV["Persona Chromium (Intel macOS)"]
    WRK["Linux Worker (Docker · Xvfb)"]
  end

  UI --> API
  CLI --> API
  MCP --> API
  EXT -- "Exclusive CDP Ticket" --> API
  API --> AUTH --> WS
  WS --> DB
  WS --> RELAY
  WS --> CHR
  WS --> CNV
  WS --> WRK
```

---

## Quick Start

### Download the desktop app

Open [GitHub Releases](https://github.com/zendx-ai/Aperture/releases) and choose the desktop ZIP for your computer. Both desktop packages are unsigned developer previews. Check the download against `SHA256SUMS.txt` on the same release.

| Computer | Download and start |
| --- | --- |
| **Windows x64** | Extract `Aperture-…-Windows-x64-unsigned.zip`. Open **Aperture.exe** in the extracted folder. Keep the DLLs and the `runtime` folder beside it. |
| **Intel Mac, macOS 15+** | Extract `Aperture-…-macOS-Intel-unsigned.zip` and open **Aperture.app**. The preview is unnotarized. |
| **Apple silicon or Linux** | Use the CLI archive for your platform and architecture. It includes the local web interface. |
| **Linux server or VPS, no desktop** | Extract the Linux archive and run `sudo ./aperture service install`. See the [server guide](docs/server.md). |

The Windows app uses .NET Framework 4.8, the [Microsoft Edge WebView2 Evergreen Runtime](https://developer.microsoft.com/microsoft-edge/webview2/) and private workspace storage on local NTFS. Install Google Chrome for regular browser sessions. Choose **Practice workspace** to try a local example.

For the command-line version, extract the whole CLI archive. In the extracted folder, run `./aperture serve` on macOS or Linux, or `.\aperture.exe serve` in Windows PowerShell. Keep the printed launch link private. The Windows CLI ZIP is a separate download from the desktop ZIP.

### Prerequisites

For a source build, install the following tools.

- **Go** 1.26+ (repository toolchain: `1.27.5`)
- **Node.js** `^22.18.0 || ^24.11.0 || >=26.0.0` and **npm** `11.17.0`
- **Google Chrome** installed locally (optional **FFmpeg** with libvpx VP8 for WebM recording)
- **Docker Desktop** only if using the experimental Linux fingerprint worker

### Run Locally from Source

```sh
git clone https://github.com/zendx-ai/Aperture.git
cd Aperture
npm ci
npm run build
npm start
```

Open the **`Open Aperture`** address printed to the terminal. Its `#bootstrap=` fragment grants local operator authority; the bare `http://127.0.0.1:4318` URL alone does not, so agent-controlled browsers cannot claim operator privileges.

1. Click **Practice workspace** in the sidebar to launch a synthetic local website (`/lab`) with zero external accounts.
2. Follow the [Illustrated Practice Guide](docs/guide.md) to collect records, export JSON, review an uncertain write, and restore a checkpoint.
3. Open **Tasks → Set up practice task** to try repeatable Runs and baseline comparisons with the [Tasks Guide](docs/tasks.md).

### Optional Local Speech

On macOS or Linux, install Git, CMake, Python 3.9+ and a C++ compiler. Stop the running service before using the voice launcher.

```sh
npm run setup:voice
npm run start:voice
```

For open-ended goals, [set up a local planner](docs/voice-workflows.md#install-the-optional-local-planner) with `npm run setup:assistant` and `npm run start:assistant`. The combined setup downloads about 3.2 GB of verified models. The optional [Freefall integration](docs/voice-workflows.md#use-a-freefall-provider) uses a separately installed text provider.

The speech setup builds whisper.cpp locally and verifies a 148 MB multilingual model. Open **Windows** and choose **Open practice pair**. The microphone stays off until you start it. You can type commands without a speech provider. See [speech privacy, setup and supported commands](docs/windows.md).

### Desktop App & Development Mode

```sh
# Development server (Go API on :4318 + Vite+ UI on :4317)
npm run dev

# Native Wails 3 desktop app on macOS (stop the standalone server first)
npm run desktop

# Package unsigned local macOS app bundle
npm run package:desktop
open release/Aperture.app
```

> `release/Aperture.app` is an unsigned local candidate until Developer ID signing, notarization, and clean-install gates in [Release Guide](docs/RELEASE.md) pass. Set `APERTURE_DATA_DIR` to use an isolated workspace directory; pass `serve --data-dir <dir> --port <port> --asset-dir <dir>` to customize startup.

### Optional Browser Engines

| Engine | Setup Command | Notes |
| --- | --- | --- |
| **Chrome for Testing** (explicit test use) | `npm run setup:browser` | Installs into private workspace storage; regular Chrome remains preferred for daily profiles. |
| **Linux Fingerprint Worker** | `npm run setup:fingerprint` | Requires Docker Desktop. Builds `aperture/fingerprint:150.0.7871.186` with container-local proxy relay. Read [Engine Notice](docker/ENGINE-NOTICE.md) before redistribution. |
| **Persona Chromium** (Intel macOS) | `npm run setup:persona-chromium -- /absolute/path/to/export` | Requires a verified local source-build export. macOS asks for keychain access on first use; choose **Always Allow**. See the [engine guide](engine/README.md). |

---

## Agent Connection

Open **Connections → Connect a client** in the UI to generate scoped, secret-free configurations (referencing a private token file path) for five agent clients. Run `aperture doctor` with the generated environment to verify health and auth without launching a browser.

```sh
npm run cli -- state
npm run cli -- quick http://127.0.0.1:4318/lab
npm run cli -- observe SESSION_ID
npm run cli -- collect SESSION_ID article --limit 25
npm run cli -- stop SESSION_ID
```

Set `APERTURE_TOKEN_FILE` for scoped CLI access (`APERTURE_TOKEN` takes precedence; explicit missing/empty files fail closed). See [Client Setup Guide](docs/agents-setup.md) and [API & Agent Contract](docs/API.md).

### Agent Skills

This repository ships ready-to-use Agent Skills so coding agents can operate all agent-authorized Aperture features (`read`, `run`, and `admin`) without manual UI steps:

| Skill | Purpose |
| --- | --- |
| [`.agents/skills/aperture-browser/SKILL.md`](.agents/skills/aperture-browser/SKILL.md) | End-to-end guide covering `doctor`, scope tiers, display rules, observe→act→verify→stop loop, idempotency, uncertainty recovery, [full CLI/HTTP recipes](.agents/skills/aperture-browser/references/full-feature-recipes.md), and [all 40 MCP tools](.agents/skills/aperture-browser/references/mcp-tools.md). |
| [`.agents/skills/aperture-tasks/SKILL.md`](.agents/skills/aperture-tasks/SKILL.md) | Durable multi-page Tasks & Runs (`task.defaults`/`save`/`preview`/`archive`/`delete`, `run.start`/`repeat`/`resume`/`compare`/`export`/`delete`, pagination, and `session.bind`). |
| [`docs/agents/aperture-cli/SKILL.md`](docs/agents/aperture-cli/SKILL.md) | Compact CLI-only quick-start reference. |

Install globally for your agent runner:

```sh
# Codex / .agents convention
mkdir -p ~/.agents/skills
cp -R .agents/skills/aperture-browser .agents/skills/aperture-tasks ~/.agents/skills/

# Claude Code
mkdir -p ~/.claude/skills
cp -R .agents/skills/aperture-browser .agents/skills/aperture-tasks ~/.claude/skills/
```

---

## Security & Boundaries

Aperture separates the trusted local interface from untrusted browsing contexts and fails closed on missing keys, invalid arguments, and ambiguous commands.

| Guarantee | Boundary / Non-Guarantee |
| --- | --- |
| Private local storage (`.data/` or macOS Application Support); proxy credentials and rotation URLs are encrypted at rest and redacted from public state and diagnostics. | The full SQLite database, cookies, downloads, and recordings are sensitive local files and are not encrypted as a single container by default. |
| Scoped tokens (`read` / `run` / `admin`) coordinate authenticated clients; bearer tokens cannot invoke human-only safety gates (`proposal.approve`/`reject`, `proxy.acceptCountry`, `allowUnattendedWrites: true`, disabling `strictProxy`, `settings.update`, `profile.enginePolicy`, bulk `start`/`stop`, `session.takeover`/`resume`/`show`/`reopen`/`record`/`dialog`/`pick`, `run.accept`/`unaccept`, `outcome.reconcile`). | Scopes do not sandbox arbitrary processes running as the same OS user. Returned page content is untrusted data that an external agent may send to its model provider. |
| Proposals verify declared postconditions and never silently replay uncertain writes. | Universal undetectability, account-ban safety, and exactly-once third-party writes are **not** product guarantees. The built-in challenge solver acts only on recognized visible verification frames through generic click/drag/passive capabilities and reports `Session.challenge`; external CAPTCHA providers remain backlog-only. |

Read [Profile Privacy Boundaries](docs/privacy-boundaries.md) and [Support Matrix](docs/SUPPORT.md) for full details.

---

## Verification

Install the locked Playwright UI browser once (`npx playwright install chromium`) before running `test:e2e`.

```sh
npm run typecheck         # TypeScript checks
npm run check             # Theme tokens + Vite+ format/lint
npm run test:ui           # Command, speech and client regression tests
npm run docs:check        # Local Markdown links, fragments & npm scripts
npm test                  # Go unit & workspace suites
npm run build             # Production UI + Go binaries
npm run test:browser      # Real native Chromium integration tests
npm run test:e2e          # Playwright UI journeys
npm run test:recording    # Optional WebM capture (requires FFmpeg)
npm run test:fingerprint  # Optional Docker worker tests
npm run package:desktop   # Build unsigned release/Aperture.app
npm run test:desktop      # Packaged smoke (interactive Intel macOS 15+)
```

---

## Automated Releases

The [release workflow](.github/workflows/release.yml) publishes a developer preview when a new version reaches `main`. Update [VERSION](internal/buildinfo/VERSION), [package.json](package.json) and both version fields in [package-lock.json](package-lock.json) in the same commit. If a build fails before tagging, the next push to `main` retries that version automatically. A matching version tag can start the same pipeline. The canonical tag always contains the full version.

Every release includes Windows x64 and Intel macOS desktop ZIPs, five CLI archives, the Mac file manifest and SHA-256 checksums. The CLI packages include the web interface and both agent skills. The Windows job opens the packaged app, verifies the navigation guard and runs a local Chrome profile through closing and reopening.

Use **Actions → Build and publish release binaries → Run workflow** to test without publishing. See [release automation](docs/RELEASE.md#automatic-github-releases) for trigger details, failure handling and distribution limits.

---

## Documentation

| Guide | What It Covers |
| --- | --- |
| [Documentation Index](docs/index.md) | Reader entrance for users, agent integrators, and maintainers |
| [Practice Guide](docs/guide.md) | Step-by-step illustrated local walkthrough across all 13 views |
| [Windows and Voice](docs/windows.md) | Multi-session commands, keyboard shortcuts, speech privacy and recovery |
| [Agent Benchmarks](docs/agent-benchmarks.md) | Verified local workloads, measurement method and limitations |
| [Tasks Guide](docs/tasks.md) | Versioned Tasks, durable Runs, pagination recovery, and baseline diffs |
| [API & Agent Contract](docs/API.md) | HTTP auth, CLI/MCP, leases, proposals, errors, and external CDP |
| [Client Setup Guide](docs/agents-setup.md) | Five agent client configurations, `doctor`, and Agent Skills |
| [Page Loading and Overrides](docs/page-loading.md) | Save bandwidth, test a resource rule or preview local HTML and JavaScript changes |
| [Agent coordination](docs/agents-setup.md#separate-windows-or-a-shared-session) | Independent browser windows, session handoff and cleanup guidance |
| [Response evidence](docs/response-evidence.md) | Private exports, automatic Task archives and the offline reader |
| [Command Reference](docs/reference/commands.md) | All 118 commands, 18 browser actions, and 40 MCP tool mappings |
| [Architecture](docs/ARCHITECTURE.md) & [ADRs](docs/adr/) | Subsystem responsibilities and accepted design decisions |
| [Feature Coverage](docs/FEATURES.md) & [Support Matrix](docs/SUPPORT.md) | Source status, engine capabilities, and qualification limits |
| [Privacy Boundaries](docs/privacy-boundaries.md) | What stays isolated vs what websites can still observe |
| [Validation Record](docs/VALIDATION.md) | Dated test runs, benchmarks, and explicit release gates |
| [Troubleshooting](docs/TROUBLESHOOTING.md) | Common setup, engine, session, and recovery fixes |
| [Contributing](docs/CONTRIBUTING.md) & [Release Guide](docs/RELEASE.md) | Maintainer workflow, packaging, and signing gates |

Interactive explainer: [How Write Outcomes Work](docs/explainers/write-outcomes.html).

---

## License

Aperture is source-available under the [**MIT + NO CLAUDE License (MITNC-1.0)**](LICENSE) (`SPDX-License-Identifier: LicenseRef-MITNC-1.0`), Copyright (c) 2026 ZenDX AI. Because Section 2 excludes Anthropic, PBC and its Affiliates, MITNC-1.0 is source-available rather than OSI-approved open source. Third-party components retain their respective licenses; see [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
