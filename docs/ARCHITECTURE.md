# Architecture

Read the [domain glossary](../CONTEXT.md) for terminology and [control and recovery diagrams](diagrams/control-and-recovery.md) for the state transitions. The [interactive write explorer](explainers/write-outcomes.html) illustrates dispatch and verification from an operator's view.

The trusted Wails 3/React desktop window loads the local Go HTTP service. The HTTP, CLI and MCP adapters call one Go `Workspace` command interface. That module owns durable profiles, lifecycle reservations, control grants, declared-write journaling, collections, artifacts and checkpoints. `BrowserRuntime` owns separate browser processes, page references, input, extraction, metrics and capture. The desktop webview is never the website-facing browser.

The Go domain package defines the command/action tagged unions, results and browser interface. The workspace validates accepted fields and bounds before applying lifecycle or authorization rules. TypeScript types are the React client's representation of the same HTTP contract. Current and unresolved work stays visible when completed history is capped; compact agent output retains the newest records and discloses omitted uncertain operations.

```mermaid
flowchart LR
  Human[Wails desktop or local web UI] --> API[Go loopback HTTP service]
  Agent[Agent via CLI or stdio MCP] --> API
  API --> Workspace[Go workspace coordinator]
  Workspace --> Store[(SQLite and private files)]
  Workspace --> Runtime[Browser runtime]
  Runtime --> Native[Maintained native Chrome or explicit testing policy]
  Runtime --> Canvas[Native Chromium with Canvas text variation]
  Runtime --> Worker[Fingerprint Chromium in Docker]
  Native --> Web[Untrusted websites]
  Canvas --> Web
  Worker --> Web
```

## Ownership and persistence

An exclusive transaction in a dedicated SQLite lock database enforces one process per workspace; OS process exit releases it. Ordinary state lives in a separate SQLite database. Profile launch reservations prevent concurrent launches. Active profiles cannot change identity configuration or be duplicated. Quick profile directories are removed only as part of their stop lifecycle.

Control uses a token, owner and monotonic generation. Takeover revokes the previous generation, aborts input and drains queued work before subsequent human input proceeds. Low-level external access outside this coordinator is outside its ownership guarantees.

The private Session control module makes acquisition, generation changes and cancellation registration atomic. Its short control lock is separate from the queue that serializes browser work, so takeover can cancel an active action. Workspace shutdown cancels and drains public calls before closing SQLite or clearing the encryption key.

An operation is recorded before execution. Declared writes keep request identity, an intent hash, page snapshot and confirmation condition. Restart turns unfinished dispatches into uncertainty. The coordinator does not automatically replay them. A confirmation condition supports read-back; it cannot make an arbitrary website transactional.

Checkpoints copy stopped profile files and metadata with integrity/coverage manifests, then restore into a new destination. Collected records and artifacts have an independent lifecycle from browser processes.

Collection appends reload the latest saved records after capture and merge under one commit lock. Artifact metadata and its file path commit together. Checkpoint comparison is independent of manifest file order, preserving valid checkpoints from the earlier controller.

Tasks add immutable configuration revisions and Runs under the same Workspace authority. A private worker owns an explicit Run generation and a Session lease; cancellation and restart fence stale callbacks. Page batches, cursors and evidence commit durably, and records/events use bounded cursor queries. A typed `portal-collect@1` recipe supports configured fields, bindings, pagination and one detail level. [ADR 0003](adr/0003-durable-task-runs.md) records the trade-off; the [Tasks guide](tasks.md) explains operator behavior.

## Run coordination and locks

The Workspace owns Run admission, epochs, persisted transitions and result packets. Each worker owns its active clock and executes the recipe through Session control. `BrowserRuntime` owns browser processes, page state and input; it does not decide Run outcomes. A page commit retains both the Run epoch fence and the Session generation check in the same protected transition. Records, page evidence, progress, cursor and event commit in one SQLite transaction. Request receipts share the transaction for their mutation.

When locks nest, the Session queue precedes `runMu`; `runMu` precedes either `lifecycleMu` or `controlMu`; those locks precede `mu`. `runMu` protects the worker map and clocks and serializes Run read-modify-write operations and Task request replay/commit. `lifecycleMu` protects Profile lifecycle admission, `controlMu` protects Session grants, and `mu` protects the smaller in-memory registries. Takeover releases `controlMu` before waiting for `runMu`. Helpers ending in `Locked` require their caller to hold the named operation's lock.

Browser work and artifact streaming do not hold `runMu`. Profile deletion checks Runs, takes lifecycle protection and reserves the Profile before releasing `runMu`; Run enqueue rejects that reservation. Run reads and comparisons retain `runMu` so metadata and the compared record sets remain consistent with page commits.

