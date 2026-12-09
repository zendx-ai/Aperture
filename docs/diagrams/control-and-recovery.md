# Control and recovery

Read this when deciding who can act, what Stop retains, or how to handle a write with missing confirmation. Fields and commands are in the [command reference](../reference/commands.md); remedies are in [Troubleshooting](../TROUBLESHOOTING.md). These diagrams describe source contracts reviewed on 2026-10-23. Historical test references retain their original evidence scope; this documentation review did not execute runtime checks.

## Profile and session lifetime

A Profile holds identity configuration and private website files. A Session is one running browser using that profile. Starting a saved profile creates a new session ID; it does not revive the previous process or lease.

```mermaid
flowchart TD
  P["Inactive Profile"] -->|"Start; reserve profile and capacity"| S["Session: starting"]
  Q["Quick start"] -->|"Create disposable identity"| S
  S -->|"Engine launched"| R["Session: running"]
  S -->|"Launch failed"| C["Crashed; cleanup attempted"]
  R -->|"Stop or agent idle expiry"| X["Revoke input; cleanup pending"]
  R -->|"Browser lost or controller restart"| C
  X -->|"Cleanup fails"| C
  C -->|"Cleanup unconfirmed: retain reservation"| X
  X -->|"Cleanup succeeds"| T["Session: stopped"]
  C -->|"Cleanup succeeds"| I["Crashed session retained as history"]
  T -->|"Saved profile"| P
  I -->|"Saved profile"| P
  T -->|"Quick"| D["Remove quick Profile and website files"]
  I -->|"Restart recovery of quick session"| D
```

Only one starting/running session can use a profile. Incomplete cleanup also reserves the profile and consumes fleet capacity. Editing, duplication, deletion and checkpoint creation require an inactive profile. A failed Stop is a reason to retry cleanup, not to bypass the reservation.

Saved profiles retain files after Stop. Quick sessions remove their disposable identity and files when cleanup succeeds unless explicitly saved first. Collections, saved artifacts and operation history are separate records. Duplicating a profile copies configuration with a new seed; checkpoint restore copies verified saved files into a new persistent profile. Both disable unattended writes on the new profile.

Source: [session start/stop](../../internal/workspace/sessions.go), [profile lifecycle](../../internal/workspace/profiles.go), [restart recovery](../../internal/workspace/recovery.go), [checkpoints](../../internal/workspace/checkpoints.go). Public tests: `TestCleanupReservationAndQuickDisposal`, `TestConcurrentFleetReservation` and `TestProposalDedupResearchExportAndCheckpoint` in [workspace_test.go](../../internal/workspace/workspace_test.go).

## Controller and lease lifetime

An agent needs a Lease to send mediated input. The Lease binds the session, authenticated client, generation and private token. Observing, taking a screenshot and verifying a proposal do not require ownership; collecting does. This permits inspection while a person controls the browser.

```mermaid
stateDiagram-v2
  state "Human controls the session" as Human
  state "Agent owns a current Lease" as Agent
  state "Released; no owner" as Available
  state "Attention; no agent input" as Attention
  [*] --> Human: Human starts session
  [*] --> Agent: Agent starts session and receives Lease
  Available --> Agent: Agent acquires with matching client
  Agent --> Human: Human takes over
  Attention --> Human: Human resumes or takes over
  Available --> Human: Human takes over
  Human --> Agent: Eligible return with new generation
  Human --> Available: Human releases
  Agent --> Available: Owner releases with current Lease
  Agent --> Attention: Owner requests attention
  Human --> Attention: Human requests attention
  Attention --> Available: Human releases
  Human --> [*]: Human stops
  Agent --> [*]: Owner or human stops
  Attention --> [*]: Human stops
  Available --> [*]: Human stops
```

Control changes increment the generation and clear the old token hash. Takeover and attention also cancel in-flight input; queued work rechecks its grant before dispatch. Input that already began can still have affected the page, so inspect after interruption. Raw out-of-band browser or CDP access is outside these mediated ownership rules.

