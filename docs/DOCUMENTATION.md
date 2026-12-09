# Maintain useful documentation

The [documentation index](index.md) is the reader entrance. Keep explanations in the repository beside the code they describe. Use richer formats when they make behavior easier to understand.

## Find the owner

| Information | Owning source |
| --- | --- |
| Domain meaning | [CONTEXT](../CONTEXT.md) |
| Feature coverage and availability | [Features](FEATURES.md), with qualification linked to [Support](SUPPORT.md) |
| Install and launch | [README](../README.md) |
| Operator steps and screenshots | [Practice guide](guide.md) |
| API usage and exact command fields | [API](API.md) and [command reference](reference/commands.md), checked against the Go domain/workspace |
| Runtime responsibilities and decisions | [Architecture](ARCHITECTURE.md) and [ADRs](adr/) |
| Failure handling | [Troubleshooting](TROUBLESHOOTING.md) |
| Declared scope and future work | [Blueprint](BLUEPRINT.md), [backlog](BACKLOG.md) and effort specs |
| Evidence | [Support matrix](SUPPORT.md) points to dated validation/review records |
| How to change the project | [Contributor workflow](CONTRIBUTING.md) and [agent guidance](agents/issue-tracker.md) |

Link the owner from related material. Update current instructions when behavior changes. Preserve historical claims with their original scope; mark superseded research clearly. Use a revision lookup such as `git show afd5dfa:src/core/workspace.ts` when explaining removed historical code.

Keep availability and qualification separate. Current source, approved planned work and deferred work are different states. A source review does not establish real-client or release acceptance. Record the base revision and a source-content snapshot when documentation describes an uncommitted tree. Keep exact command/field definitions in the reference and capability-level navigation in Features.

## Write for understanding

Use the glossary's words consistently. Prefer short, active sentences. Put one action in each procedural step. State its expected result and the next action when the result differs. Explain a restriction beside the action it affects. Keep exact field names, commands, numeric limits and engine names intact.

Use tables for parallel facts and diagrams for state, ownership or sequence. Interactive views must distinguish illustrative scenario facts from evidence the real controller can observe. Keep an equivalent text explanation. Narration is optional; it must have a transcript and a visible stop control.

This follows the clear-writing and richer-explanation approach in the [Karpathy assessment](../.scratch/fingerprint-browser-product/research/karpathy-project-documentation-assessment.md). The style is inspired by Simplified Technical English; formal STE conformity is not a project requirement.

## Preview and check

```sh
npm run docs:check
npm run docs:test
```

`docs:check` checks local Markdown/HTML links, fragments and referenced npm scripts in the root guides, `docs/`, `engine/`, `docker/`, `tests/external/` and the documentation effort under `.scratch/aperture-documentation/`. Go tests in `internal/domain` and `internal/agent` enforce command/action and MCP tool reference coverage:

```sh
go test ./internal/domain ./internal/agent -run '^(TestEveryCommandAndActionIsDocumented|TestMCPToolsHaveCommandReferenceRows)$' -count=1
```

These checks do not validate external website availability, prose truth or engine behavior. `docs:test` checks the interactive explorer through a real browser; see its output for the browser used.

Open [write-outcomes.html](explainers/write-outcomes.html) directly in a browser. To preview the documentation over loopback, run this from the repository root and open `http://127.0.0.1:4330/explainers/write-outcomes.html`:

```sh
python3 -m http.server 4330 --bind 127.0.0.1 --directory docs
```

The server exposes only the documentation directory. Stop it with Ctrl+C after use. Read Markdown and source links outside that directory in the repository viewer.

## Capture an illustration

1. Build the current UI and start a separate local service with a new directory under `.data/` and an unused port. Keep the ordinary workspace separate.
2. Follow the [practice guide](guide.md) using synthetic records and notes. Capture the UI controls and expected result together.
3. Inspect the image for credentials, unrelated page content, personal paths and accidental overlays. Connection secrets and real account data never belong in documentation images.
4. Save only deliberate, sanitized still images under `docs/assets/`. Keep raw browser state, downloads, recordings and temporary captures in private ignored storage.
5. Record the source revision/worktree scope, date, engine and viewport in [asset provenance](assets/README.md). Add useful alternative text beside each image in the guide.

## Review a documentation change

Check every changed behavioral claim against its owning source and tests. Run the checks above, inspect rendered visuals at desktop and narrow widths, and exercise each interaction. Confirm keyboard access and reduced motion. Record actual outcomes in the ticket and validation note. Standards and Spec review use the same rules as other project changes.
