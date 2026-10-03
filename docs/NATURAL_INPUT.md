# Natural input

Natural mode varies how input unfolds while preserving the requested action and text. Immediate mode keeps the direct path. Select the mode in a profile's **Input pacing** setting.

## Mouse movement

Locator clicks and coordinate clicks share the same movement model. A page retains its last dispatched cursor position. The next movement follows a gently curved path with acceleration and deceleration, a duration influenced by distance and target width, and fresh bounded variation in geometry and timing. It does not use a fixed six-step straight line or jump directly to a coordinate.

Locator clicks retain browser actionability and hit-target checks, including rechecking a target that moves. The final click remains tied to the requested element. A detached/replaced target fails explicitly. An action's own intended navigation is permitted after dispatch; navigation during preparation invalidates the old target.

The fingerprint worker parks its virtual desktop cursor outside the web viewport before Chromium opens and keeps that position when the initialization client disconnects (`Xvfb -noreset`). Without that initialization, window activation could emit an extra pointer event near the window center before the planned path. Worker images from before this change must be rebuilt with `npm run setup:fingerprint`; setup and launch verify the new initialization metadata.

Natural scrolling uses variable wheel pulses rather than five identical increments. The requested horizontal and vertical totals are preserved. Movement plans and added delays are bounded; browser load and transport latency can still affect actual elapsed time.

## Keyboard behavior

When filling or typing text, supported desktop characters use real browser key-down and key-up events, with explicit Shift state for uppercase letters and shifted punctuation. Shift stays held through compatible runs of shifted characters. The timing model uses staggered **US-QWERTY** key positions, assumed hand/finger assignments, reach, modifier transitions, and correlated tempo changes. Word/punctuation boundaries can add pauses; they do not force an identical pause after every word. Key holds and gaps vary separately.

This is a bounded engineering heuristic. It does not learn a particular person's typing style or infer their physical keyboard from the profile's language. Overlapping key presses and alternative physical layouts are not modeled.

Unicode is segmented into complete grapheme clusters. CJK text, combining marks and emoji sequences use paced text insertion where a physical US key cannot represent them. This preserves content without inventing phonetic keystrokes or claiming native IME composition. Literal newlines and tabs in supplied text are inserted as text rather than sent as Enter/Tab shortcuts. Intentional key commands still support Enter, Tab, shortcuts and literal `+`.

Fill replaces the existing editable value; type operates at the current selection. Natural replacement uses the actual engine's desktop selection modifier: Meta for native macOS and Control for the Linux worker. Structured controls such as selects/date inputs keep their supported browser-control behavior. No intentional typos or unsolicited corrections are added.

## Interruption and scope

Scheduled input checks cancellation and document/focus changes. Held keys, modifiers and mouse buttons are released before the action settles and control can pass to another controller. Already dispatched input cannot be rolled back. Existing browser actionability waits remain bounded by their own timeouts.

The cursor state describes input dispatched by this runtime; physical mouse movement outside the coordinator is not tracked. Long natural typing takes longer than immediate input. Agents should use bounded chunks when they need progress between actions rather than assuming that an arbitrarily long human-paced entry will fit one transport timeout.

Tests observe actual events in controlled local browser pages: movement geometry and pacing, trusted key events, exact text, balanced releases, cancellation, focus/target changes, scrolling and intentional navigation. These tests do not establish human equivalence, anti-bot acceptance or account safety. Automation cannot promise that every detector will see no pattern.

## Evidence and rationale

- Smooth acceleration/deceleration is inspired by the reaching model in [Flash and Hogan, 1985](https://bpb-us-e1.wpmucdn.com/sites.mit.edu/dist/5/1384/files/2025/02/1985-the-coordination-of-arm-movements-an-experimentally-confirmed-mathematical-model.pdf). Its experiments do not imply that every mouse path should have exaggerated bends, tremor or overshoot.
- Distance and target-width scaling follows the relationship discussed in [MacKenzie, 1992](https://www.yorku.ca/mack/hci1992.html). Our bounds and coefficients are product choices, not fitted measurements of human users.
- Typing variation and modest hand/finger effects are informed by [Dhakal et al., CHI 2018](https://userinterfaces.aalto.fi/136Mkeystrokes/resources/chi-18-analysis.pdf). That transcription study does not validate this model or reconstruct any individual's keyboard/IME behavior.
- Playwright's [mouse documentation](https://playwright.dev/docs/api/class-mouse) distinguishes interpolation steps from explicit pacing. Its [keyboard documentation](https://playwright.dev/docs/api/class-keyboard) distinguishes key events from input-only text insertion.
