# ADR 0008 – Direct commands to live sessions

Status accepted on 2026-12-26. [ADR 0010](0010-reviewed-voice-workflows.md) extends group operations, speech and control review.

## Context

A person needs to watch several active browsers and address a particular one by voice. Sessions can close, tabs can navigate and ownership can change while speech is being recognized. A queue of preview captures can also compete with real browsing.

## Decision

The trusted Windows view assigns presentation numbers to live session IDs. A preview is a noninteractive image fetched on demand. Two requests may run concurrently. The UI suspends hidden views and backs off after errors. It never embeds an untrusted web page inside the trusted application.

The command box parses a bounded grammar shared by final speech and keyboard input. Shortcuts stay in this view. A typed command binds at submission. A recording retains its original session mapping. Before dispatch, the UI checks eligibility, the current tab and revision. The workspace rechecks the session generation and document under the input lock. A top-level same-document navigation also advances the revision. For labeled input, the latest confirmed observation supplies a snapshot ID. The runtime uses that cached observation to check the control again before input, including after focus and pointer entry. Expired evidence requires a fresh review. Existing origin, reference, lease and write policies remain authoritative.

A local recognizer receives one bounded recording through a pipe. Only a launch-time environment can select its binary and model. Browser recognition requires explicit selection and consent. Speech endpoints reject agent credentials. No background listener, automatic cloud fallback or speech-based approval of a review is provided.

## Consequences

A person must confirm navigation, labeled clicks, field replacement and collection. Only scrolling and collection support groups. Group work is ordered and can finish partially. Credentials and recorded audio are outside the UI preference store. Operators can cancel pending work but cannot undo an already dispatched action. Agents can use a matching [target guard](../reference/commands.md#guard-a-delayed-action-or-collection) without microphone access. See the [operator guide](../windows.md).