Input pacing can be overridden for the current grant with `session.pacing` or selected at start/acquisition. The change applies between actions. Takeover, release, attention, stop and restart clear that override to `rules`, which follows the most specific website rule and then the profile default. A new controller chooses its own override. See [InputMode](../reference/commands.md#inputmode-and-effective-pacing) and the [pacing coordinator](../../internal/workspace/pacing.go).

Acquisition fails while a controller owns the session or attention blocks it. A person may resume human control or return eligible interrupted work to its agent. Return-to-agent records recovery notes and advances the generation; the agent recovers a new grant with its original credential/client. The old lease never becomes valid again. Run attention uses its own epoch and attention identity through `run.resume`.

Idle cleanup stops running sessions in agent control after the configured idle interval. It preserves human and attention sessions. Set `idleTimeoutMinutes` to zero in Settings to disable it. A disconnected agent is not an automatic control transfer.

Source: [control coordinator](../../internal/workspace/control.go), [idle cleanup and state](../../internal/workspace/state.go), [private client grants](../../internal/agent/client.go). Public tests: `TestProfileLeaseAndEncryptedRestart`, `TestTakeoverCancelsInFlightAndStaleQueuedInput` in [workspace_test.go](../../internal/workspace/workspace_test.go), and `TestConcurrentAcquireHasOneWinner` in [review_test.go](../../internal/workspace/review_test.go).

## Proposal and receipt states

A Proposal records one declared browser action, its destination and the condition that would confirm it. Its paired operation receipt records progress. A successful click alone is not publication evidence.

```mermaid
stateDiagram-v2
  [*] --> pending: Prepare under current control
  pending --> rejected: Human rejects before dispatch
  rejected --> rejected: Repeated rejection
  pending --> executing: Human approval or allowed agent dispatch
  executing --> failed: A pre-dispatch check fails
  executing --> confirmed: Dispatch and requested condition observed
  executing --> uncertain: Dispatch began with outcome unverified
  executing --> uncertain: Controller restarts before receipt completion
  pending --> uncertain: Restart finds inconsistent proposal receipt
  uncertain --> confirmed: Verify observes original condition
  uncertain --> uncertain: Verify finds no confirmation
```

Approval first requires the human to control the original running session. The dispatcher then checks the original page ID, document revision, address and full editable-field digest. The requested confirmation must be absent before dispatch. If these checks fail after execution preparation, the proposal becomes `failed` without input dispatch. Fix the cause, inspect the current draft and prepare a new proposal.

A human can reject a pending proposal without taking control. Rejection records `rejected` with a `failed` receipt and dispatches nothing. Once execution has begun, rejection cannot undo the action. Repeated approval of any non-pending proposal returns its saved state without replay.

| Proposal state | Paired operation state | Meaning |
| --- | --- | --- |
| `pending` | `waiting` | Prepared and awaiting the dispatch decision. |
| `executing` | `running` | The controller is validating or dispatching this intent. |
| `rejected` | `failed` | A person declined it before dispatch. |
| `failed` | `failed` | Pre-dispatch validation failed; prepare a fresh intent after inspection. |
| `uncertain` | `uncertain` | The controller cannot establish the final outcome. A website write may already exist. |
| `confirmed` | `succeeded` | The requested observable condition was found. Its specificity determines what this proves. |

On restart, interrupted executing proposals and inconsistent pending receipts become uncertain. Consistent pending/waiting records remain pending; their old session is no longer a valid live target, so review the current page and prepare a fresh proposal instead of assuming the previous draft survived unchanged. Interrupted ordinary action receipts also become uncertain. Recovery does not submit them again.

For an uncertain proposal:

1. Open its original saved profile if necessary. Complete any pending cleanup first.
2. Inspect the destination and select the page containing the receipt. Reconciliation uses the original live session, or another live session of that same profile.
3. Run `proposal.verify`. It evaluates the original verification condition without the submission action. A match changes both proposal and receipt to confirmed/succeeded; no match leaves uncertainty intact.
4. Decide what to do only after inspecting the evidence. A fresh request ID creates a new intent and may cause another website write.

Stable request IDs suppress duplicate local dispatch for identical `session.act` and `proposal.create` requests. They do not provide exactly-once third-party transactions. Failed or uncertain responses must be interpreted from stored evidence, not inferred from HTTP success, a click animation or elapsed time.

Source: [proposal dispatch/reconciliation](../../internal/workspace/proposals.go), [request deduplication](../../internal/workspace/sessions.go), [restart reconciliation](../../internal/workspace/recovery.go). Public tests: `TestProposalDedupResearchExportAndCheckpoint`, `TestProposalReceiptCrashRecovery` and `TestConcurrentApprovalAndRejectionKeepReceiptConsistent` in [workspace_test.go](../../internal/workspace/workspace_test.go). Dated execution evidence belongs in [Validation](../VALIDATION.md).

## External attachment and restart

```mermaid
stateDiagram-v2
  state "Mediated control" as Mediated
  state "Exclusive external control" as External
  state "Attention and inspection" as Inspect
  Mediated --> External: Authorized attach with private ticket
  External --> Inspect: Disconnect, detach or takeover
  Inspect --> Mediated: Authorized resume with new generation
  External --> Inspect: Workspace restart reconciliation
```

An external attachment excludes mediated input. The program can act without Proposals, so its effects need inspection after interruption. A ticket and a durable local grant are private authority, not exportable public session metadata. Persisted grants are keyed by credential and client and protected by an owner lock; they cannot recover revoked credentials, crashed browser processes or uncertain writes. See [external control](../../internal/workspace/external.go), [grant recovery](../../internal/workspace/control.go) and [private grants](../../internal/agent/grants.go).

The [attention inbox](../../internal/workspace/attention.go) combines blocked sessions, pending proposals, uncertain outcomes and waiting Runs. It exposes actions according to the viewer's authority and item revision. Resolving one item does not silently confirm unrelated operations. Completed download artifacts survive independently; unfinished downloads become interrupted during [restart recovery](../../internal/workspace/downloads.go).
