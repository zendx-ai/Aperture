# Aperture: features to add after the working draft

Research date: **2026-10-03, Asia/Singapore**. Status: research, three-round Claude discussion and independent Standards/Spec reviews complete. These are proposed additions and release requirements, not shipped capabilities or a claim of product–market fit.

Historical scope notice, 2026-10-23: [ADR 0005](adr/0005-agent-first-scope.md) supersedes this document's demand-gated feature cut and same-portal cohort rule. All four [expansion waves](../.scratch/aperture-expansion/spec.md) are approved. Use [Features](FEATURES.md), [Blueprint](BLUEPRINT.md) and [Backlog](BACKLOG.md) for current capability status and direction. The research, proposed thresholds and consultation below retain their original October 3 context.

## Product recommendation

Keep Aperture's browser workspace and developer interfaces. Add a **Tasks** entrance that turns a repeated piece of browser work into an inspectable result: choose the profile and recipe, set the output and limits, run, handle interruptions, review the evidence, and repeat the job with a useful comparison.

The recommended first paid experiment is a **small technical or operator team repeating an authenticated retrieval/comparison/export job in a portal it already uses**. Prefer one useful job involving the customer's own business data when discovery finds it; neither account ownership nor this preference guarantees platform permission, easier access or demand. This is an unvalidated candidate with a clearer output than a general personal assistant. Professional third-party research is a second candidate. REDnote has more technical reports than BOSS or Taobao, which also exposes maintenance work; none is a certified launch connector. Compliance evidence and broad personal exports remain alternate jobs to test, not simultaneous launch markets.

The proposed advantage is fewer human repair/review minutes at equal or better output correctness. Profiles, local execution, MCP, natural input, live view, recipes, schedules and chat each already have competitors. A feature list alone will not create a defensible business.

## Research and evidence

- [Direct competitors](../.scratch/fingerprint-browser-product/research/feature-expansion-2026-10-03/direct-competitors.md): 12 products, commercial units, operational contracts, dated primary links and unresolved entitlements.
- [Agent infrastructure and economics](../.scratch/fingerprint-browser-product/research/feature-expansion-2026-10-03/agent-market.md): five infrastructure providers, Muse, Manus and OpenClaw; deployment, permission, state and cost distinctions.
- [Community ledger](../.scratch/fingerprint-browser-product/research/feature-expansion-2026-10-03/community-evidence.md): 29 observations with dates, issue/fix status, confidence, counterevidence and payment-evidence limits. E01–E29 below refer to this ledger, not 29 verified buyers.
- [Current baseline and technical gates](../.scratch/fingerprint-browser-product/research/feature-expansion-2026-10-03/baseline-and-technical-gates.md): source snapshot, current implementation boundaries, state coverage, engine rights and verified-agent compatibility.
- [Claude discussion and provenance](../.scratch/fingerprint-browser-product/research/feature-expansion-2026-10-03/claude-discussion.md): three completed replies from the same verified Opus 5.5 session at xhigh effort, disagreements, corrections and retained decisions. Its opinions are separate from the source evidence.

The supplied competitive report was read in full and used as a source of hypotheses to verify. Public documentation establishes what vendors document; community accounts establish reported experiences; neither establishes comparative runtime quality. This pass did not purchase services, benchmark competitors, contact customers, or operate external accounts.

The [research index](../.scratch/fingerprint-browser-product/research/feature-expansion-2026-10-03/README.md) records coverage, model provenance, review corrections and validation. Independent review found one material conflict with the older launch order; the backlog, blueprint and research-slice labels were reconciled to this roadmap before both reviews completed without remaining material findings.

## What changes after this research

1. **Agent chat and schedules are already occupied.** AdsPower's September 23/30 releases add parallel agent work, RPA generation, schedules and history. Its guide distinguishes manual continuation after credit top-up from automatic resume. Aperture needs to demonstrate what survives interruption and whether the last action committed. [Release notes](https://www.adspower.com/release), [agent guide](https://help.adspower.net/docs/AI-Agent-gong-neng-shi-yong-zhi-nan).
2. **Exact data transfer deserves a first-release requirement.** Browser Use #5936 reports model corruption of long IDs and form values. Pass immutable data/artifact references to controlled input operations and verify the destination value. Do not spend model tokens reproducing strings that must remain exact. [Original report](https://github.com/browser-use/browser-use/issues/5936).
3. **Human waiting is a separate lifecycle.** Browser Use #4798 reports execution timeouts while waiting for a person, with a later vendor-portal account asking for meaningful handback context. Attention needs its own deadline and a record of what the person changed. [Original report and discussion](https://github.com/browser-use/browser-use/issues/4798).
4. **Persistence and privacy labels conceal important boundaries.** The infrastructure report records finite profile size/retention, close-to-save boundaries, pause behavior, and agent products outside broader privacy claims. Show the exact state and execution contract before a customer relies on it.
5. **Cheap/free alternatives are credible.** Community E22/E29 describe working existing automation and satisfactory free APIs. Compare against the user's competent current method; adding an AI conversation is not automatically an improvement.
6. **Commercial signals remain weak.** E04/E26/E27 contain claimed category spending or stated willingness. No respondent paid Aperture, and no customer cohort demonstrates repeat use. These reports help select interviews; they do not establish PMF.