Run export snapshots stored metadata, its public projection and a record watermark under `runMu`. It streams and syncs a private temporary file outside that lock. Before publication, it rechecks cancellation, request replay, the export cache, stored metadata and the record watermark under `runMu`. A conflict returns 409 and discards staging. An explicitly empty snapshot remains empty. Artifact metadata/path, Run artifact references, export cache and request receipt commit together; a recovery intent names uncommitted files for cleanup after failure or restart. Screenshot and collection artifact persistence retain their separate path.

Store opening checks the schema version before schema or journal changes and initializes ordinary and Run tables in one transaction. A newer schema is refused. Active-Run queries retain terminal Runs with pending cleanup, and their terminal status set comes from the domain type.

## Runtime boundaries

Native Chromium uses its real host identity. The fingerprint worker starts a pinned Linux binary under a bounded local container with stable profile configuration. Its selected seed does not imply full device simulation. The known canvas and software-rendering limitations are in the engine notice.

New native Chrome profiles prefer the installed regular browser and an explicit security-preserving launch configuration. Testing builds remain testing-only; custom and experimental engines retain their actual qualification. Private profile policy records the engine family and credential compatibility. Unrecorded legacy state requires explicit review and a checkpoint before opening; the runtime does not silently migrate it between browser families or keychains. Launch intent is journaled before spawning, and reconciliation proves process identity before cleanup.

The explicit `native-fingerprint` choice uses a separately built native Chromium engine. Its seed shifts supported Canvas text rasterization by less than a quarter of a backing pixel per axis; native TextMetrics, readback, encoding and WebGL remain intact. The browser exposes its actual host identity and graphics. [ADR 0002](adr/0002-native-canvas-rendering.md) explains the limited surface and the decision to preserve existing Linux profiles.

Native Canvas builds are installed under the private data directory using a source/patch receipt and a whole-app SHA-256 manifest, including the macOS framework. Installation verifies every recorded file and rejects escaping links or extra files. These are local integrity records, not publisher signatures. Launch verifies the selected build again and pins its digest inside the profile. A later installation changes the default for new profiles; existing pins and checkpoint-restored pins keep selecting their build. A missing or invalid pinned build produces an error instead of launching another browser. Checkpoints contain the pin and browser state; engine binaries remain separately installed.

Workspace and compact agent responses include `profileEngines` overrides for saved native Canvas profiles. Global engine status describes the default for new profiles. A healthy pinned profile remains available when that default is missing; a broken pin cannot fall back to the default. Inspection checks metadata and shares checks for the same build within each state response. It does not create pins; launch performs the full bundle verification.


Optional worker discovery refreshes in the background. Ordinary State reads return cached capability status, including an explicit initial checking state, while Launch validates the selected engine directly. Installed native executable discovery is cached; launch still checks its digest.

State overlays live browser metadata on a fresh durable snapshot without rewriting Session rows on every poll. Public projection redacts typed copies instead of repeatedly serializing the whole library. The current interface still returns collection detail; paging that detail is a future contract change rather than an undocumented truncation.

An observation references a specific page/document revision. Extraction captures record text and source information together. The runtime invalidates references on navigation and bounds reference retention. User input supports immediate or paced operation; pacing is independent from profile identity.

Public URL projection removes authority credentials both at runtime emission and at the workspace's returned data. Private approval digests retain the raw runtime address and full draft digest, checked against page/revision races. Projection does not rewrite private persisted addresses or existing artifact bytes. Collection records retain their original query provenance; old unrecorded context remains unknown rather than being inferred from timestamps.

Capture writes real PNG/WebM files. Recording is optional, bounded and advertises availability only when its encoder can execute. Metrics disclose process RSS summation and unavailable values; shared memory may be counted more than once.

## Extension points

`BrowserRuntime` is the engine boundary. `ChallengeProvider` reserves capabilities, submit/status/cancel for later optional integrations. Manual attention/resume is implemented now. A future provider must retain control ownership, bounded cost/time, cancellation and destination verification. Provider success must never auto-replay an uncertain original operation.

The local API is intended for the workspace owner. Host and origin checks protect browser access. Managed browsers can load the service origin, so the human cookie is issued only to a window opened with the launch URL's per-process bootstrap secret; the trusted UI has no Node integration and target sites run separately. A same-user local process is trusted equally with the operator. Profile browser storage is not fully encrypted, and the development fingerprint worker still requires a production sandbox/distribution review. Wails 3 remains a beta dependency; [ADR 0001](adr/0001-wails-go-runtime.md) records the platform choice.
