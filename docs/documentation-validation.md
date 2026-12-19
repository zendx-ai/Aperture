# Documentation verification

## 23 October 2026: current-source documentation audit

This dated entry records the original audit results. Its local-only ticket, snapshots and reviews are not included in a clean checkout; the reported checks do not qualify later source changes.

Status: corrections and scoped checks complete; independent Standards and Spec reviews passed.

The audit ticket (local-only `.scratch/aperture-documentation/issues/05-current-source-audit.md`) covers the user's request to check and fix the project's documentation. It audits the current instructions and preserves historical research, screenshots and qualification records within their original scope.

The source snapshot (local-only `.scratch/aperture-documentation/audit-2026-10-23/source-snapshot.json`) pins base `234ae8ae65785e1a76c24febdf62a417f26f7b3b` and 392 source/manifest files, including pre-existing expansion work. Its aggregate SHA-256 is `7a7226c0469de56d5960ad6be9e6364d94bb455d62ff58530079b23fe73ca84a`. All application source hashes match the earlier same-day snapshot below; this audit changes only the documentation checker among those source paths. Baseline hashes (local-only `.scratch/aperture-documentation/audit-2026-10-23/documentation-baseline.json`) and private copies preserve the task's edit boundary.

Confirmed corrections:

- Installation and release prerequisites now name the locked Node.js range, npm version, UI browser, Python and required recording dependency.
- The CLI skill chooses an engine-supported display mode. Verification and binding references include the supported locator forms; screenshots name their run authority.
- The Tasks guide uses the actual tab labels. Support no longer claims an acknowledgment gate for selecting the experimental worker.
- Agent instructions point to current expansion work. The production spec distinguishes completed internal candidate gates from remaining external distribution checks.
- The external-client guide distinguishes attached profile browsers from its separate UI browser. API, support and [validation](VALIDATION.md#retained-expansion-qualification) now expose retained failed qualification batches instead of calling those tests unexecuted.
- The documentation checker includes the engine, Docker and external-client guides.

Validation:

- Before the checker change, an isolated engine guide with a missing link incorrectly passed. After the change, 11 public-command fixture cases passed: two valid trees and nine failures for missing targets, missing fragments and unknown npm scripts across the three added roots.
- `npm run docs:check` passed on 61 maintained files after review bookkeeping. The targeted Go command/action/MCP coverage tests, `node --check scripts/check-docs.mjs` and scoped `git diff --check` passed. Final rehashing found no changes in the 392 source-snapshot entries.
- `npm run docs:test` passed with Chromium 153.0.8010.12. It covered the three scenarios, verification without replay, reset, keyboard/focus, 1280px and 390px widths, reduced motion, and no external requests or browser errors. Both generated screenshots were visually inspected.
- The changed prerequisites and Verification table were rendered with Marked and inspected at 1280px and 390px. All seven field rows rendered in two columns. This was a local Markdown preview, not a claim about every repository viewer.
- Independent `gpt-6.1-sol` Standards (local-only `.scratch/aperture-documentation/audit-2026-10-23/standards-review.md`) and Spec (local-only `.scratch/aperture-documentation/audit-2026-10-23/spec-review.md`) reviews passed on the pinned task diff. Both rechecked the final two-line correction to locator byte limits. Later edits record completion and review provenance.

Three `gpt-6.1-sol` audit agents independently checked user guides, agent/API contracts and runtime/release guidance. The primary agent verified findings and retained qualification logs. This task does not rerun application integration, external clients, signing or release gates, and it does not refresh external research. Those limits remain explicit in [Support](SUPPORT.md).

## 23 October 2026: feature coverage and product optimization

This dated entry records the original research and documentation work. Its detailed evidence and review artifacts remain local-only; they are not shipped with the repository.

Status: documentation checks passed; independent Standards and Spec reviews passed.

The user requested competitor research, agreement with Opus 5.5 and documentation covering all features. The agreement (local-only `.scratch/product-optimization-2026-10-23/decisions.md`) records three completed consultations and the corrections accepted in the final round. Opus evaluated supplied evidence with tools disabled; it did not independently inspect code or run the product.

The source snapshot (local-only `.scratch/product-optimization-2026-10-23/source-snapshot.json`) pins base `234ae8ae65785e1a76c24febdf62a417f26f7b3b`, 392 source/manifest files and aggregate SHA-256 `5efa538b3034c66e16f820017af4bb5af6f37d615d26afe918e2100ff121447a`. The tree includes pre-existing uncommitted expansion work. Document baseline hashes (local-only `.scratch/product-optimization-2026-10-23/documentation-baseline.json`) and locally retained copies distinguish this task's edits from earlier changes. The baseline includes this task's earlier Website account addition, reviewed separately in the full CONTEXT delta.

Completed checks:

- `npm run docs:check` passed on 52 maintained files, checking local links/fragments and npm script references. Review bookkeeping receives a final rerun.
- `go test ./internal/domain ./internal/agent -run '^(TestEveryCommandAndActionIsDocumented|TestMCPToolsHaveCommandReferenceRows)$' -count=1` passed. It covers the 63 command, 18 action and 27 MCP-tool reference rows from the inspected registries.
- Source audits enumerated all nine UI views, CLI conveniences and HTTP-only routes. These semantic inventories are retained for user guides (local-only `.scratch/product-optimization-2026-10-23/coverage-user-guide.md`), agent/API (local-only `.scratch/product-optimization-2026-10-23/coverage-agent-api.md`) and runtime/release (local-only `.scratch/product-optimization-2026-10-23/coverage-runtime-release.md`). Registry-name tests alone do not prove prose accuracy.
- Mermaid CLI 12.0.0 rendered the architecture diagram and four control/recovery diagrams with Chrome 155.0.8059.81. Visual inspection caught stray nodes caused by semicolons in state-transition labels. The two labels were corrected, all four control diagrams rerendered, and the corrected images inspected.
- Fresh independent `gpt-6.1-sol` Standards (local-only `.scratch/product-optimization-2026-10-23/standards-review.md`) and Spec (local-only `.scratch/product-optimization-2026-10-23/spec-review.md`) reviews passed without material findings against the pinned 30-file task delta. Final changes after review are validation/provenance bookkeeping.
- `git diff --check` passed for the maintained documentation. Rehashing all 392 source snapshot entries found no changes after the targeted tests.

The [feature inventory](FEATURES.md) maps capability families to their owning guides and separates In source, Planned and Deferred from dated qualification. The blueprint/backlog now follow ADR 0005; the October 3 roadmap is marked historical. Source fields, authority, client recovery, evaluation, files, Attention and external-control guidance were reconciled against the current implementation.

This was a documentation/source review with targeted reference tests and diagram rendering. Application integration, competitor behavior, client applications, current packaged notices and release qualification were not rerun. Historical screenshots retain their original [capture provenance](assets/README.md). No live platform or comparative reliability claim follows from these checks.

## 3 October 2026: original documentation verification

Status: verified; Standards and Spec reviews passed.

The [documentation spec](../.scratch/aperture-documentation/spec.md) defines this change. Work began at `b943333` with existing uncommitted Go defect fixes and updated documentation. A private pre-edit snapshot pins this task's review scope. Those existing changes are not introduced by this documentation effort.

## Checks completed

- `npm run build`, `npm run typecheck`, `npm run check` and `npm test` passed during this task. The Go browser package ran for about 96 seconds with real native Chromium. Desktop test linking emitted the existing macOS deployment-target warnings; tests completed successfully.
- `npm run test:e2e` passed all five existing UI journeys, including collection provenance/export, restore and uncertain verification through a replacement session.
- `npm run docs:test` passed the public interactive controls with Chromium 153.0.8010.12: three scenarios, uncertainty without evidence, successful read-back, unchanged dispatch count, reset, keyboard/focus, 1280px and 390px widths, reduced motion and no external requests or browser errors.
- The command reference covers all 26 Commands and 14 BrowserAction variants. Eight targeted Go regression tests passed. A separate isolated CLI/HTTP run passed 16 checks with Chrome 154.0.8037.95: actual selectors, Unicode draft, five partial records, review, takeover, approval without replay, human-only resume, revoked grants, reacquisition, stop, restore and invalid fields.
- The operator guide was exercised through the real interface against a separate synthetic workspace. It created a profile, collected five records, exported JSON, transferred control, prepared and dispatched a reviewed note, inspected the saved-receipts page and confirmed the original proposal without another publication. Four inspected stills are retained with [provenance](assets/README.md).
- The first transient-confirmation attempt lost its target page and correctly remained uncertain. The guide uses a durable receipt URL/title condition and explains why temporary page text may not be recoverable after page loss. No cause for that page closure is asserted.
- The architecture overview and three lifecycle diagrams rendered with Mermaid CLI 12.0.0 and installed Chrome. Visual review found semicolons that produced extra nodes in two state diagrams despite successful parsing; the labels were corrected and the diagrams rendered and inspected again.

The initial documentation-check invocation failed because the command did not yet exist. After implementation, it correctly reported missing guide/assets during construction. It then caught a concurrently added `session.pacing` command that was missing from the reference. The reference was updated against the new policy, and the checker was extended to cover MCP tools as well.

- Final construction check passed across 39 documents, with 27 Commands, 14 BrowserAction variants and 13 MCP tools covered. Later review edits are checked again before completion.
- A valid temporary documentation tree passed. Five negative cases each exited nonzero with the expected diagnostic: a missing local target, missing fragment, unknown npm script, omitted Command and omitted MCP tool.
- The restored profile started successfully; a fresh Observation contained the practice site's remembered-session message. Both test sessions were stopped and the isolated service was shut down.
- The new pacing policy is documented separately from the earlier 26-command reference run: grant overrides, website-rule precedence, retained profile choices, the fresh Fast default and the new MCP tool. Its focused follow-up verification is recorded with ticket 02.

## Standards review

Independent review completed with **0 hard violations and 0 actionable maintainability findings**. The reviewer checked Ask Matt conformance, source ownership, privacy, scripts and all four published images, and independently reran the documentation checker. Completion bookkeeping was updated after the review.

## Spec review

Independent review completed with **0 actionable findings** against the spec and four tickets. The reviewer checked current command/MCP definitions and proposal dispatch/reconciliation, and independently reran both documentation commands. The explorer's source fingerprint was refreshed after checking the concurrent pacing change.

App integration evidence for other changes remains in [VALIDATION.md](VALIDATION.md). Application source continued changing outside this task while documentation was written. The runs above describe the working tree at execution time; they do not certify later unrelated changes. This task did not repeat Docker, FFmpeg or packaged Wails validation, and makes no new external-platform or distribution claim.