## Existing foundations: deepen, do not rebuild

Profiles, disposable sessions, proxy settings, actual engine disclosure, control leases, human takeover, visible-page Collections, source-backed exports, declared-write Proposals/Receipts, uncertain outcomes, stopped-profile checkpoints, PNG/WebM and local HTTP/CLI/MCP already exist in the draft. Their local evidence is in [Validation](VALIDATION.md); external-site and commercial guarantees remain separate.

Controller-scoped input pacing and website rules are [in progress](../.scratch/aperture-input-policy/spec.md). Their `pacing.source: "task"` is a temporary control override; the wire `inputMode` values are `rules`, `instant` and `natural`. It is not an implemented Task object or scheduler. Finish that effort without duplicating it in this roadmap.

## First customer pilot and first paid scope

The smallest useful pilot is: **one named research job → one supported recipe → one selected profile → reviewed, source-backed output → human recovery when needed → Repeat and compare**. Begin with read/collect work. Exercise uncertain writes on the owned practice fixture; broaden consequential operations only when the supported workflow has a specific permission and confirmation contract.

Use the existing external-agent interface or a deterministic recipe first. The Tasks UI can be a clear form with editable instructions; it does not need a general-purpose chat model. Add one embedded model provider if qualified pilot users demonstrate that external-agent setup prevents adoption.

Treat each row as a vertical user outcome. “Extend” means an existing foundation needs stronger behavior. “New” means the user-facing layer is not present in the audited draft. Maintenance descriptions are engineering judgments, not delivery estimates.

