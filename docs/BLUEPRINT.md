# Commercial product blueprint

Updated: 2026-12-21. Product and evaluation direction; capability status is maintained in [Features](FEATURES.md).

## Product decision

Aperture serves developers whose existing agents need persistent browser profiles first, and multi-account operators second. The accepted scope is all four expansion waves (tracked in local-only planning records), in dependency order. [ADR 0005](adr/0005-agent-first-scope.md) supersedes the October 3 demand-gated feature cut and same-portal cohort requirement. Payment, repeat use, correctness and support cost still govern commercial claims.

The user confirmed the next optimization goal on October 23: complete recurring work with less setup and human supervision. The first workflow is collection, comparison and export from signed-in portals. The local-only competitive research and decision record (`research.md` and `decisions.md` under `.scratch/product-optimization-2026-10-23/`) contain the dated evidence and consultation status; those records are not included in a clean checkout.

The product hypothesis is that one local workspace reduces recurring setup, diagnosis, interruption and result-verification effort. Profiles, MCP, live view, handoff and replay have close substitutes. No comparative advantage, paying cohort or product-market fit is established.

## Current capabilities and delivery obligations

The [feature inventory](FEATURES.md) covers every current capability family, its owning guide and its qualification limits. The [command reference](reference/commands.md) owns exact command, action, CLI and MCP contracts. These replace the former draft-versus-expansion table, whose Quick/Persistent/Inspect modes and missing agent features no longer described current source.

| Work | Current position | Owning source |
| --- | --- | --- |
| Profiles, engines, input, collections, writes, checkpoints and resources | In source; evidence is engine- and candidate-specific | [Practice guide](guide.md), [support](SUPPORT.md) |
| Versioned Tasks and durable Runs with bindings, pagination, partial results, repeat, comparison and export | In source; original production acceptance is dated | [Tasks](tasks.md), local-only production spec |
| Correctness and identity routing | Approved wave 1; preserve exact probe and qualification limits | Local-only expansion tickets |
| Client setup, grants, observations/actions, diagnostics, external control and Attention | Wave 2 implementation in current tree; outstanding acceptance remains explicit | [Client setup](agents-setup.md), [support](SUPPORT.md) |
| Proxy lifecycle, groups, bulk actions, templates, Trash, transfers and site-observation panel | In source (wave 3); exact-candidate qualification remains explicit | [Practice guide](guide.md), [support](SUPPORT.md) |
| Element picker, server-sent events, retention and takeover display | In source (wave 4); visible-window and packaged qualification remain explicit | [Practice guide](guide.md), [support](SUPPORT.md) |

The engine choice remains host identity plus coherence fixes. Native profile state is separate while host-derived fingerprint characteristics may be shared. A persona engine requires a separate evidence-backed decision. Existing engines retain explicit capabilities and qualification. [ADR 0005](adr/0005-agent-first-scope.md).

## Improve the recurring journey

First use should end with a useful exported collection and a coverage statement. Recurring success requires a later Run against changed records, followed by a valid comparison. A connection handshake or successful page observation does not establish that journey.

1. Finish current-client and exact-candidate qualification. Provide a documented evaluation path on supported machines and keep external signing gates visibly blocked.
2. Guide Connection, Profile, source checks, first Run and export, then second Run and comparison. Put actionable failures beside the failing step.
3. Derive site readiness from dated Task/source evidence, including Profile/Task revision, proxy configuration and actual engine version. Current `source.ready` conditions can check visible account text; this is site-specific evidence. The proposed journey permits an observed marker or a recorded human acknowledgement that the expected account was not checked, counted separately. A reusable readiness view is proposed work.
4. Make Attention explain the obstacle, retained progress and next action. Re-observe after takeover. Preserve each pagination mode's actual restart/resume behavior and uncertain outcomes.
5. Expose result coverage, missing fields and comparison eligibility beside records and export. Only compatible complete Runs can report absence from the later captured scope. This is not proof of website deletion or immunity to ordering drift.
6. Improve authoring through existing agent Task save/preview and the element picker. Reviewable configuration changes are proposed work. Current admin-authorized `task.save` does not require human approval.
7. Complete approved fleet and resource improvements in dependency order. Measure observation cost and operator effort together with correctness.

These are optimization priorities, not a claim that the proposed guided journey or readiness view is implemented. Future changes require scoped tickets against accepted expansion contracts.

## Compare with the alternatives

BrowserOS neo and Browser Use are close alternatives for a local browser driven by an existing agent. AdsPower and GoLogin bring agents to persistent profiles. Browserbase with Stagehand and Skyvern compete on infrastructure or completed portal jobs. Playwright MCP and Chrome DevTools MCP provide a simpler existing-browser alternative. Primary sources and limits were recorded in the local-only October 23 research comparison (`.scratch/product-optimization-2026-10-23/research.md`); this paragraph summarizes that dated research.

Compare exported results using the same external agent where possible. Include a changed second Run, authentication expiry, wrong-account evidence, capped lists, reordered pagination and interrupted progress. Count failed attempts and setup/support work. Measure verified success and operator minutes per correct recurring result together. Report versions and engine differences; five repetitions are exploratory evidence.

The hypothesis weakens if a simpler alternative produces equally correct results with equal or less recurring effort, users still manually verify every record, or support consumes the value saved. A need for scheduled start, remote execution or a different engine is evidence for a later scope decision; it does not silently change current commitments.

## Price and commercial evidence

Keep $29/operator/month and a usable 14-day trial as hypotheses. Compare real choices around $19/$29/$39 when an authorized pricing experiment exists. Model use, proxies, hosting and bespoke site maintenance have separate costs. A flat software price does not include unlimited external usage. Stored results and exports should remain accessible during evaluation.

Earlier proposals of ten prospects, five operators, three payments and repeat use are management hypotheses, not observed demand. The former same-portal/output requirement was superseded by ADR 0005. Evaluate the identity-and-recovery journey across recurring jobs while keeping the selected collection/comparison workflow measurable.

The earlier support-cost example remains illustrative: at $60/hour, 30 minutes of support costs $30 before fees and development. A $29 offer needs much lower recurring support or a higher empirically accepted price. No revenue forecast, payment collection or outreach occurred in this documentation task.

## Distribution and deferred scope

The current tree is not a newly qualified release. The retained October 3 gate report records `productionReady: false`; it does not cover later expansion changes. Signing, notarization, Gatekeeper and exact-candidate clean-install evidence remain external requirements. Use [Release](RELEASE.md) and [Support](SUPPORT.md) for gate and platform scope.

Scheduling, a general embedded planner, visual RPA, a synchronizer, teams/cloud sync, mobile/cloud phones, a proxy shop, extension management and additional desktop qualification remain deferred. External automatic CAPTCHA providers remain backlog-only; the built-in local capability-based challenge solver is current behavior. [Backlog](BACKLOG.md) preserves these distinctions and the wider research inventory.
