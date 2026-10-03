# Architecture

The trusted Electron/React workspace and HTTP/CLI/MCP adapters call one `Workspace` command interface. That module owns durable profiles, lifecycle reservations, control grants, declared-write journaling, collections, artifacts and checkpoints. `BrowserRuntime` owns actual browser processes, page references, input, extraction, metrics and capture.

The shared command module owns structural schemas and accepted bounds for every adapter and the workspace itself. Input types derive from the schemas; lightweight constants supply UI constraints. Semantic authorization, profile policy and lifecycle checks stay inside Workspace. Shared history predicates distinguish current/unresolved work from capped completed history, with an explicit disclosed uncertainty budget for compact agent output.

```mermaid
flowchart LR
  Human[Desktop or local web UI] --> API[Loopback HTTP service]
  Agent[Agent via CLI or stdio MCP] --> API
  API --> Workspace[Durable workspace coordinator]
  Workspace --> Store[(SQLite and private files)]
  Workspace --> Runtime[Browser runtime]
  Runtime --> Native[Native Chromium]
  Runtime --> Worker[Fingerprint Chromium in Docker]
  Native --> Web[Untrusted websites]
  Worker --> Web
```

## Ownership and persistence

An exclusive transaction in a dedicated SQLite lock database enforces one process per workspace; OS process exit releases it. Ordinary state lives in a separate SQLite database. Profile launch reservations prevent concurrent launches. Active profiles cannot change identity configuration or be duplicated. Quick profile directories are removed only as part of their stop lifecycle.

Control uses a token, owner and monotonic generation. Takeover revokes the previous generation, aborts input and drains queued work before subsequent human input proceeds. Low-level external access outside this coordinator is outside its ownership guarantees.

An operation is recorded before execution. Declared writes keep request identity, an intent hash, page snapshot and confirmation condition. Restart turns unfinished dispatches into uncertainty. The coordinator does not automatically replay them. A confirmation condition supports read-back; it cannot make an arbitrary website transactional.

Checkpoints copy stopped profile files and metadata with integrity/coverage manifests, then restore into a new destination. Collected records and artifacts have an independent lifecycle from browser processes.

## Runtime boundaries

Native Chromium uses its real host identity. The fingerprint worker starts a pinned Linux binary under a bounded local container with stable profile configuration. Its selected seed does not imply full device simulation. The known canvas and software-rendering limitations are in the engine notice.

An observation references a specific page/document revision. Extraction captures record text and source information together. The runtime invalidates references on navigation and bounds reference retention. User input supports immediate or paced operation; pacing is independent from profile identity.

Public URL projection removes authority credentials both at runtime emission and at the workspace's returned data. Private approval digests retain the raw runtime address and full draft digest, checked against page/revision races. Projection does not rewrite private persisted addresses or existing artifact bytes. Collection records retain their original query provenance; old unrecorded context remains unknown rather than being inferred from timestamps.

Capture writes real PNG/WebM files. Recording is optional, bounded and advertises availability only when its encoder can execute. Metrics disclose process RSS summation and unavailable values; shared memory may be counted more than once.

## Extension points

`BrowserRuntime` is the engine boundary. `ChallengeProvider` reserves capabilities, submit/status/cancel for later optional integrations. Manual attention/resume is implemented now. A future provider must retain control ownership, bounded cost/time, cancellation and destination verification. Provider success must never auto-replay an uncertain original operation.

The local API is intended for the workspace owner. Host and origin checks protect browser access; the trusted UI has no Node integration and target sites run separately. A same-user local process is trusted equally with the operator. Profile browser storage is not fully encrypted, and the development fingerprint worker still requires a production sandbox/distribution review.