| ID | Addition / deepening | User outcome and minimum acceptance | Baseline and dependency | Evidence / maintenance |
| --- | --- | --- | --- | --- |
| F01 | **Durable Task and Run records** | A restarted agent/app retains the goal, profile, inputs, confirmed progress, partial artifacts and unresolved outcome. Cancellation cannot be undone by a late callback. | New; reuse Operations/Receipts and leases. Define the task's expected output before running. | E05, E14, E16; core lifecycle maintenance. |
| F02 | **Simple Tasks interface** | Choose a supported job, profile, output and limits; see progress, attention and results without assembling MCP calls. Display execution location and actual engine. | New presentation over F01; retain Browser and developer interfaces. No broad planner required. | E08, E11, E21, E27; moderate UX work. |
| F03 | **One maintained, versioned research recipe** | Complete the customer's real recurring job on agreed sources, with input schema, preconditions, steps, outcome checks and declared limits. | New; choose with pilot users. A public demo does not establish platform support. | E05–E11, E19; continuing site maintenance is substantial. |
| F04 | **Traversal and collection quality** | Capture bounded pagination/nested records, stable IDs, field provenance and missing values; report unique counts, last cursor and why collection stopped. | Extend Collections; F03 supplies site-specific meaning. Never infer completeness from a page's advertised total alone. | E05, E06, E11, E13; adapter-specific maintenance. |
| F05 | **Lossless data and artifact bindings** | Long IDs, Unicode, structured text and file references reach their target unchanged or stop with a mismatch before submission. Preserve the source value outside model rewriting. | New binding path over existing input/upload; read-back where the control permits it. Secret references have separate semantics. | E15; narrow and testable, moderate work. |
| F06 | **Useful result packets and changes** | Review/export a cited dataset or brief with timestamps, query/filter scope, missing fields and additions/changes since the previous accepted run. | Extend Collections/Artifacts; F04. A generated summary must point to captured evidence. | E05–E08, E19, E27; schema/version upkeep. |
| F07 | **Actionable human-attention inbox** | A person sees the blocked task, reason, required action and deadline; takes over the same session; leaves a resume note; the agent re-observes. | Extend attention/takeover; F01. Separate active time, human-wait time and overall authorization expiry. | E07, E09, E11, E14; lifecycle integration. |
| F08 | **Execution timeline and diagnostic package** | See the last successful stage, observed failure evidence and safe next action; export a reviewed/redacted package that helps support resolve an actual incident. | Extend operation/activity records. Distinguish observed facts from likely causes. | E18, E23, E26, E28; continuous support ownership. |
| F09 | **Resource and cost guardrails** | Limits stop new mediated work without losing results; history retains measured, estimated and unknown model/browser/proxy usage, including failures. | Extend resource limits; F01. External agents' total model spend cannot be controlled merely by a browser lease. In-flight/provider charges may exceed estimates. | E16, E17, E20, E27; provider accounting upkeep. |
| F10 | **Authentication, network and engine health** | Show effective running configuration, proxy route/check, target login readiness or unknown, version and mismatch evidence; request reauthentication without destroying useful state. | Extend Profile/Session diagnostics; target checks belong to F03. No generic “safe account” score. | E07, E09, E26, E28; moderate integration and site checks. |
| F11 | **Task authority and credential boundaries** | Limit a run to permitted profiles, destinations, data and actions; revoke during execution; injected webpage instructions cannot widen authority or export unrelated secrets. | Extend local authentication with scoped grants, OS vault integration and controlled secret use. Raw CDP remains outside mediated guarantees unless separately constrained. | E23 and infrastructure credential contracts; security-critical maintenance. |
| F12 | **Saved Repeat and bounded queue** | Repeat the same accepted job without reconstructing its context; queue work with per-profile exclusion, concurrency limits and explicit cancellation. | New; F01/F03/F09. Start with on-demand Repeat before unattended scheduling. | E01, E19–E22; moderate lifecycle work. |
| F13 | **Recoverable backup, restore and migration** | A coverage manifest states what survives; restore into a new profile, validate selected task readiness, keep originals and explain unsupported state. | Extend checkpoints; include state-by-state crash/restart/update tests. Server-expired or device-bound authentication may need a person. | E02–E04, E11, E26; substantial compatibility work. |
| F14 | **Qualified engines and commercial distribution** | Pin the profile to a tested engine; preview upgrades, checkpoint first, detect incompatibility and preserve recovery. Install signed builds for the actual pilot platforms. | Extend current setup; resolve exact binary rights, sandboxing and security-update ownership before selling an engine capability. | Direct-competitor lifecycle evidence and current engine notice; ongoing release cost. |

**Pilot cut:** implement F01–F08 as a narrow end-to-end path, with only the bounds, permissions and recovery needed to run it safely, plus the on-demand Repeat subset of F12. F09–F14 describe the commercial quality bar, much of which deepens existing work. Do not implement a universal workflow framework, complete support platform or every persistence format before the first observed customer job. A first paid release needs the applicable release gates below, even if its feature menu is small.

## Expansion after repeated customer use

