# Input pacing

Fast input skips added pacing delays. Natural input varies mouse and keyboard timing while preserving the requested action and text. **Use website rules** chooses the saved website policy, falling back to the profile's default. These settings change how input is dispatched; they preserve the profile's browser identity.

## Choose pacing for the task

In a running session, take control and use **Pacing** to select **Fast**, **Natural** or **Use website rules**. The adjacent effective-pacing label explains whether the current choice comes from a temporary override, website rule or profile default. The interface applies changes between actions, after any current action settles.

An explicit Fast/Natural choice belongs to the current control grant. Takeover, release, attention, stop and restart reset that override. To finish a task, return to **Use website rules** or release control. A new controller can choose its own mode. Saved profile choices and website rules survive these transfers.

Agents can set `inputMode` when starting or acquiring a session, or send `session.pacing` while holding its current lease. The accepted values are `rules`, `instant` (Fast) and `natural`. CLI uses the generic `command` form; MCP exposes `aperture_set_input_mode`. See the [command reference](reference/commands.md#inputmode-and-effective-pacing) for fields, grant handling and examples. Changing pacing does not allow an agent to change persistent website rules.

## Choose pacing for a saved Task

The Task editor offers **Use website and profile rules**, **Fast**, and **Paced**. Paced uses Natural input. Saving a Task captures its `inputMode`; starting or repeating a Run uses that configuration. Selecting rules lets the website policy and profile default resolve pacing at dispatch. A Task's choice does not edit persistent website rules.

Readiness waits remain separate from pacing. Fast removes added delays while preserving actionability checks. Natural timing does not verify website success. Inspect the operation receipt or saved Run output.

## Save a website preference

Use **Remember for this site** beside a running session, or manage website rules in Settings. Choose Fast or Natural for an HTTP(S) hostname and decide whether it includes subdomains. To follow the saved rule immediately, select **Use website rules**; an existing temporary override continues to win until it is cleared.

The active page determines which rule applies, including after a redirect or page switch:

| Priority | Setting | Example |
| --- | --- | --- |
| 1 | Current grant's Fast/Natural override | A Natural task override stays Natural on every page until control changes or rules are restored. |
| 2 | Most specific matching website rule | An exact `docs.example.test` rule wins over `example.test` with subdomains enabled. |
| 3 | Saved profile default | A page with no matching rule uses that profile's Input pacing setting. |

Hostname matching ignores port, path, query and fragment. A subdomain rule matches hostname boundaries, so `example.test` does not match `badexample.test`. IP addresses and `localhost` use exact matching. International hostnames are normalized, and credentials, wildcard strings, public suffixes and duplicate hostnames are rejected. Full field limits are in [SettingsInput](reference/commands.md#settingsinput).

A fresh workspace defaults to Fast for new profiles. Existing saved workspace defaults and profile choices are retained. The workspace default affects new profiles; changing a profile's default requires stopping its session. Website rules apply across profiles whenever no current-grant override takes precedence.

Pacing is resolved when input dispatches. A proposal prepared earlier uses the policy active when it is approved or dispatched. Its destination, draft and confirmation checks still apply independently. Source: [policy resolution](../internal/domain/pacing.go), [grant-scoped updates](../internal/workspace/pacing.go), [browser dispatch](../internal/browser/actions.go).

## Mouse movement

Locator clicks and coordinate clicks share the same movement model. A page retains its last dispatched cursor position. The next movement follows a gently curved path with acceleration and deceleration, a duration influenced by distance and target width, and fresh bounded variation in geometry and timing. It does not use a fixed six-step straight line or jump directly to a coordinate.

Locator clicks wait for a visible, enabled target and scroll it into view before movement. A detached target or page change before dispatch fails explicitly. An action's intended navigation is permitted after dispatch.

The fingerprint worker parks its virtual desktop cursor outside the web viewport before Chromium opens and keeps that position when the initialization client disconnects (`Xvfb -noreset`). Without that initialization, window activation could emit an extra pointer event near the window center before the planned path. Older worker images must be rebuilt with the `setup-fingerprint` subcommand shown in Settings (or `npm run setup:fingerprint` from this repository); setup and launch verify the `x11-corner-v2-relay2` initialization and container relay metadata.

Natural scrolling uses variable wheel pulses rather than five identical increments. The requested horizontal and vertical totals are preserved. Movement plans and added delays are bounded; browser load and transport latency can still affect actual elapsed time.

## Keyboard behavior

When filling or typing text, supported desktop characters use real browser key-down and key-up events, with explicit Shift state for uppercase letters and shifted punctuation. Shift stays held through compatible runs of shifted characters. The timing model assumes US-QWERTY key positions and uses bounded hand/finger reach costs, tempo, holds and gaps; word and punctuation boundaries may add pauses. It does not model a specific person's keyboard or infer a layout from the profile locale.

In **Standard** mode (`behaviorMode: "standard"`), this is a bounded engineering heuristic: it does not learn a particular person's typing style, and overlapping key presses or IME composition are omitted.

In opt-in **Human persona** mode (`behaviorMode: "human"` combined with `natural` pacing), Aperture uses a per-profile seeded **MotorPersona** (`motorPersona`): initial pointer moves or scrolls enter from a seeded viewport edge rather than `(0,0)`, pointer paths scale against the element's actual quad width with asymmetric minimum-jerk velocity (`t^gamma`), bounded long-range overshoot + corrective sub-movements, decaying 8–12 Hz tremor, click-hold micro-drift, engine-platform-aware trackpad momentum vs vertical mouse-wheel notches (`~100px` steps capped at 16 notches when `x == 0 && y != 0`, or smooth curves for horizontal/diagonal scrolls), alternate-hand 2-key rollover, `Input.imeSetComposition` + pre-commit focus revalidation + `Input.insertText` commit for non-ASCII clusters, and deadline-/safety-gated adjacent QWERTY typo correction (strictly limited to plain non-readonly enabled `input[type=text|search]` and `textarea` elements with collapsed selection, no sensitive `autocomplete` hints such as `password`/`one-time-code`/`cc-*`/`username`, no `pattern`, and `maxLength > 8` or unset, verifying character acceptance before Backspace and exact restoration afterward in an isolated world across both `type` and `fill`).

Each running session also keeps a seeded **human rhythm** ([ADR 0013](adr/0013-stealth-audit-and-human-rhythm.md)): active natural input accumulates fatigue, capped at a normalized value of 1, while idle time beyond a 15-second grace decays it with a 90-second half-life. Higher fatigue modestly slows typing and pointer report cadence and raises the seeded overshoot and gated-typo probabilities; typos remain restricted to the same safe fields. An action can draw one bounded 180–500 ms distraction pause during long text entry when the remaining deadline permits, and the pause is skipped when the action is already inside its short-budget window. Flagged rhythm state is session-scoped and does not alter requested text, focus validation, cancellation cleanup or control ownership. Because CDP `Input.dispatchMouseEvent` awaits renderer acknowledgment (`getCoalescedEvents().length == 1`, zero pressure/size) and IP/account graphs live server-side, this mode stays bounded and never guarantees anti-bot pass rates or account safety.

Unicode is segmented into complete grapheme clusters. In `standard` mode, CJK text, combining marks and emoji sequences use paced text insertion; in `human` mode, non-ASCII clusters drive `Input.imeSetComposition` followed by commit. Literal newlines and tabs in supplied text are inserted as text rather than sent as Enter/Tab shortcuts. Intentional key commands still support Enter, Tab, shortcuts and literal `+`.

Fill replaces the existing editable value; type operates at the current selection. Natural replacement uses the actual engine's desktop selection modifier: Meta for native macOS and Control for the Linux worker. Structured controls such as selects/date inputs keep their supported browser-control behavior. No intentional typos are added in `standard` mode or on sensitive/constrained fields in `human` mode.

## Interruption and scope

Scheduled input checks cancellation and document/focus changes. Held keys, modifiers and mouse buttons are released before the action settles and control can pass to another controller. Already dispatched input cannot be rolled back. Existing browser actionability waits remain bounded by their own timeouts.

The cursor state describes input dispatched by this runtime; physical mouse movement outside the coordinator is not tracked. Changing between Fast and Natural preserves this cursor state. Long natural typing takes longer than Fast input. Agents should use bounded chunks when they need progress between actions rather than assuming that an arbitrarily long paced entry will fit one transport timeout.

Tests observe actual events in controlled local browser pages: paced movement and scrolling, trusted shifted key events, exact Unicode text and balanced releases after cancellation. These tests do not establish human equivalence, anti-bot acceptance or account safety. Automation cannot promise that every detector will see no pattern.

Contract tests cover [rule precedence, persistence and grant reset](../internal/workspace/pacing_test.go) and [MCP grant forwarding](../internal/agent/pacing_test.go). [Real-browser policy tests](../internal/browser/pacing_test.go) cover redirects, page switches and retained pointer position. Test source describes intended coverage; dated execution results and platform limits are in [Validation](VALIDATION.md).

## Evidence and rationale

- Smooth acceleration/deceleration is inspired by the reaching model in [Flash and Hogan, 1985](https://bpb-us-e1.wpmucdn.com/sites.mit.edu/dist/5/1384/files/2025/02/1985-the-coordination-of-arm-movements-an-experimentally-confirmed-mathematical-model.pdf). Its experiments do not imply that every mouse path should have exaggerated bends, tremor or overshoot.
- Distance and target-width scaling follows the relationship discussed in [MacKenzie, 1992](https://www.yorku.ca/mack/hci1992.html). Our bounds and coefficients are product choices, not fitted measurements of human users.
- Human typing variation and hand/finger effects are described by [Dhakal et al., CHI 2018](https://userinterfaces.aalto.fi/136Mkeystrokes/resources/chi-18-analysis.pdf). That transcription study does not validate this model or reconstruct any individual's keyboard/IME behavior.
