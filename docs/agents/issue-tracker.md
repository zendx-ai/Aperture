# Local issue tracker

Product decisions are indexed by `.scratch/fingerprint-browser-product/map.md`. Implementation specifications and one Markdown file per vertical ticket live under `.scratch/<effort>/spec.md` and `.scratch/<effort>/issues/`.

Use `Status: ready-for-agent`, `Status: in-progress`, or `Status: done` for implementation. Every ticket declares blocking tickets by name and number. Complete the observable end-to-end acceptance criteria before marking done. Record validation and any explicit limits in the ticket. Local documentation does not require remote publication.

The user has authorized recommended decisions, implementation, reference cloning, appropriate subagents and verification. This overrides earlier interviewing/approval gates in the shaping skills. It does not authorize buying services or posting content to real platform accounts merely to test the browser.

## Local operations

- To publish or fetch a spec, write or read `.scratch/<effort>/spec.md`.
- To publish or fetch an implementation ticket, write or read `.scratch/<effort>/issues/<NN>-<slug>.md`. Keep one self-contained file per ticket and number in dependency order.
- A ticket contains What to build, observable Acceptance criteria, `Blocked by:`, `Status:` and validation evidence. Append discussion under Comments when needed.
- Any ticket whose blocking tickets are done can start. Set it to in-progress before implementation and done only after its acceptance is verified. Do not infer completion from code presence alone.
- Record incoming-request roles as `Triage:` using the [triage vocabulary](triage-labels.md). Spec-generated tickets start ready-for-agent without another triage pass.
- Wayfinding retains its existing decision-ticket convention: claimed/resolved, with decisions indexed by its map. Those states do not replace implementation progress.

See the [contributor workflow](../CONTRIBUTING.md) for phase boundaries and review. Local publication means saving files here; no remote issue or message is required.