| ID | Addition | Small useful scope and acceptance | Dependency / decision gate |
| --- | --- | --- | --- |
| F15 | **Browser download and document workspace** | Track download completion, filenames, origin, hashes and task ownership; extract PDFs/documents with page references and truthful OCR limits. | Prioritize sooner only if the selected job requires downloads. User-space file access stays scoped. E19, E21, E27. |
| F16 | **Integration doctor and reference clients** | A new user completes a read-only job from supported external agents; diagnose connection, authentication, tool discovery, schema and execution failures separately. | Extend existing MCP/CLI/API; versioned examples/SDK contracts rather than supporting every framework at once. E01, E26, E28. |
| F17 | **Optional in-app model connection** | One provider executes the same bounded job and authority contract; show actual serving model, usage and data destination. | Promote only when paid pilots reject external-agent setup. Compare accepted-result cost against the same external agent. |
| F18 | **Local background service and schedules** | A supported local service runs when the UI closes; handle timezone/DST, sleep/offline, missed runs, overlap, quotas and expired authorization explicitly. | F01/F07/F09/F12 must already recover correctly. A sleeping/off computer cannot execute locally. |
| F19 | **Editable task preferences** | Remember chosen filters, output format and destinations with provenance, review and deletion; avoid rebuilding setup each time. | F02/F03; start with user-supplied settings, not an unbounded personal-memory system. |
| F20 | **Profile organization and batch management** | Templates, folders/saved views, persistent column widths, bulk edit/import/start/stop with preview and per-item outcomes. | Validate with operators managing enough profiles to have this pain. Existing tags/search/clone are not new. E24/E25. |
| F21 | **Import/export compatibility assistant** | Preview supported cookie/profile/bookmark inputs, data loss, credentials and engine differences; retain the source and validate a new profile. | F13; proprietary one-use/vendor-encrypted exports cannot be assumed readable. Do not promise universal migration. |
| F22 | **Extensions and bookmark management** | Preserve supported bookmark hierarchy and extensions; show permissions, version/origin and isolation; make import loss visible. | Separate extension supply-chain review and state compatibility. E24; demand before broad stores. |
| F23 | **Richer page and input support** | Frames, shadow DOM, accessibility references, dialogs, uploads and keyboard/IME cases have stable targets and explicit unsupported cases. | Extend observation/input; add against real task failures and engine-specific tests. Avoid silent fallbacks to the wrong target. |
| F24 | **Selective AI and reusable execution steps** | Use deterministic calls for known data/steps; invoke a model for ambiguity; propose repairs with visible diffs and tests before adopting changed recipes. | F03/F05; no silent self-modification of an approved consequential step. E19, Stagehand counterevidence. |
| F25 | **Measured performance and resource policies** | Keep large libraries responsive with paged reads/streamed exports; disclose browser capture/loading policy, bound concurrency and measure warm-start/idle-session tradeoffs. | Preserve engine/identity selection. Website pacing is already in progress; image blocking/warm pools must pass functional comparisons. E12/E25 and the local State benchmark. |
| F26 | **Agent Cast integration** | Optional action-aligned annotations, chapter markers and local replay; declared capture coverage, pause/redaction and export before any sharing. | Extend existing WebM/PNG; measure overhead. E18 shows why DOM replay alone can miss canvas content. |
| F27 | **Output integrations and notifications** | Export a verified result to a chosen file/sheet/webhook and send a scoped attention/result notice. Record delivery state and avoid duplicate delivery. | F01/F06/F11; each external write needs appropriate authorization. Start with the actual customer's destination. |
| F28 | **API and verified-agent execution routes** | A recipe uses a supported API/connector or verified-agent path where available, with the same task evidence and permission contract. | Capability-specific integration; registration/signatures do not guarantee a destination permits the task. Keep browser execution available for the remaining steps. |
| F29 | **Second and third maintained workflows** | Add a job only with repeat-use/payment evidence and an owner for UI/auth changes, output validation and regression tests. | Candidate research, report retrieval, personal exports, reviewed posting or job shortlists compete for priority. No blanket all-platform support. |
| F30 | **Transparent licensing and evaluation** | Useful API/MCP trial, clear capacity/usage boundaries, cancellation/renewal terms, offline grace and continued access to locally stored results/exports. | Validate an actual offer; separate software price from model/proxy/hosting costs and OEM rights. Do not lock customer data behind an expired subscription. |

## Demand-gated scale and backlog

| ID | Candidate | When it is justified / important boundary |
| --- | --- | --- |
| F31 | Customer-managed remote runner | Buyers need work while their laptop is offline. Add enrollment, scoped authority, actual execution location, state-transfer consent and reconnect semantics before managed hosting. |
| F32 | Managed cloud execution | Enough customers pay for hosting/support/security availability. Meter real browser/network/model costs and define retention and task-resume guarantees. |
| F33 | Team roles, shared recipes and audit | Multiple named operators need assignment, approvals and reviewer access. Enforce permissions on the backend; a read-only-looking live view is not access control. |
| F34 | Encrypted profile synchronization | Buyers need the same supported profile on multiple machines. Preserve exclusive ownership, explicit freshness/conflicts, recovery copies and portability limits. |
| F35 | Additional engine/OS compatibility | Qualify actual browser engines and supported machines against paid workflows, including updates and migration. A Chromium persona is not Firefox/WebKit or a physical device. |
| F36 | Advanced network routing | Per-profile DNS/VPN/IPv6/proxy-provider policies when a paid use case needs them; show effective route and retain fail-closed behavior. Avoid unexplained mid-session identity changes. |
| F37 | Visual workflow editor | Operators repeatedly edit recipes and cannot use the simpler task form. Version outputs and preconditions; reuse the existing run/receipt engine. |
| F38 | Multiwindow synchronization | A demonstrated operator job justifies mirroring inputs. Add a dry run, destination visibility, scope limits and per-window outcomes before consequential use. |
| F39 | Curated recipe/plugin marketplace | There are useful maintained third-party recipes and a review/update/permission model. Untrusted plugin code is a separate execution boundary. |
| F40 | Mobile browser/touch and real devices | Validate the actual need separately for viewport/touch emulation, real WebKit/Android, and cloud phones. A cloud-phone fleet has distinct cost, privacy and operational work. |
| F41 | Enterprise controls | Paying buyers need SSO, audit export, retention controls, on-prem deployment or data residency. Do not claim certification from implementing a checkbox. |
| F42 | Broader personal assistance | Email/calendar connectors, voice, wider memory, bookings/purchases or OS/phone actions only after a repeated paid job requires them and the corresponding authority boundary is ready. |
| F43 | Automatic challenge-provider adapters | **Backlog-only.** Keep manual handoff today. Future adapters need supported capabilities, private credentials, cost/time/cancel limits and destination-level result verification. |
| F44 | Owned browser fork / deeper identity engine | A measured engine limitation blocks valuable paid workflows, licensing alternatives fail, and ongoing upstream security/compatibility maintenance is supportable. Coherence and real-task acceptance must be tested; patch count is not quality. |

