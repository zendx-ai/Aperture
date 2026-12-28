# ADR 0014: Capability-based built-in challenge solver

Status: accepted
Date: 2026-12-28

## Context

Aperture already had manual Attention/takeover and trusted CDP pointer input with natural movement. The first local implementation added a Turnstile-specific watcher, but verification widgets share the same structure: a visible frame containing either a labelled click target, a draggable slider, or no interaction at all. Adding a separate code path for every vendor would duplicate detection, budgets, evidence and input logic and make behavior drift.

External CAPTCHA-provider integration remains a separate, unimplemented backlog item with cost, credentials and attribution concerns. The built-in path is a browser capability, not a provider.

## Decision

- `BrowserRuntime` owns one always-on `challengeSolver` for normal sessions. Detection metadata lives in declarative `builtinChallengeProfiles` entries (`Kind`, `Label`, frame host/path fragments, retry-path fragments, interstitial markers, passive-frame markers and optional response-token names). Profiles currently cover Turnstile, DataDome, Vercel, reCAPTCHA, hCaptcha, AWS WAF, GeeTest and Arkose; Vercel and AWS WAF Challenge are passive/top-level or resource-detected, AWS WAF CAPTCHA and the other interactive families can expose frame-based controls. Candidate frames are ranked by on-page visibility, parked/hidden frames at far-negative coordinates are ignored while a real control is visible, and an offscreen frame is scrolled into view within a bounded retry count. Adding a verification family is a profile entry; it does not add a solver branch.
- The shared engine discovers trusted verification frames both as out-of-process iframe targets and same-process `Page.getFrameTree` children, checks the visible frame's isolated DOM, recognizes passive top-level checkpoints by metadata, and chooses from generic capabilities: click a labelled verification control, drag a visible slider handle to an explicit target, or drag to a visually detected gap/end position. It never calls `Runtime.enable`.
- Slider handling is semantic rather than vendor-specific. The page probe reports visible handle/track/target/panel geometry using roles, drag/pointer affordances, generic token names and relative dimensions. For visual puzzles, Aperture captures the panel region and computes a DPR-independent vertical-gap fraction with a small pure-Go gradient detector (confidence gated).
- All gestures use trusted CDP pointer input with natural movement. Clicks and drags are capped at three actions per frame target and twelve per sliding two-minute session window. Retry-state frames are recognized from profile metadata and left to recover without further input. Slow or passive device checks remain `detected` until ready.
- `Session.challenge` (also `RuntimeSessionInfo.challenge`) records `kind`, `label`, `provider`, phase (`detected`, `solving`, `solved`, `unresolved`), action count, origins and timestamps. Success requires a visible success marker, a non-empty configured response token or cookie, or clearance of a recognized interstitial. AWS WAF recognition may use its interstitial script name in addition to title/URL metadata. A closed frame without evidence is unresolved. Resolved timestamps are stable across later polls.
- External provider integration, token injection, cost-bearing services, image-semantic CAPTCHA solving and universal acceptance claims remain outside this decision. Manual attention/takeover is unchanged. Solving is skipped for maintenance sessions, external control and protocol dialogs.

## Consequences

- Sessions, runtime info and the browser desk gain an optional `challenge` object with a profile label; existing commands, credentials and storage remain compatible with no migration.
- Turnstile checkbox/interstitial handling, DataDome simple/puzzle slider or passive device-check handling, Vercel passive top-level clearance, and reCAPTCHA/hCaptcha checkbox-compatible frames share one engine; future click/slider/passive profiles require metadata only. Image-grid/audio/rotation CAPTCHAs remain outside the generic capability set. New action classes (for example hold) extend the action contract rather than a vendor switch.
- Slow, blocked or semantically unsupported verification can remain `detected` or end `unresolved`; the solver never claims success from dispatch alone.
- Loopback real-browser fixtures cover click, drag-to-explicit-target, visual gap drag, interstitial clearance, ordinary-frame inaction and `Runtime` staying disabled. Live acceptance and account-safety guarantees remain unproven.
