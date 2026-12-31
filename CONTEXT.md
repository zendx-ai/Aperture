# Aperture browser workspace

Aperture coordinates persistent browser identities and browser work shared between a person and their agents.

## Language

**Window** in the Windows view means a numbered preview of a live browsing session’s active tab. Its number is local to the interface. A native OS window and a browser tab are separate concepts. Agents use session and page IDs.

**Command**: A request to inspect or change the workspace, with a declared operation and its inputs.

**Profile**: A saved browser identity, its configuration and private website state. It survives the end of a session.
_Avoid_: Account (a website account is separate).

**Website account**: An identity recognized by a particular website, with that website's permissions and sign-in state. A Profile can use accounts on several websites, and the same website account can be used from several Profiles.

A **website account label** is an optional, operator-entered association between a saved Profile and a platform plus a username, email or both. It helps locate a Profile. It confers no website permissions and provides no evidence of a current sign-in.

**Engine**: A browser implementation selected by a profile, with an explicit version, platform, capabilities and availability. The desktop interface is separate from the engine.

**Session**: One running browser instance using a profile or disposable identity.
_Avoid_: Profile when referring to a running process.

**Quick session**: A session whose profile is disposable and is deleted when the session stops, unless the person saves it as a profile first.
_Avoid_: Quick profile; saved profiles are always persistent.

**Page loading policy**: A profile’s ordered request rules, media defaults, hidden selectors and optional test origin. Sessions take a snapshot at launch.

**Page override**: A reviewed replacement for an eligible test response in one session. The local edit is discarded when control changes or the session ends.

**Proxy**: A reusable upstream network configuration, with its credentials and revision, that profiles reference.

**Route**: The exit address and country observed for one request through a proxy at a stated time. It does not describe later traffic through a rotating proxy.

**Expected exit IP** is the address a profile requires a fresh route check to report before browsing. It can differ from the proxy’s gateway address.

**Template**: Saved profile settings for creating new profiles, without a name, seed, proxy or website state.

**Trash**: Deleted items that can still be restored. Purging removes an item permanently and is refused while other retained items depend on it.

**Controller**: The person or agent currently entitled to issue mediated input to a session.

**Agent connection**: A configured way for an external agent client to access the workspace under a credential and client identity. A connection does not itself grant control of a Session.

**Lease**: A revocable grant of session control, identified by an owner and generation. Old grants cannot resume input after a takeover.

**External control**: Exclusive control of a session by a program attached outside Aperture's mediated commands. Mediated guarantees do not cover what it does while attached.

**Observation**: A dated view of one page, including its address, document identity, text and actionable elements.

**Collection**: Saved research records with their source, capture time and completeness bounds. Each record retains its first capture's query; missing legacy query provenance is explicitly unknown. A later duplicate does not overwrite that original context.

**Task**: A saved, versioned description of repeatable browser work, including its profile, source, fields, limits and permitted destinations.

**Recipe**: The supported procedure a Task follows. A recipe defines what kinds of steps and evidence a Run can produce.

**Run**: One durable attempt to execute a Task revision. It preserves the original configuration, collected records, progress, limitations and outcome.
_Avoid_: Session when referring to the work rather than its running browser.

**Attention**: A request for a person to resolve an obstacle or review an outcome from browser work. A waiting Run also declares a response window and records the decision before resuming with a new control generation.

**Binding**: An exact source value assigned to a browser field, with a check of the resulting value. A binding does not itself confirm a submission.

**Result packet**: A Run's records, provenance, completeness statement and limitations, together with its exported artifacts. Accepting a packet establishes a comparison baseline; it does not make incomplete data complete.

**Proposal**: A declared consequential browser action prepared for review before dispatch.

**Operation**: A tracked attempt to carry out a command, with a recorded status and outcome.

**Receipt**: The recorded outcome and evidence from an operation. Dispatch success alone is not confirmation that a website committed the operation.

**Checkpoint**: An acknowledged saved state with an explicit coverage and restore contract.

**Artifact**: An output of browser work, such as a collection export, screenshot, recording or checkpoint.

**Hardware profile (`hardwareMode`)**: A profile setting (`native` or `same-class`) controlling whether Aperture exposes host hardware directly or applies host-bounded logical CPU buckets and seeded headless display buckets within the same OS/GPU class. It does not claim cross-architecture spoofing or universal undetectability.

**Motor persona (`behaviorMode`)**: A per-profile movement, scroll, keyboard rollover, IME composition and gated-typo cadence (`standard` or `human`) layered onto `natural` pacing. Persona parameters are seeded per profile, while individual gesture draws mix `time.Now().UnixNano()`. It reduces repetitive automation tells while leaving server-side IP/account graph signals outside browser guarantees.

**Stealth surface audit**: A local set of labelled isolated-world observations (`stealthAudit`) of surfaces a website can query in the active page, such as the WebDriver flag, User-Agent/client-hint agreement, plugins, permissions, hardware, display geometry, WebGL, Canvas stability and host limits. A result is a consistency observation at a stated time, not a detection score, a third-party acceptance test or proof of anonymity.

**Human rhythm**: A session-scoped vigilance state for the opt-in `human` motor persona. Active natural input accumulates bounded fatigue, idle time recovers it, and an action can draw a bounded distraction pause during long text entry. It changes timing only; requested values, field safety rules and control ownership are unchanged.

**Challenge solver (`challenge`)**: The built-in runtime watcher for recognized visible verification frames, currently described by Turnstile, DataDome, Vercel, reCAPTCHA, hCaptcha, AWS WAF, GeeTest, HUMAN, Tencent and Arkose profiles. It ranks visible frames above parked/offscreen frames, scrolls an offscreen frame into view, crops BYOK screenshots to the active challenge, matches jigsaw-piece sliders with pure-Go edge-template correlation and sends trusted press-and-hold gestures with bounded tremor and guaranteed release. CLI `challenge <session-id>` and MCP `aperture_challenge` read the same session state. One capability-based engine handles same-process or out-of-process frames and passive top-level checkpoints, sends bounded trusted click or slider-drag gestures inside interactive frames, and records `kind`, `label`, `detected`, `solving`, `solved` or `unresolved` with evidence on the session. When configured, an opt-in BYOK multimodal LLM agent receives a bounded viewport screenshot and page text to choose click/drag/wait/give-up actions for image challenges, with results attributed as `byok-llm` and model. It is not an external CAPTCHA merchant; dispatch alone is not success.
