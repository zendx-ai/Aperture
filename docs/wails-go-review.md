# Wails 3 and Go migration review

> Historical first-pass review. The subsequent [defect review and optimization](review-2026-10-03.md) found and repaired additional concurrency, compatibility and desktop issues. Use that report and the current validation record for the latest evidence.

Baseline: `afd5dfa`. Migration and follow-up commits: `657b8ef`, `22cc591`, `e9676c3`. Sources: `AGENTS.md`, `CONTEXT.md`, [ADR 0001](adr/0001-wails-go-runtime.md), the [40-story spec](../.scratch/aperture-v1/spec.md) and its six issue files. This review covers the local first draft, not external websites or commercial distribution.

## Standards

The new Go modules keep the trusted desktop interface, workspace command interface, storage, browser execution and adapters separate. Go filenames use lowercase conventions; the React view files were renamed to lowercase and TypeScript 7/Vite+ checks pass. Private profile state and reference checkouts stay untracked. The packaged app contains no Electron or Node runtime.

The architecture audit found two concrete issues, both fixed: Proposal and Receipt transitions could be written independently across a crash, and every state read could repeat Docker image inspection. Paired transitions now use one SQLite commit and recovery repairs legacy half-states; a ten-second worker-availability cache keeps warm state reads quick while launch rechecks the engine. A remaining possible repeated-switch smell spans native and Docker ownership in the browser module. Extracting a private engine seam is deferred because both real adapters pass and there is no measured maintenance cost yet.

## Spec

The existing five UI journeys pass against the Go server. The follow-up real-browser test covers multiple pages, stale old-page references and named file upload on both native and Docker engines. Optional WebM recording passed with a temporary external FFmpeg binary; the app correctly advertises recording unavailable when no encoder exists. The packaged Wails window, API, CLI and 12 MCP tools pass a real desktop smoke. Native and fingerprint profiles, leases, collections, proposals, checkpoints and legacy SQLite/AES-GCM compatibility have focused Go tests.

The focused spec excludes external-account posting as validation, automatic CAPTCHA providers, universal detector acceptance, signed installers and cross-OS certification. Those remain explicit limits in the [validation record](VALIDATION.md) and [blueprint](BLUEPRINT.md). No current first-draft requirement is known to be broken after the final regression pass.

The architecture audit was delegated independently. Standards and Spec were checked by the primary implementation agent against the named sources; the review workflow's two additional parallel reviewer agents could not be started because this task had reached its subagent-thread limit. This is a stated review limitation, not a claim of independent approval.
