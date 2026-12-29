# ADR 0017: BYOK LLM fallback for visual verification challenges

Status: accepted
Date: 2026-12-29

## Context

The capability-based challenge solver handles semantic controls (click, slider drag, passive wait) without sending page data to a model. Image-grid, pinpoint and visual puzzle verification cannot be solved from DOM affordances alone. Users may already hold an OpenAI-compatible multimodal LLM credential and want to opt into using that model for these remaining visual tasks. Sending screenshots to a remote endpoint is a privacy and cost decision that must stay explicit, bounded and attributable.

## Decision

- Add an opt-in **BYOK LLM fallback** inside `BrowserRuntime`. It is enabled by `APERTURE_CHALLENGE_LLM_API_KEY`, `APERTURE_CHALLENGE_LLM_KEY_FILE`, or a private `challenge-llm.key` in the workspace data directory; packaged macOS builds default to `~/Library/Application Support/aperture-browser/workspace/challenge-llm.key` so Finder-launched desktop, CLI and MCP share the same key. Endpoint/model default to `https://api.deepseek.com/chat/completions` and `deepseek-flash`, with `APERTURE_CHALLENGE_LLM_URL` and `APERTURE_CHALLENGE_LLM_MODEL` overrides for other OpenAI-compatible multimodal endpoints. Optional env controls cover timeout (default 120s), reasoning effort (defaults to `low` for DeepSeek), max output tokens (default 16384), visual steps (default 24), runs per session and post-action settle time. Screenshot loads and transient blank/loading states are retried a bounded number of times before giving up.
- The key is read from private environment/file input, never written into workspace state/artifacts, exported in session state, logged, or placed in status details or error text. Provider error messages redact the key before exposing a bounded message.
- The fallback triggers only on recognized verification surfaces when the deterministic capability probe has no supported action, when a new verification frame appears after an initial action, or when the built-in per-frame/session action budget is spent. It ranks visible frames above parked/hidden frames, waits for a fresh visible frame rather than a hidden parked one, scrolls an offscreen interaction frame into view, and never runs for unattended/maintenance sessions, external control, dialogs or ordinary pages.
- The vision agent captures a JPEG of the largest visible challenge frame (or full viewport when no frame exists; at most 1400 px on its longest side), includes bounded untrusted page/frame text and asks for exactly one JSON action: normalized-coordinate `click`, `drag`, `wait` or `give_up`. Coordinates are normalized 0..1000 so device pixel ratio does not affect dispatch. Every pointer gesture uses the same trusted natural CDP input path and action accounting as the built-in solver.
- Each run has a bounded visual-step budget and per-session run budget. `Session.challenge` attributes the outcome with `provider: "byok-llm"` and `model`; success still requires visible success markers, a non-empty response token or recognized interstitial clearance. A model reply alone never marks solved.

## Consequences

- With no BYOK configuration, behavior and local-only egress remain unchanged. When enabled, screenshots of recognized challenge pages and bounded page text are sent to the configured endpoint; this must be documented in privacy guidance and requires the user's own credential and billing.
- DeepSeek `deepseek-flash` is verified as a multimodal test provider (`input_modalities: ["text","image"]`) and solved live reCAPTCHA v2 image grids end to end, including from the installed binary using its default private workspace key (latest observed token 2468 characters, 8 pointer attempts). Other OpenAI-compatible endpoints are supported structurally but are not qualified by this test. With active-frame crops and a 24-step default budget, `deepseek-flash` also solved the live hCaptcha adaptive demo abstract-shape challenges (`phase=solved`, `attempts=8`, response token length 2562). Accuracy remains model-dependent, not a per-destination guarantee.
- The fallback adds no semantic guarantee for audio, hard blocks or unrecoverable challenges; `give_up`, budget exhaustion and token/evidence verification keep outcomes honest.
