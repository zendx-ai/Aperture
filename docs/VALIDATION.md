# Validation record

The original first-draft evidence below describes `c0714af`. The subsequent [review-fix record](REVIEW_FIXES.md) contains the latest results: **98 tests**, five verified UI journeys, both browser engines and the rebuilt packaged desktop app, plus Claude Opus 5.5 cross-verification and final approval.

Environment: Intel macOS, Node 26.5.0, Electron 44.5.1, native Chromium 153.0.8010.12 and fingerprint Chromium 150.0.7871.186 in Docker. Local controlled fixtures contain synthetic English/Chinese records and practice notes. No external account posting, CAPTCHA provider, paid proxy or detector benchmark was used.

Final integration status: **passed on 2026-10-03**.

- Production build and TypeScript checks passed.
- `APERTURE_TEST_FINGERPRINT=1 npm test`: **44 tests passed across five files; no skips**.
- `npm run test:browser`: both actual engines passed the full HTTP/browser workflow; results survived workspace restart; zero external-account actions.
- `npm run test:e2e`: **two complete UI journeys passed**.
- Packaged `test:desktop`: real Electron window and Chromium, durable profile/reload, actual PNG/WebM capture, artifact retrieval and generated MCP connection passed.
- Package checks confirmed private/reference/test directories are excluded and packaged executable code matches the final build.
- Independent visual finish verdict: **ship**, after correcting feedback that obscured manual controls.

## Evidence

| Layer | Executed checks |
| --- | --- |
| Workspace | Durable profile/secret handling; launch and capacity races; takeover, cancellation and stale grants; declared-write deduplication, changed drafts, lost responses and killed-controller recovery; provenance, safe exports and corruption-preserving restore; manual-attention idle behavior |
| Native browser | Actual persistence, Unicode, stale references, native selects, upload names/bounds, authenticated HTTP proxy use and no direct fallback; real PNG/WebM; cancellation and scoped orphan cleanup; atomic extraction provenance |
| Fingerprint worker | Actual same-seed restart and different-seed measurements; persisted state; authenticated proxy use; scoped container cleanup; Docker discovery under a Finder-like PATH |
| HTTP/MCP | Host/origin/auth protections, exclusive workspace ownership and real stdio MCP commands through HTTP |
| Complete browser flow | Both engines: create/start/observe, bilingual collection/export, takeover, approved write, duplicate suppression, uncertain commit/readback, screenshot, stopped checkpoint/new-profile restore and application restart |
| UI | Real profile → browser → five records → export/download → reload → screenshot → stop → checkpoint/restore; uncertain-write reconciliation after replacing a session; desktop and narrow layout with no horizontal overflow |
| Desktop | Actual packaged Electron window and browser, local service, durable profile/reload, PNG/WebM creation and retrieval, and generated MCP configuration connecting to an agent client |

## Independent review

Standards and Spec reviews ran independently against the actual implementation and 40-story specification. They identified four material issues, all corrected and verified before final integration:

1. Suppressed browser shutdown errors could release a profile too early. Preserve an explicit cleanup reservation and original control ownership until termination is acknowledged; show Retry stop and block profile mutation/relaunch while cleanup is pending.
2. Profile name limits drifted between core and HTTP, making long duplicated names uneditable. Share one 100-character limit and reserve suffix space for generated names.
3. Truncated public observation values weakened reviewed-draft binding. Use a separate complete internal draft digest and retain bounded public observations.
4. The UI disabled uncertain-outcome verification after replacing a session. Permit read-back in a live session of the same profile; keep approval pinned to the original session.

The review considered local UI bootstrap under the documented same-OS-user trust boundary. It found no concrete hostile-website bypass of Host/Origin/Sec-Fetch protections. The application does not claim protection against another process already running as the workspace owner.

## Interface review

Actual captures are in ignored `.impeccable/review/desktop-empty.png`, `desktop.png` and `mobile.png`. The primary screenshot round was inspected at desktop and narrow widths. The one prescribed detector pass returned no primary findings and 137 advisory design-token documentation notices. The visual system is recorded in DESIGN.md and `.impeccable/design.json`; no stock or generated illustration is used.

The independent visual review initially returned **fix** because transient notifications covered manual controls. Feedback and progress now occupy their own in-flow strip. The post-fix verdict returned **ship** for that scored correction, with no remaining material findings or introduced regressions.

The packaged application keeps application files unpacked so browser/encoder helper executables have real filesystem paths. The packaged smoke specifically validates optional recording; a startup-only test would not establish this capability. Native and worker shutdown failure regressions retain ownership and retry safely. A separate `tsx` child-process test verifies private draft hashing under the development transpiler as well as the production build.

## Coverage and limits

Stories 1–8 are exercised through workspace/runtime/profile UI flows; 9–18 through runtime, control and UI journeys; 19–22 through real collection/export persistence; 23–28 through proposal, failure and restart checks; 29–33 through artifacts/checkpoints/resources/lifecycle; 34–40 through authenticated adapters, manual handoff, UI, setup and desktop checks. This mapping describes tested behavior, not universal coverage of arbitrary websites or operating systems.

Known limitations remain explicit: the experimental fingerprint preset disables broken upstream canvas spoofing and uses software graphics; native Chromium preserves host rendering identity. No external-platform support matrix, anti-bot pass rate, ban-safety outcome, customer demand or commercial advantage has been proven. Source/binary redistribution, worker sandbox hardening, signing/updating, billing and automatic CAPTCHA providers are tracked outside the local first draft.

Repeat the documented commands from README after code/engine changes. Fingerprint tests require Docker and the built worker image. The ordinary test command skips those three engine tests deliberately; run the opt-in command for full engine coverage.
