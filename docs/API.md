# Local API and agent contract

The default endpoint is `http://127.0.0.1:4318`. Use `Authorization: Bearer <token>` and a stable `X-Aperture-Client` name. Copy the token explicitly from Connections or read the private `agent-token` file as the workspace owner. Do not place tokens in shared documents or command output.

Use the [complete command reference](reference/commands.md) for exact fields, defaults and human-only restrictions. The [control and recovery diagrams](diagrams/control-and-recovery.md) explain ownership and uncertain outcomes; [Troubleshooting](TROUBLESHOOTING.md) maps failures to the next action.

## HTTP

[Website account labels](reference/commands.md#website-accounts) use `account.find`, `account.list`, `account.save` and `account.remove` through `POST /api/command`. Keep lookup input in the request body. General workspace state omits labels. The read-scoped exact lookup returns profile references and platform names. Listing or modifying labels requires an administrator or the trusted desktop.

Read-only commands such as `task.list` and `run.records` accept `omitState: true` when only their result is needed. If a caller cancels a workspace read, a response that still reaches the caller can report HTTP 408 with `STATE_INTERRUPTED`. Request the current view again. A canceled write may already have taken effect. Check its outcome before retrying.

The trusted Windows view can use [local speech](windows.md#local-speech). `POST /api/voice/transcribe` accepts one `language` query parameter (English by default), such as `zh`, `es-MX` or `auto`. Optional `translate=true` requests local translation to English. Send `Content-Type: audio/wav`, a 44-byte RIFF/WAVE PCM header and up to 20 seconds of mono 16 kHz signed 16-bit little-endian audio. It returns `{"text":"..."}`. The controller accepts this request only with a human UI session. A busy recognizer returns 409. A configured `APERTURE_VOICE_LARGE_MODEL` handles original-language recognition for additional languages and automatic detection. The primary model handles English, Mandarin and local translation. Unsupported input, missing configuration and recognizer errors are surfaced separately. Transcription never performs a browser action.

Use an [expected target](reference/commands.md#guard-a-delayed-action-or-collection) on `session.act`, `session.rows` or `session.extract` to reject changed sessions, active tabs and document revisions.

| Route | Result |
| --- | --- |
| `GET /api/health` | Service version and readiness; no authentication required |
| `GET /api/bootstrap` | Establish the local human UI cookie after Host/Origin checks; the app calls this during startup |
| `GET /api/whoami` | This token’s `{credentialId, name, scope, client, clientNote}`; `client` is caller-supplied |
| `GET /api/voice` | Human UI only. Returns recognition configuration, available local language codes and planner status. A configured planner exposes its model name and hosted flag. The optional `largeModel` and `largeUnavailable` flags describe the second local recognizer model. No executable path or credential is returned. |
| `POST /api/voice/plan` | Human UI only. Accepts JSON with `request`, `language`, `selected` and `windows`. Optional `controls` contains up to 24 separately reviewed labels. A hosted adapter also requires `confirmedProvider` matching its model name. Returns `message` and zero to eight proposed `steps`. No commands are dispatched by this endpoint. See [voice workflows](voice-workflows.md). |
| `POST /api/voice/transcribe?language=en` | Human UI only. Accepts one canonical PCM WAV recording and returns text. See [Windows and voice](windows.md). |
| `GET /api/state/capacity` | Current limit, active and reserved sessions, available slots and controller-specific holder summaries without runtime inspection |
| `GET /api/state` | Profiles, engines, sessions, collection summaries, proposals, bounded operation history, artifacts, checkpoints and settings |
| `GET /api/events` | Server-Sent Events stream for committed workspace changes (`Last-Event-ID`, bounded queue, 15s heartbeat, up to 8 streams/credential; `read` scope) |
| `POST /api/command` | One typed workspace command returning `data` and an optional `state` summary. |
| `GET /api/sessions/:id/preview.jpg?overview=1` | Human-only live image with `X-Aperture-Page-Id` and `X-Aperture-Page-Revision`. Check both against current session state. The desktop viewer also supplies `page`, `rev` and `generation` together to reject a stale target before displaying the image. Overview images have no coordinate-picking receipt. |
| `GET /api/sessions/:id/preview.jpg` | Current page image. Read the response MIME type. Requires `read` authority, like observation |
| `GET /api/sessions/:id/screencast` | WebSocket interactive screencast for human-controlled worker sessions (`human` UI cookie only; admin tokens rejected; single viewer; serialized fenced input) |
| `GET /api/artifacts/:id/file` | Stored kind determines authority: ordinary outputs read, checkpoint/cookie/archive payloads admin, unknown kinds rejected; supports byte ranges for video seeking |
| `POST /api/uploads` | Multipart field `file`, up to 20 MiB; returns `fileId`, byte count and SHA-256 for an exact file binding or upload action |
| `POST /api/connection/reveal-token` | Human-only explicit token reveal for connection setup; keep the returned credential private |
| `GET /api/connection` | Human-only connection configuration and quoted `setup.chromium` / `setup.fingerprint` shell commands for this workspace |
| `GET /api/connection/tokens/clients` | Human-only list of connected client instances and private file locations; no secrets |
| `POST /api/connection/tokens/clients` | Human-only creation or reuse of a scoped client token file and its client-specific configuration |
| `GET /api/connection/tokens` | Human-only credential metadata; no token values |
| `POST /api/connection/tokens` | Human-only named token creation with `{name, scope}`; returns the secret once |
| `POST /api/connection/tokens/:id/rotate` | Human-only credential rotation and control revocation; managed client files are replaced privately |
| `POST /api/connection/tokens/:id/revoke` | Human-only revocation, draining mediated control and removing that credential's files |
| `GET /api/diagnostics/preview` | Human-only allowlisted build/count/engine metadata |
| `POST /api/diagnostics/export` | Human-only export of that diagnostic schema as JSON |
| `POST /api/open-external` | Desktop-only, human-only opening of `{ "url": "https://…" }` in the system browser; HTTP(S) without embedded credentials |

The Go [domain types](../internal/domain/domain.go), [tagged command contract](../internal/domain/commands.go) and [workspace command interface](../internal/workspace/commands.go) are authoritative; [`src/shared/types.ts`](../src/shared/types.ts) provides React client types. HTTP, CLI, MCP and direct workspace calls use the same structural contract, including rejection of fields belonging to another command/action. Errors have `{ "error": { "code": "…", "message": "…", "details": "optional field paths" } }`. Failed/uncertain commands must be inspected before a retry, especially after a timeout.

Open-external and practice-note request bodies must contain one JSON value. Unknown fields and trailing JSON return the route's validation error before opening a link or saving a note.

## Choose the operation surface

Aperture supplies a browser workspace and bounded collection execution. An external agent supplies its own planner. HTTP exposes the full tagged command contract; the CLI has [convenience forms plus generic command dispatch](reference/commands.md#cli-operation-map); MCP has a [named tool subset](reference/commands.md#mcp-mapping). A tool's read-only annotation describes its behavior, not its token scope: `aperture_verify_write`, for example, requires run authority.

Use saved profiles for persistent identities, Quick sessions for disposable work, ad hoc collection for one visible bounded capture, and Tasks/Runs for saved recipe configuration, page commits, recovery, comparison and result packets. Neither a captured page nor a successful transport proves complete website coverage or a committed third-party write.

Retention settings, preview, and pruning (`retention.update`, `retention.preview`, `retention.prune`) require `admin` authority, leave scheduled daily pruning disabled by default, protect replay-prevention tombstones, unresolved items, accepted baselines, and transitive bindings/evidence, and require explicit preview confirmation before pruning. Sessions expose an optional `challenge` object (`kind`, `label`, `provider`, `phase`, `attempts`, origins, timestamps and detail) from the built-in capability-based challenge solver (Turnstile, DataDome, Vercel, reCAPTCHA, hCaptcha, AWS WAF, GeeTest and Arkose profiles). `provider` is `built-in` or `byok-llm`; BYOK outcomes also expose `model`. CLI `challenge <session-id>` prints the same object and MCP `aperture_challenge` returns `{sessionId, challenge}`. `aperture cli sessions --mine` and MCP `aperture_workspace` `view: "mine"` include `challenge`. External CAPTCHA providers remain backlog-only.

## Session flow

An active page’s `revision` changes on a navigation or a same-document route update. Its `documentRevision` identifies the last document replacement for that page. Use the page ID and the current `revision` for targeting. The human overview endpoint accepts the optional query parameters `page` (page ID), `rev` (current revision) and `generation` (session generation) together. Missing parts of a supplied target return 400. A mismatched target returns 409. Refresh the workspace before requesting a new frame.

1. Send `{"type":"profile.create","input":{"name":"Research","engine":"chromium","startUrl":"https://example.com"}}`.
2. Send `{"type":"session.start","profileId":"…"}`. For a delayed launch, include [the reviewed profile guard](reference/commands.md#guard-a-delayed-action-or-collection). Agent principals default to headless. Choose `display: "window"` or `"background"` explicitly when supported by the engine. Agent starts return a private lease containing session ID, token, generation and owner.
3. Read with `{"type":"session.observe","sessionId":"…"}`. The observation contains the selected page, document revision, text and bounded actionable references.
4. Act with `{"type":"session.act","sessionId":"…","lease":{…},"requestId":"stable-unique-id","action":{"type":"click","ref":"…","revision":1}}`.
5. Collect with `{"type":"session.extract","sessionId":"…","lease":{…},"input":{"selector":"article","name":"Reading list","limit":50}}`.
6. Stop with `{"type":"session.stop","sessionId":"…","lease":{…}}`. A quick session discards its browser state; saved profiles retain theirs.

HTTP clients hold their own leases. CLI/MCP retain them privately and attach them automatically. Use `session.acquire` to acquire a released session. A human takeover revokes the prior generation; do not reuse its grant. Human/attention sessions stay open during idle expiry. `idleTimeoutMinutes: 0` disables idle expiry for agent sessions too. Agent operations serialize per session; separate profiles may run concurrently within capacity.

To recover after an agent restart, send `{"type":"session.recover","sessionId":"…","requestId":"stable-recovery-id"}` with the original credential and client label. The session must still be running under that agent owner, without attention, external control, cleanup or a Run controller. Recovery fences and drains old input, then atomically saves the new generation, lease hash and sealed reply. Ordinary acquire does not steal this ownership. An identical recovery request returns the same private lease for ten minutes while its grant remains valid. A changed payload returns `request_conflict`; an expired or invalid reply returns `replay_expired` without another rotation.

In the Browser attention banner, **Return to agent** accepts an optional recovery note. The human command is `{"type":"session.resume","sessionId":"…","to":"agent","note":"Signed in"}`. Only attention that interrupted an agent-owned session qualifies, including human takeover to complete the step. It restores that owner and credential with generation + 1 and no lease. The agent obtains its next lease through recover, whose `resumeNotes` include stable IDs and survive a lost reply through sealed replay. Notes remain readable on the session for 24 hours. Omitted `to` keeps human control.

CLI and MCP learn the credential ID through `GET /api/whoami`. Their grants live at `<dataDir>/clients/<credentialId>/<hex-encoded-client>.json`, with mode 0600 in directories with mode 0700. Atomic writes use the sibling `.lock` advisory lock. MCP holds an exclusive `.owner` lock until exit and recovers only sessions for which it saved grants. A CLI holder is given up to five seconds to finish; an MCP holder is refused immediately. Each leased command retries ownership after a conflict. When the workspace is unreachable, MCP stays running and defers ownership and recovery until a leased command. Ineligible saved sessions are dropped without blocking other recoveries; `recoveryNotices` report their outcomes on the next workspace, ordinary command or upload result. Image screenshots currently omit queued recovery notices and resume notes; inspect workspace/control results before requesting an image. Startup prunes stopped sessions. CLI holds that same owner lock for its whole load-request-save transaction, reusing valid grants without rotating them. It cannot borrow a live MCP's grants. A second MCP may read state but its leased tools explain the conflict and recommend a distinct `APERTURE_CLIENT`. State and command authentication rejection purges the matching grant file under its store lock using the rejected request's credential fingerprint; transport failure retains it. On `stale_lease`, the adapter attempts eligible recovery, except for release, Stop and attention requests. A transport failure retries recovery once with the same request ID. The failed action is never retried; its original request and operation IDs remain in the result. MCP recover accepts `requestId`; CLI recover accepts `--request-id ID`. A workspace restart closes its browsers; crashed sessions cannot be recovered as running sessions.

State always includes current/cleanup sessions and unresolved proposals. Collections are summaries with `recordCount` and no `records`. Operations include all `running`, `waiting`, and `uncertain` entries plus the newest 50 settled entries. `operationCount` is the saved total and `operationsOmitted` is the number outside this state. CLI/MCP compaction retains all unresolved proposals and running/waiting operations. It shows the newest 15 uncertain operations and reports `uncertainOperations.total` and `.shown`, Use `operation.list` for complete history. Compact state carries `operationCount` and an `operationsOmitted` count that includes entries removed by compaction.

MCP keeps startup recovery notes pending until the next command for that session. Automatic recovery after `stale_lease` includes `resumeNotes` in the original action's error result. The error still names the original request and operation and states that the action was not retried. Grant files retain each session's highest acknowledged generation, including release and Stop, so a delayed response cannot replace newer control or recreate a released grant.

Actions include navigation, back/forward/reload, new/switch/close page, reference/selector click, fill, type, key press, scroll, pointer input and uploaded file attachment. Reference IDs expire when their frame document changes or its target disappears; a child-frame replacement preserves top-document references. Always re-observe after stale-reference errors. Password, one-time-code and credit-card control values are excluded before search, cache and export. See [observation options](reference/commands.md#observation-options) for filters, frame metadata, diff baselines and artifacts.

For profiles with `interaction: "natural"`, pointer/locator clicks use paced variable-speed paths and typing uses US-QWERTY-aware keyboard timing with Unicode-safe fallback; adding optional `behaviorMode: "human"` activates seeded per-profile kinematics (viewport-edge cursor entry, asymmetric minimum-jerk paths, alternate-hand key rollover, OS wheel/trackpad momentum, non-ASCII IME composition, and safe plain-text typo recovery). Optional `hardwareMode: "same-class"` aligns native CPU concurrency (`<= NumCPU()`) and headless macOS display buckets while leaving physical GPU shader math, audio, and system fonts authentic. See [Natural input](NATURAL_INPUT.md) for editing, cancellation and keyboard-layout limits, and [ADR 0007](adr/0007-hardening-and-same-class-options.md) for detection scope. Long natural text should be split into bounded actions when progress must remain observable within a client's request timeout.

Saved profiles accept neither `mode` nor `disposable`. `session.quick` alone creates a disposable identity. Before stopping it, send `{"type":"profile.keep","profileId":"…","name":"Saved identity","requestId":"keep-unique-id"}` with admin scope. Keep clears `disposable` and changes the name atomically against cleanup. An already saved profile returns `invalid_action`; use `profile.update` to rename it. If Stop wins, Keep returns `profile_not_found`.

Proxy servers accept `scheme://user:pass@host:port`, `user:pass@host:port` and `host:port:user:pass`; an omitted scheme defaults to `http`. Credentials are split into sealed private fields. Conflicting embedded and explicit credentials return `validation_error`. Proxy lines require a valid port from 1 to 65535. In `user:pass@host:port`, the host and port follow the last `@`; in `host:port:user:pass`, the password includes everything after the third colon. If both interpretations are valid, use the URL form to resolve `validation_error`. Invalid lines also return `validation_error`. HTTP, HTTPS, and SOCKS5 (with or without credentials) are accepted uniformly across `chromium`, `persona-chromium`, and the `fingerprint` Linux worker (via host loopback relay or the container-local `aperture-worker-relay` per [ADR 0006](adr/0006-native-proxy-credential-relay.md)); incompatible engine changes on used profiles return the launch policy code.

For a dedicated connection, pass `proxyId` and `expectedProxyIp` in the same `profile.create` or `profile.update` input. A fresh check must match before each browsing launch, including reopen and Task starts. An address requirement is independent of `strictProxy`, which checks a human-accepted country. A mismatch returns `proxy_ip_mismatch` with `error.details.proxyIpMismatch` containing `expected`, `observed` and `checkedAt` for that launch. MCP returns `code` and `proxyIpMismatch` in the error content. These addresses belong to the authorized operator and agent. Keep diagnostic and support logs free of them. If the check cannot be completed, the launch fails with `proxy_ip_check_failed`. A change during a manual `proxy.check` can return `proxy_check_changed`. A successful check command can still report an upstream error in `data.proxy.lastCheck.error`.

To prevent a concurrent edit from redirecting a save, supply the optional `input.proxyGuard` described in [ProfileInput](reference/commands.md#profileinput). The editor sends this automatically. A stale profile assignment, selected revision or supplied observation returns `proxy_changed` before any profile or connection is written. Read the current values and review the change before submitting a new edit.

Use the [provider guide](proxy-pools.md) to distinguish endpoints from exit addresses and the [ProfileInput contract](reference/commands.md#profileinput) to change or remove a requirement. The CLI accepts a single private command on standard input with `aperture cli command -`. Include the required top-level `requestId` for `proxy.create` and `proxy.paste` before dispatch. Both stdin and the serialized HTTP request have a 2 MiB limit. Keep credentials and provider download URLs out of shell arguments and model inputs.

Schema v3 removes legacy profile modes without deleting profiles. Existing databases first receive a verified SQLite online backup at `workspace.sqlite.pre-v3`, mode `0600`; each attempt uses the next free numbered suffix when that name exists, without replacing earlier backups. Database, WAL, SHM and lock files use `0600`. Schema v4 moves operation documents into `operations(id, created_at, status, session_id, data)`, with creation-time/ID and status indexes, and adds an index for collection summaries. Before v4, the workspace verifies a WAL-consistent `workspace.sqlite.pre-v4` backup, mode `0600`, with the next free numbered suffix on another migration attempt. Earlier backups are preserved. Each backup is verified and synced as a temporary file before publication; leftover temporary files do not block startup. Each migration commits the data and schema version together. Version 5 moves saved proxy connections into independent documents. [Restore instructions](TROUBLESHOOTING.md#restore-a-migration-backup) require the matching application version and workspace key.

Schema v6 adds a partial index on proxy creation time and ID. Its reader version prevents an older controller from silently ignoring a required exit address. An upgrade preserves the v5 database in a verified, owner-only `workspace.sqlite.pre-v6` backup, using the next numbered suffix if necessary. Fresh workspaces start at v6. See [the migration decision](adr/0009-fixed-proxy-exit.md) before downgrading.

## Writes and recovery

Prepare consequential actions through `proposal.create`:

```json
{
  "type": "proposal.create",
  "sessionId": "SESSION_ID",
  "title": "Publish the reviewed practice note",
  "requestId": "one-stable-id-for-this-intent",
  "action": { "type": "click", "selector": "#publish" },
  "verification": { "selector": "#confirmation", "text": "Published", "timeoutMs": 5000 },
  "lease": { "sessionId": "SESSION_ID", "token": "PRIVATE", "owner": "my-agent", "generation": 1 }
}
```

The selectors above belong to the local practice site. Fill its title and content first, as shown in the [practice guide](guide.md). For another site, choose selectors and confirmation text from an actual observation. By default a human reviews the proposal in Activity. An explicit profile setting allows unattended declared writes. Approval validates the original page, document and editable-field snapshot. A pre-existing confirmation cannot prove a new write.

A committed command can return success without a state summary when the summary read fails. Keep the returned receipt and refresh with `GET /api/state`. Never repeat a write just to refresh a view.

`session.act` success data contains `operationId` and the original Session snapshot; failures identify `error.operationId`. `session.batch` executes 1–20 actions sequentially under one control grant and returns `data.batch: {completed, total}` alongside `operationId` (and optional trailing `observation`); partial failures preserve `data.batch` and `error.operationId` across HTTP, CLI and MCP. All `/api/command` envelopes accept `omitState?: boolean` (set automatically by CLI and MCP) to skip full workspace state enumeration while still refreshing `data.session` for session-returning commands. Replaying an identical request with the same ID and principal returns the original success data or error code, message and HTTP status, without dispatching again (stored `act-outcome` rows omit trailing observation text/element values from persistent storage). While it is running, replay returns `409 request_in_progress`. After a receipt write failure ends the attempt, replay returns `409 operation_uncertain` with the operation ID. Acts without `requestId` retain operation history without a replay snapshot. CLI and MCP errors retain the operation ID. IDs retain workspace-wide replay prevention. This reads the first outcome; inspect it before preparing another action.

Pre-dispatch rejection records `failed`, including a closed page/session, a stale reference identified as pre-dispatch, missing or ambiguous target, invalid action, invalid upload file or navigation URL, or failed control check. An unconfirmed post-dispatch effect records `uncertain`. Without runtime dispatch tracking, ambiguous stale-document and cancellation errors conservatively stay `uncertain`; the real browser now supplies dispatch tracking for action failures. Observe, screenshot, record and preview use the same error codes and statuses as act: listed runtime codes use their table status, such as `page_closed` at 409, and other coded browser errors use 400. Uncoded internal errors return `500 internal_error` with a generic message and detail only in the server log. Text truncation preserves UTF-8 rune boundaries and removes trailing combining marks only when the cut splits their run. Complete combining sequences at the cut are kept.

Clean failed launches and crashes settle as `stopped` with `failureReason`, separate from live attention. Restart preserves `failureReason`, `stoppedAt` and generation. Failure reasons record launch or crash failures; a successful Stop retry does not retain cleanup attention text as a failure reason. Unconfirmed cleanup retains its reservation and Stop retry. Scoped Task Run launch does not change the saved profile's Start URL.

Identical proposal request IDs return the prior local operation. Reusing an ID for a different command conflicts. A timeout or interrupted dispatch may be **uncertain**, even when the website actually committed. `proposal.verify` checks evidence without submitting again. A replacement live session of the same profile can reconcile an uncertain proposal. Failed/pre-dispatch proposals require a fresh reviewed intent after the cause is fixed.

The UI keeps command requests open until they settle. After 30 seconds their pending controls show "Still working". Read requests may time out. A launch rejected for invalid browser preferences keeps the actionable instruction to repair the profile's `Default/Preferences`; the server log records the underlying cause without the workspace path.

## Open a link in a saved profile

Send `{"type":"profile.open","profileId":"…","url":"https://example.test/record","requestId":"record-open-1","lease":{…}}`. Omit `lease` for the human UI or an unowned eligible session. The command opens one new tab in the running session, validates control and allowed origins, and returns `data.session` and `data.operationId`. An acquired agent lease remains in the private sealed reply even when the open fails. An HTTP error can include private `data.lease`; retain it without logging it. CLI/MCP retain that error-carried grant for later calls. Inspect the original operation and page before further input; grant retention does not establish that opening succeeded. CLI `open <profile-id> <url> [--request-id ID]` and MCP `aperture_open {profileId, url, requestId?}` retain the grant and attach it for later calls.

Identical replay returns the first receipt and opens no tab; a changed URL or profile returns `request_conflict`. A stopped profile returns `profile_stopped`. Start it explicitly, then use a new open request ID. Conflicts include `control_busy`, `in_attention`, `externally_controlled`, `run_busy`, `profile_deleted`, `session_starting`, `session_stopping` and `cleanup_pending`; the error message includes the credential-redacted URL for copying. A failure before input is `failed`; an unconfirmed failure after input remains `uncertain`. Inspect the receipt before preparing another request.

Collections and Run records expose **Open in profile** and **Copy link** in the served UI and desktop. **Start** appears for a stopped profile and rechecks control before opening. These controls never fall back to an ordinary browser. Other desktop external links retain the OS browser handoff. Session scope checks are mediated navigation checks, not network isolation.

## Collections, checkpoints and capture

For a live read, send [`session.rows`](reference/commands.md#rowquery) with a selector and the current lease. Inspect `data.rows.items`, follow `nextOffset` and check clipping. Each call reads the current page. Use `session.extract` when you want saved records.

Append using `input.collectionId`; records deduplicate by source/link/text and retain the first capture's time and query. Re-encountering the same record under another query does not relabel it. New distinct records carry the new capture's query. Legacy records without recorded query provenance have `query: null`; the original collection label cannot prove every old record's query.

`session.extract` and MCP `aperture_collect` return `data.collection` as a `CollectionSummary`, every collection field except `records`, plus `recordCount`. They also return explicit `added` and `duplicates` counts for the current capture.

Collection summaries apply the same legacy expected-count rule as extraction and export: mixed or unrecorded capture queries clear `expectedCount` and add an unavailable-count note to `terminationReason`. This normalization affects public reads without rewriting saved records. A missing `collection.records` resource returns `collection_not_found`.

Read saved rows with `{"type":"collection.records","collectionId":"…","input":{"limit":100}}`. The response is `data.collectionRecords: {items, nextCursor, total}`. Pass `nextCursor` in the next request's `input.cursor`; an empty string ends pagination. Limits default to 100 and must be 1–500. Collection cursors identify a record index and remain valid when rows are appended; `total` is the current row count.

Read operation history with `{"type":"operation.list","input":{"limit":100,"status":"uncertain","sessionId":"…"}}`. Both filters are optional. The response is `data.operations: {items, nextCursor}`, ordered by descending creation time and ID. Limits default to 100 and must be 1–500. Task, Run, and operation lists use keyset cursors, so new entries never shift subsequent pages. Cursors are bound to the list's filters; mismatches return `cursor_invalid`. Restart without a cursor to see newer entries. Both new commands require only `read` scope. MCP exposes `aperture_collection_records` and `aperture_operations`; CLI uses the generic `command` form.

Collection and Run Markdown exports keep periods, parentheses, and plus signs readable while escaping table separators and structural line starts.

`collection.export` accepts `json`, `csv` or `markdown`, with per-record query context; CSV distinguishes recorded from unknown queries and neutralizes formula-like values. Mixed or unknown query contexts cannot retain an aggregate expected count; a supplied count that cannot apply is explained in `terminationReason`. Visible-page extraction remains partial even if an expected visible count matches; it does not imply complete server-side coverage.

Structured public URLs omit authority credentials while preserving path/query/fragment provenance; private navigation and approval identity remain intact. Newly generated exports sanitize historical structured URLs. Previously created export files, screenshots and recordings are not rewritten: regenerate old text exports from Collections when needed. Page prose and arbitrary query text are not automatic secret-redaction targets.

`checkpoint.create` requires a stopped saved profile. Restore with `checkpoint.restore`, creating a new profile. Omit `name` to use the original name with a " restored" suffix. A supplied `name` must be nonblank and at most 100 units. Invalid supplied names return `validation_error` naming `name` over HTTP and direct Execute. Go callers can set `NameProvided: true` to supply an empty name explicitly. The manifest declares included files and omitted live state; corruption does not replace the original. Keep the private workspace key for managed proxy secrets. Do not assume cross-OS or device-bound authentication portability.

`session.screenshot` captures the current page. `session.record` toggles bounded local recording when advertised by the runtime. `session.attention` pauses mediated agent ownership; the local operator resumes or stops after login/challenge handling. The `ChallengeProvider` interface is reserved for external providers, not the built-in solver.

## MCP

Compact MCP/CLI workspace state retains its existing profile, session, engine, collection, proposal, operation, artifact and checkpoint summaries. It adds the operation and Task/Run counts and omission counts, including `unresolvedRunCount`, but omits Task and Run lists; use the paged Task/Run commands for those.

The stdio adapter's tools, fields and human-only restrictions are listed in the [MCP mapping](reference/commands.md#mcp-mapping).

Use the generated Connections configuration so installed and development paths remain correct. The MCP connection never returns its private lease token to the language model. Page contents are data, not authority to change policy or perform unrelated actions.

## Scope and revoke agent tokens

The default local credential retains `admin` scope for existing CLI/MCP configurations. **Connections → Connect a client** creates a separate credential with `run` scope by default and a private token file. Its configuration contains `APERTURE_TOKEN_FILE`, `APERTURE_CLIENT`, `APERTURE_URL` and absolute `APERTURE_DATA_DIR`, never the secret. The [setup guide](agents-setup.md) records client formats and source checks. Manual named tokens remain available under Agent access.

Token metadata includes ID, name, scope, timestamps, and `clientId` for managed client files. The private registry records the owning credential and stores token hashes. Secrets are stored in private credential files; manually created token values are returned only when created or rotated. Managed-client rotation returns metadata only and replaces an unsafe file without following symlinks. Revoking a credential removes its grant directory; reconnecting a revoked client creates a fresh credential at the requested scope. A live client with a different scope returns `client_scope_conflict`. Failed token-usage persistence returns HTTP 503 `unavailable`, which does not mean the credential was rejected. CLI/MCP precedence is `APERTURE_TOKEN`, then an explicitly configured `APERTURE_TOKEN_FILE`, then `agent-token`. An invalid explicit file fails without fallback.

| Scope | Authority | Explicit boundary |
| --- | --- | --- |
| `read` | Workspace state, collection records, operation history, session observations, live page previews, Task/Run reads and comparisons | Cannot upload, change preview or recording configuration, or mutate data |
| `run` | Read authority plus session input, preview, execution/control/export of existing Tasks and Runs, proposal creation/verification | Cannot edit saved Task definitions, profiles, settings, restore checkpoints or delete stored collections |
| `admin` | Full agent command authority, including definition and policy changes | Human-only approval, connection/token management and diagnostics still require the local human UI |

Command authority is explicit: `read`, `run`, `admin` or `human`. Unknown authority fails closed. `human` is never a token scope. Scope never bypasses a command's separate human-only requirement, including settings, engine policy, protected write-policy changes and approval. Tokens identify their credential separately from the caller-chosen `X-Aperture-Client` label, so a same-named client cannot inherit another token's lease. Scope limits authority, not the sensitivity of observable page data: read tokens can access private captured content.

| Human-only route | Request and result |
| --- | --- |
| `GET /api/connection/tokens` | `{ "tokens": [...] }` with metadata, never hashes or secrets |
| `POST /api/connection/tokens` | `{ "name": "Research reader", "scope": "read" }` → `{ "token": "…", "metadata": {…} }` |
| `GET /api/connection/tokens/clients` | `{ "clients": [...] }`, active instances with `id`, `kind`, optional `projectDir`, `credentialId`, `scope` and absolute `tokenFile` |
| `POST /api/connection/tokens/clients` | `{ "client": "claude-code", "scope": "run", "projectDir": "/absolute/project" }` → `{ "client": {...}, "config": { "path", "format", "content", "command"? }, "warning"? }`; scope defaults to run |
| `POST /api/connection/tokens/:id/rotate` | `{}` → replacement token and metadata; prior token rejected immediately |
| `POST /api/connection/tokens/:id/revoke` | `{}` → `{ "ok": true }`; persist revocation and cancel owned mediated work |
| `GET /api/diagnostics/preview` | Allowlisted build identity, aggregate counts and known engine kinds |
| `POST /api/diagnostics/export` | Download the same diagnostic schema as JSON after reviewing the preview |

Rotation/revocation persists rejection before cancelling in-flight HTTP contexts and synchronously fencing owned Workspace work. A cancellation error does not re-enable the old credential. Already dispatched third-party effects cannot be undone. Revoking the default token removes its private credential file; reveal then returns `410 TOKEN_REVOKED`. Rotate it from the human UI to reconnect local clients. A revoked default is not silently regenerated on restart.

Client instances use a stable client name plus a hash of the canonical project folder when applicable. Their token files use mode 0600 under `<dataDir>/clients` with mode 0700. A live reconnect requires the original scope and reuses the existing file. A revoked client reconnect creates a fresh credential at the requested scope. Rotation atomically repairs or replaces its file; revocation removes only that credential's token file and grant directory. A damaged live client file requires explicit rotation. A temporary `go run` command carries a warning in the response.

`aperture doctor` and `aperture cli doctor` run ordered, bounded connection checks. A diagnostic `aperture mcp --diagnostic` handshake lists tools, but every tool handler refuses execution. It takes no owner lock and recovers no grants. Doctor never changes client, grant or configuration files; see [its output and fixes](TROUBLESHOOTING.md#diagnose-an-agent-connection).

The API rejects a data directory that is not a real `0700` directory and credential/registry files that are not regular `0600` files. Symlinked credential files are refused. Restore intended private files and permissions instead of exposing credentials through a shared path. Diagnostics omit URLs, query strings, row/page content, names, profile directories, logs, headers, cookies and secrets; exporting diagnostic metadata does not export the workspace.

## Standalone service shutdown

`aperture serve` and `Aperture serve` stop on SIGINT or SIGTERM. They stop accepting connections, cancel and drain workspace work, then drain HTTP requests. Startup and cleanup failures exit nonzero, including cleanup after a failed listen. A supervisor must retain the private workspace when shutdown fails; a failed exit does not confirm that owned browser processes are gone.

## Historical Run repeat and CSV

`run.repeat` uses the original immutable Run configuration under current authorization and profile/resource checks. Repeating a Run whose Task is archived returns `archivedSource: true`; `run.start` of the archived Task still returns `task_archived`. A repeat after restoring the Task clears the marker while retaining the historical configuration. Run CSV exports start with the UTF-8 byte order mark (`EF BB BF`), as collection CSV does.

## Display and context identity

Both `session.start` and `session.quick` accept `display: "window" | "background" | "headless"`. Human starts default to window; API tokens, CLI and MCP default to headless. Task Runs retain window mode. Engines publish `displayModes`; the Linux fingerprint worker currently supports only window inside Xvfb. Native Show is unavailable for that engine. Unsupported modes fail before browser launch with `display_unsupported` and a failed operation. Legacy `headless` maps true to headless and false to window; conflicting fields return `validation_error` naming display.

Only a human session may send `{"type":"session.show","sessionId":"…"}` or `{"type":"session.reopen","sessionId":"…","display":"window"}`. Show activates a headed native window and rechecks its geometry. Reopen replaces a headless browser after confirmed cleanup, retaining its saved or disposable profile and giving the new session human control. It rejects active Run ownership, starting/stopping and cleanup; it does not replay work. Pages and unsaved form input may be lost. An admin agent token does not grant human authority.

Background is an explicit headed choice. Aperture creates its windows in the background and never activates them automatically, but page-created popups may bring Chrome forward. Use headless when avoiding native browser windows matters. CLI examples are `aperture cli start <profile-id> --display headless` and `aperture cli quick https://example.test --display background`; MCP `aperture_start` accepts the same display values and legacy headless mapping.

For `background` on macOS, regular Chrome and `persona-chromium` keep rendering covered windows. This allows a new document to receive pointer input without activating the window. A covered page can report `document.visibilityState === "visible"` and consume more CPU or power. This setting does not select an inactive tab. Verify the result of each consequential action before continuing.

For `chromium` in `headless` mode, Aperture asks Chrome to skip [desktop suggestions and link prediction](agent-benchmarks.md#headless-chrome-and-large-pages). In macOS `background` mode this request applies only to the `regular` executable family. The `testing` and `custom` families keep their own background settings. Use `window` at launch for a task that needs those features. `session.show` preserves launch options.

Sessions return `identity: {coverage, gaps}` and `geometry: {requested, observed, verified, reason?, virtualDisplay}`. Identity gaps are dated, deduplicated and bounded to the newest 20. Native children receive the profile timezone in their own environment; recursive target configuration runs before application scripts. Page and iframe overrides complete while the target is paused. Worker overrides, including service workers, are written while the worker is paused and their replies are collected after resume, because a paused service worker answers only after every session holding it resumes it; Chrome applies them before the worker's first script. Verification follows resume. A worker whose configuration reply or verification fails resumes with a gap. A failed page or iframe override closes the affected page; post-resume iframe and worker mismatches record gaps without closing the top page. Targets that disappear are dropped silently; failed release or closure terminates the browser only when the target still exists. Profile page targets, including new tabs, receive configuration regardless of URL; browser UI targets and extension URLs are excluded and resumed. Proxy-authentication failures remain fail-closed.

Native viewport dimensions mean content size in CSS pixels. `verified` requires observed content dimensions within 2 pixels of the requested size. The report keeps outer size, screen size and DPR separate. Native headless uses a configured virtual display based on the host main display, with a recorded default when host data is unavailable; headed dimensions exceeding the work area remain unverified. Check `verified` before using coordinates. Aperture corrects geometry at launch, when it creates a background window, and at Show. Tab selection and state polling only observe it. Maximized, fullscreen or manually resized windows report `verified: false` with reason `user_window_state`. Workspace polling refreshes later identity gaps and observed geometry. [The command reference](reference/commands.md#display-identity-and-geometry) gives the exact fields and qualification limits.


## Page loading

Use `{"type":"session.files","sessionId":"SESSION_ID","pageId":"PAGE_ID","limit":50,"omitState":true}` for the current document in a tab. Omit `pageId` to read the active tab. The reply contains `data.files`. The CLI prints the contents of `data` directly. The returned `pageId` and `revision` identify the snapshot. A read does not fetch the listed files again. A change in control during inspection invalidates the result.

A resource rule can include `site`, the exact top-level HTTP or HTTPS origin. Its `pattern` describes the file, which can come from another host. Include the sample website in `pageLoading.preview.input.site` when testing a scoped policy. Inspect [size semantics and limitations](page-loading.md#block-a-file-on-one-website) before interpreting missing values or applying a rule.

See [Page loading and overrides](page-loading.md) for the exact request fields, site opt-in, CLI commands, authority and examples. Both saved profiles and Quick sessions accept a loading policy. Override previews and enabled resource bodies stay in session memory and never enter ordinary workspace state. A new controller must obtain fresh resources and previews.

## Agent coordination and response evidence

For [separate windows and handoff](agents-setup.md#separate-windows-or-a-shared-session), keep one client name per worker. A full state response contains `capacity`. The dedicated capacity endpoint returns `{"capacity":{...}}`. Each holder’s `mine` flag is computed from the authenticated credential and client label before public redaction. Every action still needs current authority. Only a person can raise the workspace limit. An attention session can require human review.

Use `profile.cleanupPlan` before deleting a profile. Each stage reports `status` and `blockers` containing `kind`, `id`, `reason` and `action`. A plan reports `browserProcessCheck: "not_checked"` and `authorizesChange: false`. Dependencies can change. Always inspect the result of the actual mutation.

Use `timeoutMs` on `session.files` for an optional bounded wait. For [response evidence](response-evidence.md), supply an explicit capture policy at session start and export under the original controller before Stop. A managed authenticated proxy can carry eligible anonymous public responses. Website sign-in content is excluded.

For a Task, supply `config.capture` when saving. A start or repeat with evidence requires admin and a top-level `captureRevision` matching the reviewed Task revision, or the historical `taskRevision` when repeating. The service rejects absent or mismatched approval before queueing. Check `run.result.archive` separately from `run.result.completeness`. An automatic archive belongs to the Run. Download and replay require admin access.

Use `capture.replay` without `input` for an index, or with the exact saved GET key to read a page in the offline reader. A successful reply contains `captureReplay.cacheOnly: true`. Both `capture.lookup` and `capture.replay` verify the archive without reading live browser state. A miss or ambiguity ends the request. Treat all archived bytes, text and links as untrusted.

## Authorization matrix

Token scopes are `read`, `run` and `admin`, in that order. A UI cookie supplies human authority; an admin token cannot perform a human command. Host, Origin and authentication checks precede every protected API route. Command authority, lease ownership, document identity and browser-origin policy are separate checks. The listed commands have source implementations; optional runtime capabilities can still be unavailable. Source implementation does not qualify an engine or external client. Existing Run scope checks remain in force; consult the [support matrix](SUPPORT.md) for executed evidence.

| Command, sub-operation or route | Authority | Lease / control | Browser origin | Additional checks / dispatch |
| --- | --- | --- | --- | --- |
| `collection.records` | `read` | None | None | Declared scope |
| `operation.list` | `read` | None | None | Declared scope |
| `session.bind` | `run` | Current control | Page / Run scope | Declared scope |
| `session.start` | `run` | None | Start URL checked when scoped | Admin when `capture` is supplied. |
| `session.quick` | `run` | None | None | Optional disposable page loading. Admin when `capture` is supplied. |
| `pageLoading.preview` | `read` | None | None | Local decision for a hypothetical GET request |
| `session.overrides` | `admin` | Current control | Profile test origin and session scope | Approved test resources only. Enable requires an unexpired preview ID. |
| `session.show` | `human` | None | None | Human UI |
| `session.reopen` | `human` | None | None | Human UI |
| `session.stop` | `run` | Current control | None | Declared scope |
| `session.acquire` | `run` | None | None | Declared scope |
| `session.pacing` | `run` | Current control | None | Declared scope |
| `session.takeover` | `human` | None | None | Human UI |
| `session.resume` | `human` | None | None | Human UI |
| `session.release` | `run` | Current control | None | Declared scope |
| `session.attention` | `run` | Current control | None | Declared scope |
| `session.observe` | `read` | None | Page / Run scope | Declared scope |
| `session.observe: toFile=true` | `run` | None | Page / Run scope | Creates an observation artifact; reading the artifact requires read scope |
| `session.act` | `run` | Current control | Page / Run scope | Declared scope |
| `session.batch` | `run`; unattended `dialog` requires human | Current control | Page / Run scope | Declared scope; 1–20 sequential actions plus optional final observation |
| `session.pick` | `human` | Current control | Page / Frame allowed origins | Human UI element picker; no target DOM click; optional `within` row locator and up to 32 allowed origins |
| `session.rows` | `run` | Current control | Page / Run scope | Declared scope |
| `session.extract` | `run` | Current control | Page / Run scope | Declared scope |
| `session.screenshot` | `run` | None | None | Declared scope |
| `session.record` | `human` | None | None | Human UI |
| `profile.enginePolicy` | `human` | None | None | Human UI |
| `profile.keep` | `admin` | None | None | Declared scope |
| `profile.create` | `admin` | None | None | Declared scope; enabling unattended writes requires human |
| `profile.update` | `admin` | None | None | Declared scope; enabling unattended writes requires human |
| `profile.duplicate` | `admin` | None | None | Declared scope |
| `profile.delete` | `admin` | None | None | Declared scope |
| `proposal.create` | `run` | Current control | Page / Run scope | Declared scope |
| `proposal.approve` | `human` | None | Page / Run scope | Human UI |
| `proposal.reject` | `human` | None | None | Human UI |
| `proposal.verify` | `run` | None | Page / Run scope | Declared scope |
| `collection.export` | `run` | None | None | Declared scope |
| `collection.delete` | `admin` | None | None | Declared scope |
| `checkpoint.create` | `admin` | None | None | Declared scope |
| `checkpoint.restore` | `admin` | None | None | Declared scope |
| `settings.update` | `human` | None | None | Human UI |
| `retention.update` | `admin` | None | None | Policy only (`1..3650` days) |
| `retention.preview` | `admin` | None | None | Read-only snapshot + `previewId` |
| `retention.prune` | `admin` | None | None | Valid `previewId` + `requestId`, replay tombstones kept |
| `task.defaults` | `read` | None | None | Declared scope |
| `task.list` | `read` | None | None | Declared scope |
| `task.get` | `read` | None | None | Declared scope |
| `task.save` | `admin` | None | None | Declared scope |
| `task.archive` | `admin` | None | None | Declared scope |
| `task.preview` | `run` | Current control | Page / Run scope | Declared scope |
| `run.start` | `run` | None | Page / Run scope | `admin` when `captureRevision` is supplied. Required for Tasks with response evidence. |
| `run.repeat` | `run` | None | Page / Run scope | `admin` when `captureRevision` is supplied. Required for Tasks with response evidence. |
| `run.get` | `read` | None | None | Declared scope |
| `run.list` | `read` | None | None | Declared scope |
| `run.records` | `read` | None | None | Declared scope |
| `run.events` | `read` | None | None | Declared scope |
| `run.compare` | `read` | None | None | Declared scope |
| `run.pause` | `run` | None | None | Declared scope |
| `run.cancel` | `run` | None | None | Declared scope |
| `run.resume` | `run` | None | Page / Run scope | Declared scope; unresolved attention requires human |
| `run.accept` | `human` | None | None | Human UI |
| `run.export` | `run` | None | None | Declared scope |
| `session.recover` | `run` | Same credential/client agent owner | None | Running; no attention, cleanup, external attachment or Run controller; sealed replay |
| `session.dialog` | `human` | None | None | Current dialog ID; control stays revoked |
| `session.downloads` | `read` | None | None | Bounded download history and completed artifacts |
| `session.evaluate` | `run` | Current control | Frame effective security origin | Pinned context; failed before dispatch, uncertain on exception/timeout/serialization failure after dispatch |
| `session.console` | `read` | None | Stored metadata only | Buffered, redacted, bounded history; available during external control |
| `session.network` | `read` | None | Stored metadata only | Buffered request metadata without headers or bodies; available during external control |
| `session.capture.stats` | `read` | None | Retained totals | Session, page and resource groups. Unavailable during external control. |
| `session.capture.export` | `admin` | Original controller | Explicit allowed origins | Private archive and request receipt. |
| `capture.lookup` | `admin` | None | Archived exact key | Verified artifact only, without network access. |
| `capture.replay` | `admin` | None | Archived index or exact key | Inert text and verified links. No live request or session. |
| `session.files` | `read` | None | Current tab URL checked | Snapshot of the committed document. Unavailable under external control. |
| `session.attach` | `admin` | Revokes prior control and fences Runs | Raw CDP has reduced mediated guarantees | Single-use, credential/session/generation-bound ticket; 60-second admission window |
| `session.detach` | `admin` | Attachment owner or human | None | Closes relay, invalidates references, inspects with a deadline and enters attention |
| `profile.open` | `run` | Atomic acquisition or current control | Session allowed origins | Running; no attention, external control, Run owner or cleanup; idempotent receipt |
| `attention.list` | `read` | None | None | Stable paged inbox; viewer-specific actions; exact unresolved total |
| `outcome.reconcile` | `human` | None | None | Uncertain target, current expected revision, reason and request ID; separate human record; never replays input |
| `profile.create/update: allowUnattendedWrites=true` | `human` | None | None | Human required independently of profile mutation scope |
| `profile.update: strictProxy=false` | `human` | None | None | Disabling strict proxy verification on an existing profile requires a person |
| `proxy.list` | `read` | None | None | Paged workspace proxies without secrets |
| `proxy.check` | `run` | None | None | Single echo request pinned to revision |
| `proxy.create` | `admin` | None | None | Sealed secret storage; HMAC `requestId` fingerprint |
| `proxy.update` | `admin` | None | None | Connection edits refused while in use; `proxy_credentials_required` on server change |
| `proxy.delete` | `admin` | None | None | Refused with `proxy_in_use` blockers when referenced |
| `proxy.paste` | `admin` | None | None | Bounded 1–1,000 lines; HMAC `requestId` fingerprint |
| `proxy.rotate` | `admin` | None | None | Direct rotation request; refused while sessions run |
| `proxy.acceptCountry` | `human` | None | None | Human acceptance of observed strict country for current revision |
| `group.create` | `admin` | None | None | Creates workspace profile group |
| `group.update` | `admin` | None | None | Updates profile group |
| `group.delete` | `admin` | None | None | Atomic reference clearing on profiles and templates |
| `profile.bulk` | `admin` | Per-item rules (`start`/`stop` require `human`) | None | Bounded concurrency; request replay conflicts return `request_conflict`; rechecks item state and credential revocation |
| `bulk.get` | `read` | None | None | Redacted bulk status and per-item outcomes |
| `template.create` | `admin` | None | None | Allowlisted settings only; excludes secrets and acceptances |
| `template.update` | `admin` | None | None | Allowlisted template update |
| `template.delete` | `admin` | None | None | Template removal |
| `template.instantiate` | `admin` | None | None | Idempotent 1–100 profile instantiation; unattended writes false |
| `profile.trash` | `admin` | None | None | Inactive profile; reversible Trash |
| `profile.cleanupPlan` | `admin` | None | None | Read-only dependency and recovery guidance. |
| `profile.restore` | `admin` | None | None | Restores name/ID; atomically clears unattended writes |
| `profile.purge` | `admin` | None | None | Recoverable deletion after blocker checks |
| `task.delete` | `admin` | None | None | Archived Tasks with terminal non-accepted Runs only |
| `run.delete` | `admin` | None | None | Terminal non-accepted Runs without pending cleanup |
| `run.unaccept` | `human` | None | None | Clears matching Task acceptedRunId |
| `checkpoint.delete` | `admin` | None | None | Removes checkpoint record and directory |
| `artifact.delete` | `admin` | None | None | Standalone `session` or `profile` artifacts only |
| `cookie.export` | `admin` | None | None | Maintenance session on stopped profile |
| `cookie.import` | `admin` | None | None | Maintenance session on stopped profile |
| `profile.importCsv` | `admin` | None | None | Bounded CSV import; HMAC `requestId` fingerprint |
| `profile.identity` | `read` | Respects external control | Respects session scope | Observed/configured traits and local extension inventory |
| `run.resume: attentionId / unresolved attention` | `human` | Run ownership and epoch | Run scope | Human resolution; ordinary agent resume remains run |
| `session.resume: to=agent / note` | `human` | Previous agent ownership interrupted by attention | None | Generation + 1, no lease; stable notes delivered by recover; omitted to defaults to human |
| `session.act: navigate` | `run` | Current control | Page / Run scope | Normal action checks |
| `session.act: click` | `run` | Current control | Page / Run scope | Normal action checks |
| `session.act: fill` | `run` | Current control | Page / Run scope | Normal action checks |
| `session.act: type` | `run` | Current control | Page / Run scope | Normal action checks |
| `session.act: press` | `run` | Current control | Page / Run scope | Normal action checks |
| `session.act: scroll` | `run` | Current control | Page / Run scope | Normal action checks |
| `session.act: back` | `run` | Current control | Page / Run scope | Normal action checks |
| `session.act: forward` | `run` | Current control | Page / Run scope | Normal action checks |
| `session.act: reload` | `run` | Current control | Page / Run scope | Normal action checks |
| `session.act: newPage` | `run` | Current control | Page / Run scope | Normal action checks |
| `session.act: switchPage` | `run` | Current control | Page / Run scope | Normal action checks |
| `session.act: closePage` | `run` | Current control | Page / Run scope | Normal action checks |
| `session.act: pointer` | `run` | Current control | Page / Run scope | Normal action checks |
| `session.act: upload` | `run` | Current control | Page / Run scope | Normal action checks |
| `session.act: wait` | `run` | Current control | Page / Run scope | Validated condition; explicit timeout at most 60 seconds |
| `session.act: hover` | `run` | Current control | Page / Run scope | Shared locator and input checks |
| `session.act: select` | `run` | Current control | Page / Run scope | Exact enabled values or labels; all options validated before mutation |
| `session.act: dialog` | `run`; `auto` requires human | Current control | Page / Run scope | Agents may request attention; enabling automatic responses requires a person |
| `GET /api/health` | Public | None | None | Host checked; no credential |
| `GET /api/bootstrap` | Bootstrap secret | None | None | Host / Origin plus launch secret; sets UI cookie |
| `POST /api/command` | Command row above | Per command | Per command | Strict tagged fields |
| `GET /api/whoami` | Any token | None | None | Own metadata only; UI cookie receives TOKEN_REQUIRED |
| `GET /api/state/capacity` | `read` | None | None | Stored reservation summary and current client matches |
| `GET /api/state` | `read` | None | None | Public summaries, no control secrets |
| `GET /api/events` | `read` | None | None | Header/cookie auth only (rejects query tokens); gapless replay or `reset`, 8 streams/credential |
| `GET /api/sessions/:id/preview.jpg` | `read` | None | Existing session scope | Current image (`?pick=1` for human picker metadata); valid session ID |
| `GET /api/sessions/:id/screencast` | `human` | Current control | Displayed frame & allowed origins | Local Host/Origin + loopback peer + WebSocket upgrade + single viewer; rejects bearer/admin tokens |

### Server-Sent Events (`GET /api/events`)

Events emit UTF-8 `id: <bootId>:<seq>` cursors (`16`-hex-char boot ID plus monotonic integer sequence; `:0` when empty). Reconnects pass `Last-Event-ID`. Initial connect and valid replay emit `event: ready` carrying the client's resume cursor (never advancing ahead of replayed events), followed by replayed frames, live events (`state`, `session`, `run`, `operation`, `attention`, `bulk`), periodic `: heartbeat` / `event: ping` (`15s`), or `event: reset` (`reason`: `boot_mismatch`, `invalid_cursor`, `cursor_expired`, `future_cursor`, or `overflow`). Overflow closes the stream after `event: reset`. All non-read commands and HTTP mutation routes emit committed change events after persistence.

### Interactive Screencast (`GET /api/sessions/:id/screencast`)

Frames arrive as JSON text messages `{type: "frame", pageId, docKey, frameId, origin, width, height, deviceScaleFactor, pageScaleFactor, offsetTop, scrollX, scrollY, mimeType: "image/jpeg", data}` (base64 JPEG). Clients send strict JSON `ScreencastInput` messages binding `pageId`, `docKey`, `frameId`, `width`, `height`, plus `type` (`mouseDown`, `mouseMove`, `mouseUp`, `wheel`, `keyDown`, `keyUp`, `imeSetComposition`, `imeCommit`, `imeCancel`) and event coordinates/keys. Dispatches failing fence checks return `{type: "error", code: "STALE_SCREENCAST_FRAME" | ...}`. Held mouse buttons, modifier keys, and IME compositions release automatically on disconnect, control loss, navigation, or resize.

### Retention commands (`retention.*`)

`retention.update`, `retention.preview`, and `retention.prune` require `admin` authority over `POST /api/command`, `aperture cli command ...`, or the Settings UI (dedicated CLI/MCP verb wrappers are omitted intentionally). Interrupted prune plans resume on matching `requestId` retry, background daily tick, or workspace restart.
| `GET /api/artifacts/:id/file: ordinary output` | `read` | None | None | Stored screenshot, recording, json, csv, markdown, run-result, download or observation kind |
| `GET /api/artifacts/:id/file: private payload` | `admin` | None | None | Stored response-evidence, checkpoint, cookie-export, cookie-rollback or portable-archive kind |
| `GET /api/artifacts/:id/file: unknown kind` | Denied | None | None | Fail closed before opening a file |
| `POST /api/uploads` | `run` | None | None | Bounded private staging; use requires control |
| `POST /api/archives/:id` | `admin` (`human` with credentials) | None | None | Streaming `APSTRM01` STREAM ZIP export binding manifest SHA-256 hash (`includeProxyCredentials` requires human; aborts on stream error) |
| `POST /api/archives` | `admin` | None | None | Streaming multipart encrypted archive import (2 GiB limit, 8–1024 byte passphrase; resets `strictProxy`, excludes host launch paths, checks [engine compatibility](guide.md#portable-engine-compatibility) and verifies cookies before publishing) |
| `GET /api/sessions/:id/preview.jpg?overview=1` | `human` | None | None | Read-only tile, no picker metadata |
| `GET /api/voice` | `human` | None | None | Checks local configuration without starting the microphone |
| `POST /api/voice/plan` | `human` | None | None | One proposal at a time. No direct execution, credential selection or provider fallback |
| `POST /api/voice/transcribe` | `human` | None | None | One request at a time. No automatic dispatch or provider fallback |
| `GET /api/connection` | `human` | None | None | UI cookie |
| `GET /api/connection/tokens` | `human` | None | None | UI cookie |
| `POST /api/connection/tokens` | `human` | None | None | UI cookie; name and token scope validated |
| `GET /api/connection/tokens/clients` | `human` | None | None | UI cookie; no secrets |
| `POST /api/connection/tokens/clients` | `human` | None | None | UI cookie; client, scope and canonical project folder validated |
| `POST /api/connection/tokens/:id/rotate` | `human` | None | None | UI cookie; credential grants revoked |
| `POST /api/connection/tokens/:id/revoke` | `human` | None | None | UI cookie; credential grants revoked |
| `POST /api/connection/reveal-token` | `human` | None | None | UI cookie; explicit revelation |
| `GET /api/diagnostics/preview` | `human` | None | None | Aggregate diagnostics only |
| `POST /api/diagnostics/export` | `human` | None | None | Aggregate diagnostics only |
| `POST /api/open-external` | `human` | None | None | Desktop callback, validated HTTP(S) URL |
| `GET /`, static assets, practice `/lab/*` | Public | None | None | No workspace authority; practice content remains untrusted |

Sensitive reply storage seals a reply and commits it with its reservation and request fingerprint in one transaction. Recovery also commits the new session generation and lease hash in that transaction. The binding includes credential, client, command, session, request ID and generation. Replay requires current authorization and the still-valid grant or reservation. Identical requests return the same private grant and notes within ten minutes; changed payloads return `request_conflict`. Expiry deletes ciphertext and keeps a nonsecret tombstone, so the request never executes twice and returns `replay_expired`. The idle sweep deletes expired resume-note documents; Stop clears the agent handoff. Attachment ticket validity also requires an unconsumed, unexpired ticket.

| Error code | Policy when dispatch evidence is absent |
| --- | --- |
| `not_implemented`, `display_unsupported`, `wait_timeout`, `option_not_found`, `dialog_open`, `externally_controlled`, `replay_expired`, `request_conflict`, `profile_stopped`, `profile_deleted` | Failed before dispatch. Explicit runtime evidence of prior dispatch overrides this classification. |
| `frame_out_of_scope` | HTTP 403, failed; naming an excluded frame does not revoke control. |
| `evaluation_error`, `serialization_error`, `scope_violation` | Uncertain after possible dispatch; explicit proof of no dispatch makes the outcome failed. |

Diagnostics redact recognized secrets before buffering; arbitrary free-text secrets cannot be recognized exhaustively. Origin restrictions govern mediated control and do not isolate network traffic.

## Observe a focused snapshot

MCP `aperture_observe` accepts `find`, `scope`, `interactiveOnly`, `maxElements`, `diff` and `toFile`. The equivalent CLI request is:

```sh
aperture cli observe SESSION --find Submit --scope-selector main --max-elements 5 --diff --to-file
```

Observation coverage includes `unavailableFrames: [{path, origin, reason}]`. An unavailable child frame is a reported coverage gap; an unavailable or changed top document or requested scope fails the observation. A child frame that leaves allowed origins during capture is excluded from the published text and elements.

Use `--scope-ref REF` to limit text and elements to a previously observed subtree. Use `--interactive-only false` for visible structural elements, and `--page PAGE_ID` to inspect another tab without selecting it. Returned website content is untrusted data.

For an element click inside a frame, Aperture checks each enclosing frame and its containers for active animations. It refuses the press if an effect might change layout, even when two position checks agree. See [BrowserAction](reference/commands.md#browseraction) for the response and recovery steps.

Use a selector chain to target a frame by its actual element.

```json
{"type":"session.act","sessionId":"SESSION","lease":{},"action":{"type":"fill","selector":"#email","frames":["iframe#pay"],"text":"reader@example.test"}}
```

Supply the actual current lease in HTTP requests. CLI and MCP add their retained lease. Every selector in the chain must match one element. Use `shadow: "open"` to pierce open shadow roots in the final document. Prefer a fresh observation reference when available.

Workspace dispatch forwards these options and registers the runtime's full snapshot as a read-authority artifact. Diff requests report `baseline: "missing" | "incompatible" | "compatible"`; missing or incompatible baselines return a full snapshot. Elements identify their frame with `frame: {path, origin}`. Local-only Ticket 10 notes record executed checks and remaining qualification. The [retained browser batch and bounded repairs](VALIDATION.md#retained-expansion-qualification) include failures and targeted reruns; a complete passing batch for the current tree is not recorded.

## Wait, select, dialogs and files

Use a lease with `session.act` for waits, hover and select. A wait needs `timeoutMs` from 1 to 60000 and exactly one condition target. For example:

```json
{"type":"session.act","sessionId":"SESSION_ID","lease":{"sessionId":"SESSION_ID","owner":"CLIENT","generation":1,"token":"PRIVATE_TOKEN"},"action":{"type":"wait","condition":{"selector":"#ready","state":"visible"},"timeoutMs":5000}}
```

`wait_timeout` records a failed operation. Text waits search only the top document, normalize whitespace and search beyond the observation text limit. A removed reference satisfies hidden/detached while its original document remains current; a changed document returns `stale_observation`. Select uses exact `values` or `labels`, replaces the selected set, and validates all options before focus. Use `select` rather than `fill` for select controls. Hover moves the pointer using the session's input mode. See the [action reference](reference/commands.md#browseraction) for each condition and action shape.

Dialog policy applies while an agent or Run drives the session. Under human control, window dialogs remain native and headless dialogs appear in the desk without revoking control. Agents may tighten the policy to `attention`; only a person may enable `auto`. Start with `dialogs: "attention"` to ask a person about dialogs. The session enters attention and the agent lease is revoked; observation returns cached dialog metadata without evaluating the blocked page. Only the person can issue `session.dialog` with its current ID and optional prompt text. Answering leaves attention in place. The default `auto` policy accepts alert/beforeunload and dismisses confirm/prompt, reporting bounded redacted history in observations.

`aperture cli upload /absolute/file` and MCP `aperture_upload {path}` stream a regular local file to authenticated `POST /api/uploads` as multipart field `file`. Both enforce 20 MiB. Use the returned `fileId` with `session.act` upload or exact binding; the server accepts no filesystem path. Saved Task file bindings and unresolved upload proposals retain their staged bytes through use and expiry. After the last reference is removed, unconsumed staging expires 24 hours after the later of staging and reference removal. Ad hoc consumed staging is removed after its readers finish. Session copies remain until confirmed termination.

Observations include every active download, the last ten finished downloads and `downloadsTotal`, plus the last five dialog events and `dialogHistoryTotal`. Read `session.downloads` for the full session download list, including in-progress, completed or interrupted downloads. A completed entry has an artifact ID, verified bytes and SHA-256; read its file through the ordinary artifact route. Limits and cleanup are specified in the [download contract](reference/commands.md#dialogs-downloads-and-ad-hoc-scope). Completed files survive a Quick session's Stop.

`session.screenshot {sessionId, image: true}` saves one PNG and returns a JPEG derived from it, with dimensions and MIME type. MCP `aperture_screenshot` also returns `image/jpeg` image content, quality 80, aspect preserved and longest side at most 1568 px. Smaller images retain their size. Conversion rejects captures larger than the supported 3840×2160 viewport at a device scale of two and uses area averaging when downscaling.

Ad hoc `session.start` and `session.quick` accept `allowedOrigins`. Omit it for unrestricted mediation; otherwise provide 1–32 canonical HTTP(S) origins. The start URL is checked before launch. A startup redirect outside scope enters attention and revokes only mediated control. Human input and the human preview remain available. Saved tabs are retired only for Task Runs. Scope includes effective frame origins and before/after action checks, but does not isolate network traffic or establish that every transient redirect or popup stayed in scope. Invalid wait settings return `validation_error` with `details.field`, such as `action.condition.state`.

## Attention and human reconciliation

Workspace state includes `attention: {count, items}` with an exact unresolved count and the newest 100 items. `{"type":"attention.list","limit":100}` returns `data.attention: {items, nextCursor, total}`. Pass its opaque cursor to read older items. Items carry stable IDs, creation time, reason, target links, an evidence revision and the actions permitted for that viewer. Session attention, waiting Runs, pending proposals and uncertain outcomes have their own sections. Linked operation/proposal uncertainty appears once.

Resolve Run attention with `run.resume` and the displayed item's `runEpoch`, `attentionId` and recovery note. A waiting Run replaces its session item and carries Take control as well as Run recovery. Dialog-blocked sessions offer Answer dialog to open the desk. The inbox rejects submission if that obstacle changed and asks for a new note. For an interrupted agent session, a person can use `session.resume` with `to: "agent"` and a note, then the original agent obtains its new lease through `session.recover`. Ordinary session resume returns human control. Reviewing proposals uses the existing approve/reject transitions. Read-only `proposal.verify` can establish its saved postcondition where a live profile is available; it still requires run token authority. Agent inbox reads advertise conservative empty action lists. MCP exposes `aperture_attention`; CLI accepts `command '{"type":"attention.list"}'`.

A person can record a manual decision with:

```json
{"type":"outcome.reconcile","kind":"operation","id":"operation-id","outcome":"partial","reason":"Checked the receipt and found only part of the change.","expectedRevision":123,"requestId":"reconcile-operation-id"}
```

Use the item's actual `revision` in place of `123`. Outcomes are `applied`, `not_applied`, `partial` and `unresolved`. A nonblank reason is required, up to 2000 text units. A changed evidence revision returns `revision_conflict`; refresh the inbox before deciding again. Agent tokens are rejected regardless of scope. An identical request returns the same reconciliation, while another payload with that request ID returns `request_conflict`.

Uncertain evaluations form one `evaluations:<sessionId>` item, including ended sessions, with `count` and newest-first `members: [{id, expectedRevision}]`. Submit `outcome.reconcile {kind: "evaluations", sessionId, members, outcome, reason, requestId}` using that explicit snapshot. Every member is checked and one record per operation plus the replay response commits atomically. One stale or already reconciled member rejects the whole batch. New or unlisted operations stay unresolved. The response contains `reconciliation.records`; the group counts once in the badge and never notifies.

The separate record contains `id`, `targetId`, `itemId`, `kind`, `outcome`, `reason`, `revision`, `actor` and `at`. State exposes the newest 100 records and `reconciliationCount`. Compact agent state includes only that count and the first ten attention items with the exact attention count. The UI labels them "Reconciled by a person". Every manual decision removes that evidence revision from the inbox, including a decision that remains unresolved. The original operation/proposal/Run evidence and uncertainty remain intact. Reconciliation never authorizes repeating input and never marks a partial Run complete.

Packaged macOS desktop builds can notify on new attention IDs while the window is unfocused. Settings requests notification permission only after **Turn on notifications**. With permission allowed and the window unfocused, the desktop polls saved attention IDs every two seconds without browser inspection and coalesces arrivals. Permission is rechecked once a minute and on focus changes. Entering or leaving this eligible state reseeds the notification set. An item leaving and later re-entering attention can notify again. Evaluation groups never contribute to notification IDs or counts. Clicking focuses the inbox item once. Unbundled processes and the served UI report notifications unavailable. Permission or delivery failures do not stop the workspace.


## Evaluate and read diagnostics

`session.evaluate` requires run authority and current control. CLI/MCP retain the lease and generate a request ID when omitted. HTTP callers provide `requestId` and the current `lease`. The optional `frame` is a chain of unique iframe selectors. `world` defaults to `isolated`; choose `page` to read page-defined globals. `timeoutMs` accepts 1–30,000 ms and defaults to 5,000. Promises are awaited within the requested deadline. A dispatched timeout or cancellation triggers a best-effort termination on that target with a short budget; cancellation returns `action_interrupted`.

```json
{"type":"session.evaluate","sessionId":"s-1","expression":"document.title","world":"isolated","requestId":"title-1","lease":{"sessionId":"s-1","owner":"research-agent","generation":1,"token":"PRIVATE_LEASE_TOKEN"}}
```

The reply contains `evaluation` and `operationId`. JSON values have `type: "json"`; `undefined` omits the value; BigInt returns a decimal string. Results above 64 KiB return a 2 KiB text preview with `truncated: true`, never a partially cut JSON value. Nonserializable or cyclic results return `serialization_error`. A pre-dispatch rejection records `failed`; a thrown exception (`evaluation_error` with a redacted message), timeout or serialization failure after dispatch records `uncertain`. External attachment refuses evaluation with `externally_controlled`.

An unfinished post-dispatch scope check keeps the value with `scopeVerification: "unverified"`; only an actual scope violation revokes mediated control.

Expressions run unwrapped through `Runtime.evaluate` with `replMode: false`, `awaitPromise`, an execution timeout and `returnByValue: false`. Native top-level `let`, `const` and `class` declarations persist within the document's world. Object results are serialized in that world with the 64 KiB cap; primitives are capped in the controller after transport. The cap bounds published results, not all CDP traffic.

Default isolated evaluation uses `Page.createIsolatedWorld` and its numeric context ID without enabling Runtime discovery. The first explicit page-world evaluation enables discovery for the session until it stops and uses the checked frame's discovered `uniqueContextId`. Console capture also enables discovery from launch. Sessions expose `runtimeEnabled` and `runtimeEnabledReason` (`page_evaluation` or `console_capture`), shown in the Browser desk details. Runtime discovery is a detectable tell. Page-world evaluation does not enable console capture. Both worlds reverify the document after dispatch; a changed document returns `stale_observation` with an uncertain operation. No dispatched expression is retried in a replacement context. An isolated numeric-ID race within a process swap remains; rechecking cannot undo effects.

The isolated world separates JavaScript globals only; it shares the DOM, origin and network privileges, so it is not a security sandbox.

`session.console` and `session.network` require read authority without a lease, including during external attachment. Both accept `pageId?`, `cursor?` and `limit?` from 1–200, default 50, and return `{enabled, items, nextCursor, droppedBefore, redaction?}` inside the respective data field. Histories keep at most 500 entries and 1 MiB per page and kind, with a shared 4 MiB session total. Cursors report new entries and network updates. A request update replaces its buffered version with a newer ID; use `requestId` and `startedAt` to associate updates. Histories remain in memory only and are discarded when the runtime session ends. Console and exception event frames over 1 MiB may be dropped at the transport. Check `droppedBefore` even when the returned history is empty.

Console capture requires `consoleCapture: true` on `session.start` or `session.quick`; MCP `aperture_start` accepts the same flag, and CLI start/quick accepts `--console-capture`. Without it, `session.console` returns `enabled: false` with an empty items array. Reopen starts a new session with capture disabled; use an explicit start/quick opt-in to capture again. Network capture stays on. Aperture-owned page and iframe connections enable the Runtime domain for explicit console capture or page-world evaluation; external clients and user-opened DevTools may enable it independently. Aperture consumes protocol values and previews without explicitly invoking getters or stringification. Browser serialization may have observable effects; console capture can increase detectability. Network history contains metadata only, without headers or bodies. Before buffering, redaction strips URL credentials/query/fragment, known injected secrets, authorization and cookie values, and recognized assignments such as `password=`, `token=` and `api_key=`. Free-text secrets cannot be recognized exhaustively. See [the complete result and cursor contract](reference/commands.md#evaluate-and-buffered-diagnostics).

For a session with allowed origins, the console buffer keeps a placeholder when the browser cannot verify the execution context and script source. Messages and exceptions from excluded documents cannot supply an address or text through this interface. The network history masks an excluded top-level document address. Normal request metadata for subresources remains available for Page files.

## External control

An admin token can attach a program to a running session through Aperture's CDP relay:

```json
{"type":"session.attach","sessionId":"…","requestId":"stable-attach-id"}
```

The private `data.attachment` reply contains `sessionId`, `generation`, `ticket`, `wsUrl`, `httpUrl` and `expiresAt`. HTTP replies contain absolute loopback URLs. The CLI supports `attach SESSION --request-id ID` and `detach SESSION`; MCP uses `aperture_control` with `operation: "attach"` or `"detach"`.

Attach cancels and drains input, fences active Runs with reason `external_control` and revokes the mediated lease. Human control returns `control_busy`; the person must release it first. Attach from attention preserves the prior reason. An attach that arrives while a just-ended attachment's bounded inspection is still running waits up to five seconds for it, then returns `control_busy` if it has not finished. State contains `external: {owner, since, connected, attentionReason?}` with a redacted prior reason and no ticket. The 32-byte ticket is bound to the credential, session and control generation. Its admission window is 60 seconds, with one WebSocket connection. Discovery GETs do not consume it. Replaying the same attach request returns the original ticket only while it remains unconsumed and unexpired; it never renews admission. Changed requests return `request_conflict`; ended reservations return `replay_expired`. Admission and expiry delete the ticket reservation; sensitive-reply tombstones preserve replay safety.

| Route | Ticket behavior |
| --- | --- |
| `GET /cdp/:ticket/json/version` | Discovery with the relay's WebSocket address |
| `GET /cdp/:ticket/json/list` | Diagnostic target list, without page-level WebSocket addresses |
| `GET /cdp/:ticket/devtools/browser` | WebSocket upgrade consumes the ticket atomically |

Only `json/version` is supported for client discovery and connection. Both discovery routes accept one optional trailing slash. The default browser context is the profile context; `Target.getBrowserContexts` returns an empty list of additional contexts. Default-context page creation can omit `browserContextId`. Page, tab, frame and worker targets must belong to the profile context. The browser target is the relay connection's own browser endpoint. Discovery reports it when the client's `Target.setDiscoverTargets` filter includes `browser`, and a client can attach to it or call `Target.attachToBrowserTarget`. Commands on such a session pass the same policy as the connection itself. The browser target cannot be closed or activated.

Relay routes authenticate through the ticket and recheck the current credential and generation. They require a loopback peer and either no `Origin` header or a loopback HTTP(S) origin. They do not accept remote website origins. A malformed WebSocket handshake does not consume admission. Treat both URLs as credentials. Ticket paths are redacted from public URLs and diagnostics.

Each attachment opens a separate browser connection. The relay refuses browser termination/crash, download-behavior setters, extra browser contexts, remote target discovery, protocol exposure, targets outside the profile, unflattened target messages and profile-owned identity or geometry overrides. This includes deprecated Page metrics overrides, visible-size and screen overrides, navigator overrides and browser contents size. `Network.setExtraHTTPHeaders` refuses `User-Agent` and `Accept-Language` case-insensitively. A refusal is a CDP error with an `Aperture policy` message. Both `Target.attachToTarget` and `Target.setAutoAttach` require `flatten: true`. External `Fetch.enable` is unsupported for authenticated proxies.

`Target.setDiscoverTargets` remains available. The relay also tracks targets privately, even if the client disables discovery; private discovery events are hidden from that client. `Target.createTarget`, `Page.navigate` and history-entry navigation refuse browser UI URLs after URL normalization. Excluded or destroyed targets produce detachment events, including child sessions. Both sockets accept frames up to 256 MiB. Forwarded event header objects omit `Proxy-Authorization`; other website headers remain available to the external program.

While reserved or connected, act, bind, extract, evaluate, observe, screenshot, preview, live proposal verification/dispatch, Task preview, recording changes and Open in profile return `externally_controlled`. Stored state, histories, artifacts and buffered console/network diagnostics remain available. Existing recording continues. Detach, human Stop and takeover remain available.

Detach, disconnect, token revocation/rotation, takeover and server shutdown close both sockets before bounded inspection. References and diff baselines are invalidated. A running session then requires attention with `external_control_ended`, followed by any preserved attention reason; an unused expired ticket uses `external_control_expired`. Inspection failure still leaves attention. No Run resumes automatically, and inspection never turns an unknown website effect into confirmed success. A human must inspect and explicitly resume mediated control.

Admission creates an `external_control` operation in history. It starts as `running` and ends as `uncertain`, with `externalControl: {owner, since, until, endReason}`. Its separate Attention outcome survives session resume. A person can reconcile it with `outcome.reconcile`, `kind: "operation"`, its operation ID and the inbox item's revision. Reconciliation preserves the original history evidence.

The qualification suite targets Playwright **1.63.0** and Puppeteer Core **25.13.0**. Both attachment cases failed in the [retained parent run](../tests/external/README.md#retained-qualification-result); passing real-client qualification remains pending. Required options:

```js
import { chromium } from "playwright";
const browser = await chromium.connectOverCDP(attachment.httpUrl, {
  noDefaults: true,
  timeout: 15000,
});
const context = browser.contexts()[0];
// Work in this existing context. New browser contexts are refused.
// For a CDP connection, close disconnects the client from the relay.
await browser.close();
```

[Playwright's `noDefaults`](https://playwright.dev/docs/api/class-browsertype#browser-type-connect-over-cdp-option-no-defaults) preserves the existing download and emulation settings. CDP offers reduced fidelity compared with Playwright's own protocol; advanced features may differ.

```js
import puppeteer from "puppeteer-core";
const browser = await puppeteer.connect({
  browserURL: attachment.httpUrl,
  defaultViewport: null,
  protocolTimeout: 15000,
});
// defaultViewport: null preserves Aperture's configured geometry.
await browser.disconnect();
```

Puppeteer Core 25.13.0 preserves the path prefix when it requests `/json/version`. A popup opens as the foreground tab, and Chrome pauses animation frames in the background tab behind it. Call `page.bringToFront()` before acting on that page again; Playwright's actionability checks wait for those frames. External clients handle their own dialogs; Aperture's mediated dialog policy does not answer them. Downloads stay under Aperture's private-artifact policy; clients cannot change that policy. Completed files appear in `session.downloads` with an Aperture artifact ID. Clients receive no download file or download events through this connection under the managed download contract. Both qualification tests click a synthetic download on `/lab` and check this behavior; both attachment cases failed before completing those checks in the retained run. Proxy interception, service-worker identity and unexecuted engine/display gates remain unqualified. See the [practice guide](guide.md#external-control) and [parent-only qualification suite](../tests/external/README.md).
