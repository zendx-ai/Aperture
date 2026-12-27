# ADR 0010 – Review voice workflows in the trusted interface

Accepted on 2026-12-27. Extends [ADR 0008](0008-window-control.md) and [ADR 0009](0009-fixed-proxy-exit.md).

## Context

A spoken request can address several browsers and can outlive a navigation, a handoff, a connection edit or a task revision. The same words can mean different things to a recognizer and a planner. Target pages can also supply misleading names. The person needs a chance to catch a wrong destination before an action, and an accurate account of what ran if a later action fails.

## Decision

Keep the microphone off until an operator activates it in Windows. Capture the session identities at the start of a recording. Preserve the chosen language and the original text by default. The operator may opt into local translation, a browser speech provider or fixed on-device status phrases. Never use speech to approve a pending review.

Keep a local command grammar for direct requests. Resolve at most eight ordered steps. Parse and validate the entire sequence before dispatch. A single scroll, check, inspection or tab change can still run directly. An ordered sequence, a translated request or a model proposal gets a review. Show each target, scope, origin and collection limit. Review navigation and labeled input at their point of execution. A different returned page requires fresh approval before the next action there. Reuse the existing generation, revision, ownership and observation guards, including a control check immediately before dispatch. Only scrolling, inspection, text checks, waiting and collection can target a group.

Saved profile operations are a separate path. A person can select a named connection, launch a profile or start a saved collection recipe. Resolve names uniquely, even across inventory pages. Show the actual assignment or task, then require manual confirmation. Use the reviewed profile update time and current proxy revision alongside the selected proxy guard or task revision. The service verifies these values under the lifecycle lock. A dynamic assignment cannot silently clear a required exit IP. The provider determines routing.

The optional assistant translates a natural-language browser goal to proposals. It receives only operator text, a language tag and window numbers by default. A separate opt-in includes reviewed labels of eligible controls in the selected main document. Treat labels as untrusted data. Direct HTTP planning uses a literal loopback endpoint. The optional Freefall adapter runs only a text provider in isolated Python with one request on standard input. Explicit hosted configuration requires an extra review before transmission. Neither route has an executor, a workspace credential, a microphone or a screen stream. Only the trusted UI can turn validated suggestions into reviewed actions. A model cannot produce executable management instructions.

## Consequences

Aperture can process browser workflows in different languages while keeping existing policy decisions in the workspace. Work across windows is ordered, never atomic. Cancellation stops subsequent actions and preserves known collection receipts. An already queued Run has a separate lifecycle. A proposal can omit work or identify the wrong control even when every step is valid. Operators must check the preview. Recognition, model performance, local voice availability and hosted data handling depend on the selected components.

See the [operator guide](../windows.md) and [voice workflows](../voice-workflows.md).