## Commercial release gates

These gates apply to the selected supported scope. They are not a demand to build every backlog row.

1. **Rights and engine qualification:** exact binary redistribution/OEM terms, third-party notices, sandbox/extension/update controls, known preset limitations and supported versions. Current Aperture uses an experimental adryfish worker; CloakBrowser procurement is a separate possible decision.
2. **Trust and data:** private storage/OS credential boundaries, scoped grants and revocation, protected local interface, clear local/model/cloud/telemetry data routing, redacted diagnostics and user-controlled retention/export.
3. **Reliable delivery:** signed/notarized installers for the actual target customers, first-run setup, crash/upgrade recovery, compatibility history, support ownership and retained data after license changes.
4. **Job acceptance:** owner-authorized accounts, known collection bounds, correct source/field/output checks, failure injection, and a matched comparison with the user's competent existing method. No universal detection or permanent account-safety claims.

## Pricing and PMF experiment

Keep the earlier **$29/operator/month** as one local-software offer to test, not a validated price. Include useful API/MCP evaluation and a modest active-capacity allowance. Avoid using dormant profile count as a substitute for value. BYO model/proxy costs must be explicit. Higher support or remote operation needs a separate offer whose contribution covers its cost; no unlimited model/browser/network promise follows from a flat subscription.

Measure **cost per accepted result** including failed attempts, model/browser/network use, verification and support. The tariff examples in the infrastructure note are arithmetic under assumptions, not equally successful workloads. Lower browser-hour price does not establish lower completed-job cost.

A practical first test follows the existing blueprint: ten qualified prospects in one recurring job, six observed problems, five operators from at least three independent prospective customers, three independent customer payments, and four of five operators returning without founder prompting across at least two natural repeat cycles. The five operators must use the **same portal and output type**, with legitimate parameter differences, so the experiment validates one repeatable job. Propose a four-to-six-week recruitment window; failure to find that cohort is evidence to reconsider the recipe-first segment. Inspect the last real job and agree the paid offer before custom recipe work. These are management gates, not statistical PMF proof.

Track accepted outputs, first-pass and repaired correctness, missing/duplicate records, human setup/review/repair time, reauthentication, founder support and total cost. Establish each customer's competent current-method baseline **before** assisted pilot execution. A proposed continuation threshold is at least 30% median net human-time reduction at the agreed correctness bar. Publish the small sample and rejected jobs; separate founder-performed work from user effort saved.

Set a proposed ceiling of **four founder-hours/week of ongoing repair for the one recipe after its first four pilot weeks**, separately recording initial onboarding, and require support/repair hours per accepted run to fall across repeat cycles. This is a stop-and-reassess threshold, not a viable long-term cost allowance at $29. Before broad self-serve sales, the earlier blueprint's roughly ten support minutes/operator/month target, or a higher empirically accepted price, must support contribution after fees, engine rights and included usage. Check second-month payment/retention after the initial cycles. If free tools perform equally well, users will not repeat/pay, or support consumes the subscription, narrow or change the job before adding broader autonomy.

## Recommended implementation order

1. Finish and qualify the existing draft and input-policy work for the pilot's machine/engine; resolve applicable release blockers.
2. Observe the actual recurring job; choose one recipe, input/output contract and competent baseline.
3. Build one vertical path through F01–F08 with the necessary F09–F14 bounds. Keep Repeat manual and an external agent usable.
4. Run paid pilots, fix measured failure/support costs, then decide whether embedded model setup or scheduling is the next bottleneck.
5. Expand only from repeated demand. Maintain the larger list as a backlog, not a promise to implement every competitor feature before selling.

No new feature in this document was implemented by the research task. The existing first-draft acceptance and the proposed additions remain separate.
