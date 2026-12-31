# Feature coverage and status

Updated 2026-12-28. This inventory links current capabilities to their owning guides. The [documentation validation record](documentation-validation.md) describes earlier snapshots. Exact fields, limits, authority and transport mappings live in the [command reference](reference/commands.md) and [API guide](API.md).

## Read the status correctly

**In source** means the implementation is present in the inspected tree, including uncommitted expansion work. **Planned** means an accepted ticket defines future behavior. **Deferred** means an accepted decision excludes the work from the current effort.

Qualification is separate. A feature is qualified only for the dated candidate, engine, platform and client covered by its evidence. Missing real-client or browser acceptance remains unqualified. **Blocked externally** describes release gates requiring credentials, rights or an external runner. This documentation review does not qualify the current app or competitors.

## Current capabilities

The guide covers all thirteen main pages. Use the [command reference](reference/commands.md) for the 118 registered commands and 40 MCP tools. [Profile privacy boundaries](privacy-boundaries.md) describes how to interpret the identity inspector.

Every workspace page has a [right-click menu](guide.md#right-click-menus-and-profile-deletion). The profile menu also opens from **⋯**. Pause the Browser viewer or the Windows grid when you do not need live previews. Use **Trash** to restore a profile or permanently delete it after confirmation.

| Capability | What the user or agent can do | Owning instructions and limits |
| --- | --- | --- |
| Installation | Open the Windows x64 or Intel Mac desktop, run the local service or select a private workspace | [README](../README.md#quick-start), [Release](RELEASE.md); unsigned candidate and platform gates are explicit |
| Profile lifecycle | Create, edit, search, tag, group, duplicate, move to Trash, restore or purge. Save a Quick session as a profile. | [Practice guide](guide.md), [commands](reference/commands.md). Duplication copies settings into fresh website state. |
| Agent coordination | Choose separate controllers, hand off a session, inspect capacity and preview cleanup blockers. | [Shared service and private workspaces](agents-setup.md#separate-windows-or-a-shared-session) |
| Response evidence | Export eligible public responses manually or from a completed Run. Review archived documents offline in the app or retrieve exact keys through CLI and MCP. | [Response evidence and limits](response-evidence.md) |
| Website accounts | Add optional account labels to a saved profile. Find matching profiles from the desktop or CLI. | [Website accounts](guide.md#website-accounts), [agent lookup](agents-setup.md#find-a-profile-by-website-account). Labels cannot confirm sign-in. |
| Engines and identity | Select native Chrome, explicit testing/legacy modes, optional `persona-chromium` or experimental Linux worker; configure `hardwareMode` (`native` or `same-class`) and inspect capabilities | [Support](SUPPORT.md), [ADR 0007](adr/0007-hardening-and-same-class-options.md), [native engine](../engine/README.md), [worker notice](../docker/ENGINE-NOTICE.md); separate state or same-class alignment is not a universal persona |
| Proxy connections | Save endpoints, check routes, require a specific exit IP on launch and reopen, or verify a country. Provider account management stays external. | [Provider compatibility and agent operations](proxy-pools.md) |
| Identity settings | Configure locale, timezone, viewport, seed, `hardwareMode`, and reusable proxy (HTTP/HTTPS/SOCKS5); inspect geometry and hardware coherence diagnostics | [Practice guide](guide.md), [API](API.md); Linux worker accurately reports `--disable-spoofing=canvas` |
| Built-in challenge solver | One capability-based engine clicks verification controls or drags sliders to explicit/visual/end targets with trusted pointer input; declarative profiles cover Turnstile, DataDome, Vercel, reCAPTCHA, hCaptcha, AWS WAF, GeeTest, HUMAN, Tencent and Arkose, with visible-frame ranking, offscreen scrolling, active-frame BYOK crops, pure-Go edge-template jigsaw sliders and trusted press-and-hold gestures (ADR 0018), and report `detected`, `solving`, `solved` or `unresolved` on `Session.challenge` | [ADR 0014](adr/0014-built-in-challenge-solver.md); [ADR 0017](adr/0017-byok-llm-image-challenges.md) adds opt-in BYOK multimodal LLM visual fallback with private keys, normalized actions and `byok-llm` attribution; no external CAPTCHA merchant, token injection or acceptance guarantee; skipped for external control, dialogs and maintenance |
| Stealth surface audit | Inspect labelled `pass`/`warn`/`fail`/`info` local checks for automation tells, identity agreement and host limits in **Details → What sites see** | [Privacy boundaries](privacy-boundaries.md#reading-the-stealth-surface-audit), [ADR 0013](adr/0013-stealth-audit-and-human-rhythm.md); isolated-world self-observation, not a detection score or third-party acceptance test |
| Page loading | Image placeholders, media blocking, website-specific file rules, per-request sizes, hidden elements and reviewed test-site overrides | [Page loading](page-loading.md) |
| Session lifecycle/display | Start/stop saved or Quick sessions, show a window, reopen in a display mode | [Commands](reference/commands.md), [recovery](diagrams/control-and-recovery.md); cleanup must finish before reuse |
| Tabs and input | Navigate/back/forward/reload, create/switch/close pages, click/fill/type/press/scroll/pointer, wait/hover/select | [Browser actions](reference/commands.md), [practice guide](guide.md); locators, scope and current control apply |
| Pacing | Choose website rules, Fast or Natural for a grant, plus opt-in `behaviorMode` (`standard` or `human` motor persona with seeded session rhythm) on profiles and templates | [Natural input](NATURAL_INPUT.md), [ADR 0007](adr/0007-hardening-and-same-class-options.md), [ADR 0013](adr/0013-stealth-audit-and-human-rhythm.md); pacing does not verify readiness, hide server account graphs, or guarantee write success |
| Ownership and handoff | Acquire/release/recover agent control, request Attention, take over and explicitly resume | [API](API.md), [control diagrams](diagrams/control-and-recovery.md); stale grants cannot resume input |
| Durable grants/notes | Reuse private CLI grants, recover eligible same-client control and receive human notes | [Client setup](agents-setup.md), [troubleshooting](TROUBLESHOOTING.md); credential/client identity, locks, expiry and revocation govern recovery |
| Observations/locators | Read scoped, filtered, interactive or diff observations, frame/shadow references and file output | [Observation options](reference/commands.md#observation-options); document changes invalidate references, caps and fallbacks are explicit |
| Exact bindings | Resolve pinned text, records and staged files into fields; check resulting values | [Tasks](tasks.md), [commands](reference/commands.md); a successful binding does not confirm submission |
| Page evaluation | Evaluate JavaScript with a current grant and bounded result/deadline handling | [Evaluation](reference/commands.md#evaluate-and-buffered-diagnostics); isolated JavaScript is not an origin/network sandbox |
| Console/network | Read bounded/redacted diagnostic history with cursors and loss watermarks | [Diagnostics](agents-setup.md#inspect-an-expression-or-request-failure); console opt-in, network excludes headers/bodies, free-text redaction is not exhaustive |
| Dialogs/uploads | Apply dialog policy, answer human dialogs, stage regular files and upload by reference | [Files/dialogs](reference/commands.md#dialogs-downloads-and-ad-hoc-scope); staging is bounded and human response does not itself resume control |
| Downloads/screenshots | Inspect completed/interrupted downloads, retrieve artifacts, save PNG or request MCP JPEG | [Reference](reference/commands.md), [API](API.md); status, size and engine limits apply |
| Recording | Start/stop built-in local WebM recording | [Practice guide](guide.md), [Support](SUPPORT.md); requires FFmpeg, separate from Agent Cast |
| Windows and voice | Address live sessions by number, collect across windows, review an ordered plan or start a saved task. [Voice workflows](voice-workflows.md) include 16 named languages, local speech, optional Freefall planning and saved connection assignments. | [Windows and voice](windows.md). Human UI only. Local recognition requires a configured model and executable. |
| Collections | Capture visible records, append/deduplicate, page rows, open sources, export JSON/CSV/Markdown and delete | [Practice guide](guide.md), [commands](reference/commands.md); provenance and capture bounds remain attached |
| Task configuration | Read defaults, save/version/archive/restore Tasks, preview current page and configure bounded collection | [Tasks](tasks.md), [reference](reference/commands.md); admin-authorized save does not require human approval on every call |
| Durable Runs | Start, read, pause/resume/cancel/repeat; inspect events and retained records | [Tasks](tasks.md), [ADR 0003](adr/0003-durable-task-runs.md); immutable revisions, epochs, budgets and partial progress apply |
| Result packets/comparison | Export acknowledged data, accept a baseline and compare compatible Runs | [Tasks](tasks.md); acceptance retains limitations, removal requires compatible complete results on both sides |
| Pagination recovery | Resume a saved next-link cursor or restart stateful traversal with deduplication | [Tasks](tasks.md), [troubleshooting](TROUBLESHOOTING.md); recorded stateful restart keeps the Run partial |
| Proposals/receipts | Prepare/review/reject declared writes and verify original postconditions | [Write outcomes](explainers/write-outcomes.html), [control diagrams](diagrams/control-and-recovery.md); local deduplication is not exactly-once website execution |
| Attention/reconciliation | Resolve session/Run obstacles, proposals and uncertain outcomes in one inbox | [Practice guide](guide.md), [API](API.md); human reconciliation remains separate from machine verification |
| Desktop notices | Configure eligible unfocused macOS Attention notices | [Practice guide](guide.md), [Support](SUPPORT.md); packaged acceptance is separate, evaluation groups do not notify |
| Open in Profile | Open result/source URLs while acquiring or checking control | [API](API.md), [practice guide](guide.md); failures can return a private lease, conflicts do not silently use the OS browser |
| External control | Attach an admin-authorized framework through an exclusive CDP ticket, then detach | [API](API.md), [external lifecycle](diagrams/control-and-recovery.md#external-attachment-and-restart); mediated commands are fenced, external work has a weaker contract |
| Checkpoints | Save an inactive Profile with an integrity/coverage manifest; restore a new Profile | [Practice guide](guide.md), [Support](SUPPORT.md); original retained, authentication portability unguaranteed |
| Connections/doctor | Generate scoped configurations for five clients, diagnose health/auth/MCP/configuration, use CLI skill | [Client setup](agents-setup.md); documented formats differ from live-client qualification |
| Tokens/authority | Create read/run/admin credentials, replace/revoke and inspect access | [API](API.md), [reference](reference/commands.md); bearer tokens cannot claim human authority |
| State/activity/resources | Read summary state and paged records/operations/events; inspect capacity, idle policy and measurements | [API](API.md), [guide](guide.md); live events refresh views and retention requires an explicit policy or confirmed prune |
| Storage/support export | Keep private browser/client/artifact data, encrypted proxy secrets and keys; preview redacted diagnostics | [Security](../README.md#security--boundaries), [Troubleshooting](TROUBLESHOOTING.md); the complete database/files are not encrypted by default |
| Practice/accessibility | Exercise synthetic collection/write/restore; keyboard focus, reduced motion and Unicode paths | [Guide](guide.md), [Design](../DESIGN.md), [dated validation](VALIDATION.md); local fixtures do not certify external sites |

### Traffic and local resources

- **Browser → Details** shows session health on demand, the proxy assignment at launch, response traffic, resident memory and, where available, the macOS physical footprint.
- **Page files → Whole page traffic** groups measured sizes by encoding, resource, content category and status. [Page loading](page-loading.md) explains Minimal SSR, missing evidence and anonymous public reads.
- **Settings → Local capacity** summarizes running sessions using the existing samples. **Public read cache** shows aggregate statistics without request addresses or response bodies.
- [Worker health](agents-setup.md#check-isolated-workers) reads only explicitly supplied local worker directories. The existing single-worker lifecycle commands remain available.

## Permissions and data handling

The [API authority matrix](API.md) owns each operation's permission contract. Scopes do not replace leases, origins, Run epochs or human-only decisions. Takeover, engine policy, approval, result acceptance and manual reconciliation are examples of human-only work.

| Data | Where it is used | What the operator needs to know |
| --- | --- | --- |
| Profile website state | Private local browser directory | Authentication can expire independently of files; not every cookie/file is encrypted |
| Tokens/grants | Private local files and authenticated local requests | Generated configuration uses a token-file path; public state/diagnostics exclude the secret |
| Observations/extracts/images/evaluation | Returned to a connected agent | That agent may send content to its model provider. Local browser operation does not guarantee zero egress |
| Console/network history | Bounded diagnostic buffers and permitted reads | Console is opt-in; network omits headers/bodies and redacts URLs. Free-text secret detection is incomplete |
| Files/recordings/checkpoints/exports | Private staging, artifact and profile storage | Content remains sensitive; export/agent access is a separate transfer. Restoring files cannot guarantee login |
| External CDP | Admin-authorized external client | It can act outside mediated commands; mediated scope and outcome guarantees do not cover its work |

## Additional workspace tools

The current workspace includes shared proxies, groups, bulk actions, templates, Trash, cookies, portable archives, CSV import, the identity inspector, element picker, live events, retention settings and takeover display. See the [operator guide](guide.md) and local-only expansion tickets.

The [blueprint](BLUEPRINT.md#improve-the-recurring-journey) adds proposed activation/readiness/recovery improvements for the selected portal workflow. They need scoped implementation work and are distinct from current capabilities.

## Deferred features and qualification

The [backlog](BACKLOG.md#deferred-product-families) retains scheduling, cloud/teams/sync, embedded planning/RPA/synchronization, additional engines/platforms, extensions, mobile/media, commercial systems and external automatic challenge providers. [Support](SUPPORT.md) owns platform/engine evidence; [Release](RELEASE.md) owns distribution gates.

## Maintain coverage

Update this family map and its owning guide when behavior changes. Keep exact definitions in the command reference. The command/MCP tests and `npm run docs:check` catch missing names, links and script references; source and behavior review still establish prose accuracy. Use the maintained [agent/API guide](API.md), [user guide](guide.md) and [support matrix](SUPPORT.md) for current guidance. The October 23 detailed inventories (`coverage-agent-api.md`, `coverage-user-guide.md` and `coverage-runtime-release.md` under `.scratch/product-optimization-2026-10-23/`) are local-only historical audit records.
