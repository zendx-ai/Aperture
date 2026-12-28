# ADR 0017: BYOK LLM fallback for visual verification challenges

Status: accepted
Date: 2026-12-29

## Context

The capability-based challenge solver handles semantic controls (click, slider drag, passive wait) without sending page data to a model. Image-grid, pinpoint and visual puzzle verification cannot be solved from DOM affordances alone. Users may already hold an OpenAI-compatible multimodal LLM credential and want to opt into using that model for these remaining visual tasks. Sending screenshots to a remote endpoint is a privacy and cost decision that must stay explicit, bounded and attributable.

## Decision

- Add an opt-in **BYOK LLM fallback** inside `BrowserRuntime`. It is enabled only when `APERTURE_CHALLENGE_LLM_API_KEY` or `APERTURE_CHALLENGE_LLM_KEY_FILE` is set. Endpoint/model default to `https://api.deepseek.com/chat/completions` and `deepseek-flash`, with `APERTURE_CHALLENGE_LLM_URL` and `APERTURE_CHALLENGE_LLM_MODEL` overrides for other OpenAI-compatible multimodal endpoints. Optional env controls cover timeout, reasoning effort, max output tokens, visual steps, runs per session and post-action settle time.
- The key is read from private environment/file input, never persisted to the workspace, exported in session state, logged, or placed in status details or error text. Provider error messages redact the key before exposing a bounded message.
- The fallback triggers only on recognized verification surfaces when the deterministic capability probe has no supported action, when a new verification frame appears after an initial action, or when the built-in per-frame/session action budget is spent. It never runs for unattended/maintenance sessions, external control, dialogs or ordinary pages.
- The vision agent captures a viewport JPEG (downscaled to at most 1400 px), includes bounded untrusted page/frame text and asks for exactly one JSON action: normalized-coordinate `click`, `drag`, `wait` or `give_up`. Coordinates are normalized 0..1000 so device pixel ratio does not affect dispatch. Every pointer gesture uses the same trusted natural CDP input path and action accounting as the built-in solver.
- Each run has a bounded visual-step budget and per-session run budget. `Session.challenge` attributes the outcome with `provider: "byok-llm"` and `model`; success still requires visible success markers, a non-empty response token or recognized interstitial clearance. A model reply alone never marks solved.

## Consequences

- With no BYOK configuration, behavior and local-only egress remain unchanged. When enabled, screenshots of recognized challenge pages and bounded page text are sent to the configured endpoint; this must be documented in privacy guidance and requires the user's own credential and billing.
- DeepSeek `deepseek-flash` is verified as a multimodal test provider (`input_modalities: ["text","image"]`) and solved a live reCAPTCHA v2 image grid end to end with a 2532-character response token. Other OpenAI-compatible endpoints are supported structurally but are not qualified by this test.
- The fallback adds no semantic guarantee for audio, hard blocks or unrecoverable challenges; `give_up`, budget exhaustion and token/evidence verification keep outcomes honest.
