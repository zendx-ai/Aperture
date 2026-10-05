# Commercial product blueprint

## Product decision

Build a maintained local Chromium browser workspace for developers and small technical automation teams using their existing agents. Research/search/collection is the first recurring job; reviewed posting and account operations share the same profiles and recovery model. Quick sessions minimize setup, saved profiles preserve continuity, and advanced controls remain explicit.

The first draft implements the complete 40-story specification in `.scratch/aperture-v1/spec.md`. It is a working local product for evaluation. Commercial release still needs the evidence and distribution work below. The user delegated recommended decisions; one senior developer works eight hours daily with advanced coding agents. No paid infrastructure budget or deadline is invented.

## Research and competitive edge

The research covered the ten shortlisted products, an expanded 20-product audit, 29 feature categories, 20 initial community observations and 18 additional substantive community records. Evidence includes original GitHub issues/fixes, provider documentation, Reddit/forum posts and qualified customer reviews. Those counts describe coverage, not statistical demand. Chinese coverage is strongest for REDnote tooling and weaker for BOSS直聘/Taobao.

The strongest actionable complaints concern lost sessions, wrong-page results, incomplete comment collection, unreliable publication confirmation, hard recovery and operating cost. Some cited failures were already fixed by competitors. Profiles, humanization, MCP, recording, locks and recovery are not novel individually. Our edge is a **hypothesis**: completing the whole job with fewer manual repairs at equal correctness, in one legible local workspace.

Evidence and precise citations:

- [20-competitor audit](../.scratch/fingerprint-browser-product/research/deep-competitor-gap-audit.md)
- [Community needs and fix-status ledger](../.scratch/fingerprint-browser-product/research/deep-community-needs.md)
- [Counterevidence and comparative validation](../.scratch/fingerprint-browser-product/research/edge-falsification-and-validation.md)
- [Pricing, market and cost scenarios](../.scratch/fingerprint-browser-product/research/community-pain-and-market.md)
- [Reference revisions and licensing](../.scratch/fingerprint-browser-product/research/reference-source-audit.md)

## Complete feature inventory

“Draft” means the stated subset is implemented; it does not imply full competitor parity. The remaining scope is retained rather than hidden behind a generic “advanced mode.”

| Category | Working draft | Expansion |
| --- | --- | --- |
| 1. Entry modes | Quick, Persistent and Inspect presets | Task-specific onboarding/templates |
| 2. Browser identity | Native host path; seeded Linux worker; locale/timezone/viewport | Maintained coherent engine-level identity surfaces and explicit compatibility matrix |
| 3. Identity continuity | Stable per-profile seed/configuration | Engine pinning per profile, upgrade/migration history and regression gates |
| 4. Network identity | BYO proxy, encrypted credentials, explicit failures | Exit-IP/geo/DNS/WebRTC preflight and continuous consistency; provider adapters |
| 5. VPN/DNS | Browser/worker network configuration only | Per-profile VPN and DNS route controls |
| 6. Persistence | Real saved browser directories; disposable quick state | Declared extension/permission/bookmark and cross-platform portability policies |
| 7. Profile operations | CRUD, clone, tags, search, notes | Bulk operations, templates, folders, trash and transfer |
| 8. Recovery | Durable journal, stopped-profile checkpoints, verified new-profile restore | Retention, encrypted portable exports and migration preview |
| 9. Agent interfaces | Local HTTP, CLI and MCP tools | SDKs and mediated Playwright/Puppeteer/Selenium bridges where supported |
| 10. Observation | Page text/elements, document revisions, multi-page control | Frames, richer accessibility and structured schemas |
| 11. Input | Immediate/paced mouse, keyboard and scrolling | Measured per-action tuning and deterministic replay controls |
| 12. Human takeover | Lease revocation, preview, manual input and attention/resume | Stronger per-client roles and remote observer permissions |
| 13. Fast execution | Reused sessions, compact agent outputs and local transport | Benchmarked batching, warm pools and end-to-end latency budgets |
| 14. Resources | Capacity, agent idle expiry, RSS/traffic metrics | Adaptive budgets, CPU measurements, optional loading policies and benchmarked memory presets |
| 15. Deployment | Local Go service, Intel macOS Wails 3 app, Linux fingerprint worker | Signed Windows/Apple Silicon builds and optional remote runners |
| 16. Workflow tooling | Typed actions and durable outcomes | Schedules, queues, saved scripts, visual RPA and multiwindow synchronization |
| 17. Observability | Operations/activity, verification and artifacts | Per-step diagnostics, filtered network/console traces and support bundles |
| 18. Video | Opt-in local WebM and screenshots | Agent Cast annotations, redaction, action alignment and optional sharing |
| 19. Files/extensions | File uploads and generated artifact downloads | Browser download manager, PDF and managed extensions |
| 20. Teams | Single-owner local workspace with agent coordination | Accounts, roles, profile assignment, audit export and shared execution |
| 21. Secrets/data | Private directories, encrypted proxy secrets, redacted summaries | OS keychain, token scopes, retention and customer-controlled sync |
| 22. Access/challenges | Manual handoff and provider interface | Optional CAPTCHA providers, cost controls and verified-agent integrations |
| 23. Mobile | Configurable viewport only | Touch/mobile emulation, explicit Android/WebKit/real-device distinctions |
| 24. Media inputs | No camera/microphone simulation | Owned-application QA demand assessment before implementation |
| 25. Maintenance | Pinned worker artifact/checksum and declared limitations | Engine update pipeline, signed installers, rollback and published compatibility history |
| 26. Commercial | Pricing/validation plan, local working evaluation | Billing, license/offline grace, metering and support terms |
| 27. Research | Visible records, source/time, append/dedupe and three exports | Site recipes, pagination/cursors, richer schemas and verified completeness |
| 28. Operations | Reviewable declared writes, duplicate suppression and uncertainty | Maintained platform-specific preflight, receipts and attachment checks |
| 29. Platform recipes | Controlled practice site and generic browser primitives | Versioned Reddit/REDnote, then BOSS直聘/Taobao workflows with acceptance evidence |

