# ADR 0013: Local stealth surface audit and human rhythm

Status: accepted
Date: 2026-12-28

## Context

The identity report exposed individual live traits, hardware coherence notes and host limits, but it did not summarize common automation tells and cross-surface contradictions in one labelled view. Users could see `navigator.webdriver`, the User-Agent and the WebGL renderer separately; they could not see whether client hints agreed with the User-Agent, whether the Notification and Permissions APIs agreed, or whether the window frame, touch points, plugins and Canvas readback looked like the declared desktop engine.

The opt-in `human` motor persona was seeded per profile for each action, but it had no session-level variation. Repeated actions used the same persona parameters with no fatigue, recovery or attention lapse. Adding persistent per-profile fiction or hooks into the page world would weaken the project's isolation and input guarantees.

## Decision

1. **Extend the live identity probe in the existing isolated world.** `IdentityReport` gains an optional `stealthAudit` with `summary` and ordered `checks`. Each check carries `id`, `label`, `status` (`pass`, `warn`, `fail`, `info`), `observed` and `detail`. The async probe keeps the existing isolated-world execution, adds `AwaitPromise`, and does not enable page-world `Runtime`, inject scripts or change page objects.
2. **Audit local consistency, not third parties.** Checks compare live signals with each other and with the profile policy: WebDriver flag, headless User-Agent tokens, live client-hint agreement, Chromium runtime object, PDF plugins, Notification/Permissions agreement, hardware concurrency, device memory, touch points, pointer and hover media, screen geometry, window frame, WebGL renderer, repeated Canvas readback, secure-context media devices, navigator language, resolved time zone and identity context coverage. Host-authentic audio, fonts, GPU timing and worker Xvfb/SwiftShader remain explicit informational limits. There is no score, no network lookup and no third-party sensor.
3. **Render the audit in the existing panel.** `What sites see` displays each check with a status badge, the observed value and the explanation. Stopped profiles continue to show configured values only. Failures are local contradictions or exposed tells in the probed context, not a prediction that a website blocks or accepts the session.
4. **Use a session-scoped human rhythm.** In `behaviorMode: human` with natural pacing, each running session owns a `naturalRhythm`. Active input time raises fatigue up to a clamp of 1; idle time beyond a 15-second grace decays it with a 90-second half-life. Fatigue modestly slows typing and pointer report cadence and raises the seeded overshoot and gated-typo probabilities. An action can draw a distraction pause (at most one 180–500 ms pause in long text entry) only when the remaining deadline permits. `standard` and `instant` modes, requested text, focus validation, cancellation cleanup, typo field-safety rules and sensitive-field exclusions are unchanged.

## Consequences

- `profile.identity` returns one additional optional object for live sessions; there is no new command, credential, profile field or storage migration. Older clients that ignore unknown JSON fields continue to work.
- The audit adds a small amount of synchronous Canvas work and permission queries to the active-page identity refresh. It can warn on headless, virtual-display, stripped-Chromium or software-rendered hosts instead of hiding those limits.
- Human-persona actions can take slightly longer as fatigue rises or a distraction pause is drawn. Timing remains bounded by the caller's deadline and short-budget checks; the exact value and focus contracts still hold.
- Local unit tests cover the classification rules and rhythm bounds; a headless live identity test checks the integrated isolated-world probe. Site-side acceptance and human equivalence remain unmeasured.
