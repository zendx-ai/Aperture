# Optional input pacing — verification record

Date: 2026-10-03
Status: implemented and locally verified; changes remain in the shared working tree.

This change adds a temporary Input pacing choice, saved website rules and the effective mode/source to the current Go/Wails application. The [operator guide](NATURAL_INPUT.md) and [command reference](reference/commands.md#inputmode-and-effective-pacing) describe the shipped contract. Fast is the default for a fresh workspace; existing saved choices remain intact.

## Implemented behavior

- One live control offers Use website rules, Fast and Natural. A temporary choice takes priority over the most-specific matching hostname rule and profile fallback. It ends when control changes, the session stops or the controller restores rules.
- Website rules are persistent, human-owned workspace preferences. Hostnames normalize with IDNA and public-suffix data; IP/localhost rules match exactly. Agents may change their own temporary preference through HTTP, CLI and MCP while retaining their current grant.
- Direct actions and approved proposals snapshot one policy and resolve the actual selected page at dispatch. Mode changes preserve browser identity and apply between actions.
- The interface shows the effective reason, exposes explicit website saving, keeps an open editor pinned through navigation, and supports keyboard operation, local errors and narrow layouts.

## Review

The feature was reviewed against its captured starting workspace, which already contained other uncommitted Go migration/review fixes. The pinned feature diff and follow-ups are in `.scratch/aperture-input-policy/review/`.

| Review | Result |
| --- | --- |
| Standards | No open findings after correcting failed Fast-movement cursor synchronization. The later process-inspection and timing-test corrections also received focused review. |
| Spec | No actionable findings in the optional pacing contract. |
| Visual | **ship**, scoped to this Operate refinement. Four real captures cover the browser workspace and Settings at 1440px and 430px. |

Fresh subagents used the provided Impeccable reviewer/documenter templates because the packaged agent roles were not exposed by this harness. The existing visual system was preserved and its new component rules were recorded in DESIGN.md and the sidecar. This is an expert review and functional evidence, not a claim of completed customer usability research.

The requested Claude Opus 5.5 xhigh consultation timed out after 240 seconds. No completed answer or serving-model provenance was verified; no Claude approval is claimed. The attempt and independent design assessment are recorded under the effort's `research/` directory.

## Executed checks

- TypeScript, frontend formatting/lint checks, production build and documentation checks passed.
- Seven complete UI journeys passed in the sequential run. The two new journeys cover temporary selection, effective reasons, navigation while editing, rule persistence, ownership reset, keyboard selection, inline validation, URL normalization, editing/removal and narrow layout.
- The workspace, agent adapter, API and desktop packages passed race checks. New public Workspace regressions cover defaults, rule validation/persistence, specificity, stale grants, ownership resets, queued preference changes, identity preservation and proposal dispatch.
- Actual native and fingerprint browser checks passed for policy selection, redirects/tab selection and cursor continuity when switching modes. A failed Fast locator followed by Natural movement also preserves the last cursor position.

- Final complete backend command: `APERTURE_TEST_FINGERPRINT=1 go test -p 1 -count=1 -json ./cmd/... ./desktop/... ./internal/...` — **71 top-level tests passed, zero failed, four skipped**. Package execution was serialized to limit contention on the shared host; assertions were retained. The skips are a new official-browser download, an extra opt-in headed typing loop and two subprocess-only helper entrypoints; their parent tests ran.
- `go test -race ./internal/workspace ./internal/agent ./internal/api ./desktop` and `go vet ./cmd/... ./desktop/... ./internal/...` passed. Final frontend checks were `npm run typecheck`, `npm run check`, `npm run build`, `npm run docs:check` and `npm run test:e2e` (**7 passed**).
- `npm run test:desktop` rebuilt `release/Aperture.app`. After updating the smoke's expected MCP count, `go run ./cmd/aperture-desktop-smoke --app release/Aperture.app` passed: real Wails window, single-instance handoff, visible startup failure, local API/React UI, authenticated native external-link route, **13 packaged MCP tools including input pacing**, CLI and clean shutdown. The bundle contains the updated networking/text BSD notices and its React entry matches the final build.

Raw run outputs and the final source manifest are retained in ignored `.scratch/aperture-input-policy/validation/` and `review/`. The feature uses existing uncommitted control/lifecycle fixes from another shared-workspace review, so it was not isolated into an incomplete commit or bundled with that unrelated work.

## Integration findings and limits

An initial recording-enabled run failed its prerequisite because FFmpeg was not available. The Wails application advertises recording only when a separately installed encoder is available. Recording and a new browser download are outside this change's final verification scope.

Native startup/cleanup checks intermittently failed during concurrent verification. A controlled slow-process fixture reproduced an ownership-inspection timeout: two valid `ps` reads shared one short deadline. The repair uses one full-width snapshot, retains a bounded five-second deadline and preserves the exact legacy start-time format and all PID/profile checks. The original unforced failures did not recur while instrumented, so the controlled reproduction is not evidence that every possible startup failure has the same cause.

One packaged smoke attempt hit its eight-second second-launch deadline; the identical packaged application passed on rerun. That timeout alone does not prove a second window was created, and its cause remains unconfirmed. The smoke also initially had an obsolete twelve-tool assertion, which now checks thirteen tools and explicitly requires the new pacing tool.

The keyboard timing test now interleaves the compared reaches instead of using two separate typing blocks. Its sample counts and comparison threshold are unchanged; the sequence reduces drift from browser load and correlated tempo. No production timing was exaggerated to satisfy the test.

All website actions used controlled local fixtures and private temporary browser data. No external-account actions, detector benchmark or human-equivalence result is claimed. The working tree's unrelated edits were preserved.

## 2026-10-04 repaint-dependent input repair

A real source-built Intel Canvas Workspace lifecycle stalled inside Rod's `Element.Focus` / `Element.Click` repaint wait. A controlled page that sets `window.requestAnimationFrame = () => 0` reproduced the same failure through public `Runtime.Act`: fill failed after 59.54 seconds, then click failed after 54.93 seconds after the fill-only repair. The page was a local test fixture; this is an input-liveness defect, not a detector result.

Input focus and scrolling now use bounded CDP commands without waiting for the target page's repaint callback. Fast text fill selects existing content and uses CDP insertion, producing the browser's native input event; change follows on blur, as with ordinary typing. Empty fill sends a paired Backspace, and structured date/time controls still use value assignment with input/change events because they cannot be typed as ordinary text. Read-only controls are refused, including a control whose focus handler changes it to read-only. Fast click checks the exact press point and sends context-bound CDP pointer events with a cleanup release on failure. Natural click preserves its paced path, chooses a point inside a visible content quad and checks that point immediately before pressing. Natural typing uses the same bounded focus step. The controlled RAF-suppression fixture passed with the current code, including fill, fast/Natural click, Natural typing, empty fill and contenteditable replacement.

The final uncontended `APERTURE_TEST_NATIVE_CANVAS_V1_EXPORT=<verified export> go test -p 1 -count=1 -timeout=10m ./...` run passed, including the real Intel v1 Workspace lifecycle. It covered input, cookie/localStorage persistence, controller restart, checkpoint restore and the immutable build pin. The rebuilt desktop smoke passed with 18 packaged MCP tools, and all 12 Playwright journeys passed with the real native Canvas UI journey enabled. Earlier runs concurrent with a 40–48-job Chromium cross-build hit action deadlines; the build also caused fresh memory compression. Five targeted native action reruns at a lower build concurrency passed with typical observed fast click near 100 ms and Natural click near 250–315 ms. The exact cause of the concurrent deadline failures is not isolated; these measurements are local fixture timing, not a latency SLA or evidence that all host loads are safe.

The focused regression runs for ordinary Chrome when present and for the published source-built engine when `APERTURE_TEST_NATIVE_CANVAS_V1_EXPORT` is set. This flag is required for the native release check; a default CI skip is not proof of native acceptance. The repair removes one reproducible source of hangs. It does not prove every possible focus failure is resolved or that input appears human to external detectors.