## First paid release

The [production expansion](../.scratch/aperture-production/spec.md) implements the next core: versioned configurable Tasks, durable Runs, rendered field capture, pagination and detail pages, exact bindings, reviewable partial output, comparisons, scoped credentials, diagnostics and explicit release gates. Its [live community research](../.scratch/aperture-production/research/live-demand.md) adds original X posts and current competitor counterevidence. These are implementation and validation claims, not proof of paying demand or superiority. The inventory above retains the original draft/expansion distinction; use the [Tasks guide](tasks.md) and current acceptance tickets for the new subset.

The [2026-10-03 feature roadmap](feature-roadmap-2026-10-03.md) governs the next addition order. It narrows the paid experiment to one authorized customer-portal retrieval/comparison/export job and one accepted output, with a thin Tasks/Runs view over the existing browser and external-agent interfaces. Start with read/collect work and on-demand Repeat; the named social/job/shopping platforms remain compatibility-research candidates. Scheduling, embedded-model orchestration, teams and cloud are demand-gated expansion. The broader inventory remains intact.

Start with local operator licensing and BYO agents/models/proxies. Test **$29/operator/month** with a usable **14-day trial**, both hypotheses. Compare real choices around $19/$29/$39. Unlimited stored profiles can coexist with clearly measured active capacity. Do not bundle unlimited proxy traffic, model tokens or bespoke site maintenance. Keep exports and honest recovery available during evaluation.

Validate against the strongest free/local alternative and a hosted browser under matched tasks, network, accounts and model settings. Measure accepted output correctness, missed/duplicated records, unintended effects, human repair minutes, warm/cold latency, peak memory and total cost. Include long drafts, stale pages, dropped responses, process restarts and challenge handoff.

Proposed early gates: ten qualified recurring-workflow users; six demonstrate the problem; five use the draft for two weeks; three independently pay; at least four of the five repeat useful work in week two. These are stopping rules, not market estimates. No outreach or payment collection has occurred.

The $29 hypothesis needs support after onboarding below roughly ten minutes/user/month or a higher price supported by demand. At an illustrative $60/hour founder cost, 30 minutes of monthly support already costs $30 before fees and development. Compare contribution after payment fees, support, engine rights and infrastructure; no revenue forecast or top-down TAM is claimed.

## Release order

1. Complete and validate this local draft, including realistic failure paths and packaging.
2. Run representative customer jobs and comparisons; repair measured reliability and performance gaps. Earn individual platform-workflow claims.
3. Resolve exact binary redistribution, sandbox, signing/notarization, update/rollback and data-retention requirements; ship supported installers.
4. Introduce paid licensing once repeat usage and payment evidence justify it.
5. Expand from the inventory according to paid demand, beginning with bulk profiles, network consistency and maintained recipes. Add cloud/teams/RPA/mobile only when their separate operating costs are supportable.

The ambition remains broad coverage. Universal human indistinguishability, “passes all anti-bot systems,” permanent account safety and complete automation of all four sites are not testable release guarantees.
