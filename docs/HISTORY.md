# Research and review history

Use the [documentation index](index.md) for current instructions. These records explain how the project reached its current shape; their measurements and recommendations belong to the versions they examined.

| Record | Scope |
| --- | --- |
| [October 23 optimization summary](BLUEPRINT.md) and [verification record](documentation-validation.md#23-october-2026-feature-coverage-and-product-optimization) | Dated research into lower-supervision portal collection/comparison. Detailed research and consultation records under `.scratch/product-optimization-2026-10-23/` are local-only and are not included in a clean checkout. |
| [ADR 0005](adr/0005-agent-first-scope.md) and [expansion decisions](../.scratch/aperture-expansion/decisions.md) | October 10 agent-first, four-wave scope; supersedes the older demand-gated feature cut. |
| [October 3 feature roadmap](feature-roadmap-2026-10-03.md) | Historical feature/commercial hypotheses; current status is in [Features](FEATURES.md). |
| [ADR 0001](adr/0001-wails-go-runtime.md) | Accepted decision to move the controller and desktop to Go/Wails. |
| [Wails/Go migration review](wails-go-review.md) | Migration behavior, repairs and validation boundaries. |
| [Subsequent defect review](review-2026-10-03.md) | Post-migration fixes and their separately recorded integration status. |
| [Validation record](VALIDATION.md) | Dated Go evidence followed by earlier Electron/TypeScript evidence. |
| [Earlier review fixes](REVIEW_FIXES.md) | Original TypeScript command/privacy/provenance repairs, before the Go migration. |
| [Bun research](research/bun-vs-node-2026-10-03.md) | Controller/runtime feasibility against the then-current Electron application. |
| [TinyJS research](research/tinyjs-vs-electron-2026-10-03.md) | Alternative desktop-shell investigation before the Wails decision. |
| [Wails research](research/wails3-vs-electron-2026-10-03.md) | Investigation that preceded the accepted migration. |
| [Karpathy documentation assessment](../.scratch/fingerprint-browser-product/research/karpathy-project-documentation-assessment.md) | Explanation-format research and audit of the earlier `afd5dfa` documentation. |
| [Original implementation spec](../.scratch/aperture-v1/spec.md) | Forty-story first draft; later runtime decisions are in ADRs and migration records. |
| [Product decision map](../.scratch/fingerprint-browser-product/map.md) | Early research, selected market/workflows and resolved decision tickets. |

Retrieve historical source with Git when needed. For example, `git show afd5dfa:src/core/workspace.ts` reads the earlier coordinator, while `git show 657b8ef:internal/workspace/commands.go` reads the initial Go command path. A historical check passing does not validate later changes automatically.
