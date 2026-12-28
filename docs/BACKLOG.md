# Delivery and expansion backlog

Updated: 2026-12-21. Current scope covers all four approved expansion waves (local-only planning records), under [ADR 0005](adr/0005-agent-first-scope.md). The October 3 roadmap is historical research. Its demand-gated feature order and same-portal cohort rule are superseded. The [feature inventory](FEATURES.md) separates current source from planned and deferred capabilities.

## Finish accepted work

Work genuine blocking tickets first. Source presence does not complete a ticket's real-client, browser or packaged acceptance.

| Wave | Delivery obligation | Status and remaining evidence |
| --- | --- | --- |
| 1 | Store/profile migration, Quick retention, session/operation correctness, launch hygiene, summary/paged state, identity contexts, display and geometry | Implementation and probes have dated records; exact conditions remain in tickets 01–07 |
| 2 | Authority contract, setup/doctor, grants, observations/locators, actions/dialogs/files, evaluate/diagnostics, external control, open-in-profile and Attention/notices | In current source; finish unqualified client, UI, framework and packaged acceptance in tickets 08.0–15 |
| 3 | Shared contract/migration, Proxy entity/revisions and relay, proxy checks, groups/views/bulk, templates, Trash, cookie/archive/CSV transfer and site-observation panel | In source (tickets 16.0–23); continue exact-candidate and external qualification |
| 4 | Element picker, server-sent events, retention and takeover display | In source (tickets 24–27); complete visible-window and packaged qualification |

The local-only expansion decisions record owns detailed semantics. Proxy changes cannot bypass active-use checks, imports must disclose loss, Trash does not imply automatic deletion, and retention must preserve unresolved evidence and replay tombstones.

## Optimize the approved collection journey

The user selected lower supervision for signed-in portal collection, comparison and export. The [blueprint](BLUEPRINT.md#improve-the-recurring-journey) describes the recommendations from the local-only October 23 research (`.scratch/product-optimization-2026-10-23/research.md`).

- Complete installation and actual-client qualification, then guide first use through a correct exported collection.
- Measure a changed second Run and comparison, including setup, authentication and recovery effort.
- Build a dated readiness view from existing Task checks, keeping unchecked account identity explicit.
- Improve Attention explanations and continuation while preserving current control and pagination contracts.
- Expose coverage and comparison eligibility beside records and exports.
- Improve reviewable Task authoring through existing agent save/preview and the element picker.
- Measure observation cost and responsiveness before adding caching, warm pools or batching.

These proposed improvements need scoped implementation tickets. They do not create a demand gate for waves 3–4 or add an embedded model.

## Deferred product families

| Family | Retained possibility and decision needed |
| --- | --- |
| Scheduled and remote execution | Local schedules, missed-run/overlap policy, customer-managed runners or managed cloud. A sleeping/off computer cannot execute locally. |
| General workflows | Arbitrary scripts, embedded planning, visual RPA, multiwindow synchronization and recipe/plugin marketplace; each needs authority, maintenance and execution contracts. |
| Teams and sync | Named operators, assignment/reviewer roles, audit export, encrypted profile sync and conflict recovery. Current workspace is single-owner. |
| Engines and platforms | Licensed/deeper owned personas, Windows/Apple Silicon qualification and additional browser families; require measured need and exact rights/security/update evidence. |
| Network breadth | Per-profile VPN/DNS/IPv6, providers and proxy shop. Approved wave 3 covers reusable proxies and route checks, not OS-wide isolation. |
| Browser customization | Managed extensions, bookmarks, cookie warm-up, vendor-specific importers, PDF workflows and richer accessibility/IME beyond qualified behavior. |
| Resources | Optional loading policies, warm pools, CPU accounting and memory presets with correctness/resource measurements. Approved events/retention remain separate obligations. |
| Recording and outputs | Agent Cast annotations, action-aligned replay, sharing, selected sheets/webhook delivery and remote notices. Built-in screenshots/WebM and exports already exist. |
| Mobile and media | Touch/mobile, WebKit/Android, real devices/cloud phones, camera/microphone simulation. A viewport setting does not qualify a mobile device. |
| Commercial/enterprise | Billing, licensing/trial/offline grace, SSO, organizational policy, certifications and automatic update/rollback. Manual release/update machinery exists; no payment provider or certification is established. |
| Languages and jobs | Chinese UI and maintained platform recipes. Unicode is current; Reddit/REDnote, BOSS直聘 and Taobao remain scoped research candidates. |

## Automatic challenge providers

External automatic CAPTCHA providers remain **backlog-only**. The existing provider contract is not a working external provider. The local [built-in capability-based challenge solver](adr/0014-built-in-challenge-solver.md) is current runtime behavior for recognized click, slider and passive verification surfaces and reports evidence on `Session.challenge`; manual Attention, takeover and resume remain available.

A future integration needs explicit provider choice, private credentials, supported families, time/cost/concurrency limits, cancellation and attribution. Provider success does not prove destination acceptance or completion. Preserve control generations and operation identity; never replay uncertain submissions automatically. No provider was purchased or invoked by this work.

## Release and commercial gates

Close exact-candidate qualification and external distribution gates under [Release](RELEASE.md). Keep engine rights and experimental worker limits explicit. Earlier passing checks retain their dates and scope.

Commercial claims still require repeat use, correct accepted results, payment and sustainable support. Compare the user's competent current method under matched conditions. Preserve source-backed limitations and comparative uncertainty instead of generalized anti-detection rankings. The [blueprint](BLUEPRINT.md#price-and-commercial-evidence) owns pricing hypotheses.
