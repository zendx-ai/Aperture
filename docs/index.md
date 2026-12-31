# Aperture documentation

Aperture keeps browser identities, coordinates people and agents, and preserves the results of browser work. Choose the path that matches your task.

[Feature coverage and status](FEATURES.md) maps all current capability families to their guides, qualification evidence and planned work. The [current blueprint](BLUEPRINT.md) explains the user-selected portal collection/comparison optimization.

[What an Aperture profile separates](privacy-boundaries.md) explains identity reports, the local stealth surface audit, engine limits and information that websites can still observe.

## Use Aperture

[Download and open the desktop app](../README.md#download-the-desktop-app) on Windows x64 or Intel macOS. For release automation, see [automatic GitHub releases](RELEASE.md#automatic-github-releases).

[Run Aperture on a Linux server](server.md) that has no desktop, and control it from your own computer.

[Work across windows](windows.md) to open two practice browsers, direct one by number and collect from both.

[Find a saved profile by website account](guide.md#website-accounts) from the desktop or use [the agent lookup](agents-setup.md#find-a-profile-by-website-account).

[Coordinate independent agents](agents-setup.md#separate-windows-or-a-shared-session) or [archive and browse public responses offline](response-evidence.md) from a session or Task.

[Manage page loading](page-loading.md) to limit downloads and review changes on a test site.

1. [Install and launch](../README.md#quick-start).
2. [Complete the practice workflow](guide.md): collect five records, export them, review a note and restore a checkpoint.
   [Repeat a collection Task](tasks.md): configure a source, recover a Run and compare saved results.
3. [Explore write outcomes](explainers/write-outcomes.html): change the scenario and see why missing confirmation produces uncertainty.
4. [Resolve a problem](TROUBLESHOOTING.md).
5. [Check supported environments and evidence](SUPPORT.md).

The interactive page opens directly in a browser from this checkout. In a source viewer that displays HTML text, download/open the file or use the local preview instructions in [Documentation maintenance](DOCUMENTATION.md#preview-and-check).

[Voice workflows](voice-workflows.md) covers ordered plans, multilingual shortcuts, reviewed profile actions, local planning and the optional Freefall provider bridge.

## Connect an agent

[Measure agent workloads](agent-benchmarks.md) with a local form and a 30,000-row fixture.

- [Proxy pools and fixed IPs](proxy-pools.md) covers provider compatibility, secret handling and per-profile checks.
- [Connection and API guide](API.md): HTTP authentication, CLI/MCP, ownership, observations and declared writes.
- [Client setup guide](agents-setup.md): scoped token files, five client configurations, doctor and the Agent Skills.
- [Aperture Browser skill](../.agents/skills/aperture-browser/SKILL.md) and [Tasks skill](../.agents/skills/aperture-tasks/SKILL.md): complete agent-operable CLI/MCP/HTTP recipes and explicit human-only boundaries.
- [Complete command reference](reference/commands.md): every command and browser action, required fields and restrictions.
- [Control and recovery diagrams](diagrams/control-and-recovery.md): sessions, leases, proposals and receipts.
- [Natural input](NATURAL_INPUT.md): pacing, supported text behavior and cancellation.

## Maintain the project

- [Contributor workflow](CONTRIBUTING.md): the local Ask Matt route from a request to reviewed work.
- [Domain glossary](../CONTEXT.md): use these terms in code, tickets and explanations.
- [Architecture](ARCHITECTURE.md) and [ADR 0001](adr/0001-wails-go-runtime.md): responsibilities and the Go/Wails decision.
- [Fixed proxy exit decision](adr/0009-fixed-proxy-exit.md) explains the profile guard and workspace compatibility.
- [Proxy credential relay decision](adr/0006-native-proxy-credential-relay.md): native loopback relay and container-local worker proxy relay.
- [Hardening & same-class options decision](adr/0007-hardening-and-same-class-options.md): isolated checks, webdriver hygiene, `hardwareMode` and `behaviorMode`.
- [Stealth audit and human rhythm decision](adr/0013-stealth-audit-and-human-rhythm.md): local consistency checks, session-scoped fatigue/distraction and explicit anti-bot boundaries.
- [Chromium-only persona engine decision](adr/0020-chromium-persona-engine-architecture.md): unified Chromium-family engine registry, single-writer `FieldOwner` guards, private personas and licensing boundaries.
- [Retired engine decision](adr/0022-retire-native-fingerprint.md): why `persona-chromium` replaced `native-fingerprint`.
- [Linux server decision](adr/0021-linux-server-host.md): private virtual displays, sandbox policy and the systemd service.
- [Durable Tasks decision](adr/0003-durable-task-runs.md): immutable Run snapshots, fencing, evidence and bounded recipes.
- [Documentation maintenance](DOCUMENTATION.md): ownership, style, checks and capture instructions.
- [Build, signing and manual updates](RELEASE.md): exact candidate inventory, release gates and installation qualification.
- [Validation history](VALIDATION.md) and [documentation verification](documentation-validation.md): what was checked, on which scope.

## Understand scope and decisions

- [Desktop workflow study, 28 December 2026](research/desktop-workflows-2026-12-28.md) compares 53 tools, records six desktop scenarios and prioritizes the next usability experiments.

- [Product purpose](../PRODUCT.md), [commercial blueprint](BLUEPRINT.md) and [expansion backlog](BACKLOG.md).
- [Current feature inventory](FEATURES.md) and [agent-first decision](adr/0005-agent-first-scope.md).
- [Commercial optimization summary](BLUEPRINT.md) and [October 23 verification record](documentation-validation.md#23-october-2026-feature-coverage-and-product-optimization); detailed research and consultation records under `.scratch/product-optimization-2026-10-23/` remain local-only.
- [October 3 roadmap](feature-roadmap-2026-10-03.md): historical research; ADR 0005 supersedes its feature-demand gates and same-portal cohort requirement.
- [Design system](../DESIGN.md).
- [Linux engine provenance and limits](../docker/ENGINE-NOTICE.md), [persona-chromium engine](../engine/README.md), [rendering evidence](rendering-validation.md) and [third-party notices](../THIRD_PARTY_NOTICES.md).
- [Research and review history](HISTORY.md). (Detailed internal planning and research records under `.scratch/` and `.impeccable/` are local-only and excluded from the public repository.)

Current instructions describe the Go controller and desktop apps for Windows and Intel macOS. Earlier Electron/TypeScript research is retained as dated evidence. The [support matrix](SUPPORT.md) makes that distinction explicit.
