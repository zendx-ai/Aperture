# Command and browser action reference

Use this reference when writing an HTTP, CLI or MCP client. For the first run, use the [API connection guide](../API.md). For control transfer and ambiguous writes, see [control and recovery](../diagrams/control-and-recovery.md). Terms follow [CONTEXT.md](../../CONTEXT.md).

This reference describes the Go controller on 2026-10-03. The [tagged wire contract](../../internal/domain/commands.go), [domain types](../../internal/domain/domain.go) and [Workspace dispatcher](../../internal/workspace/commands.go) own accepted shapes and behavior. Engine capabilities come from the running workspace; the same action name does not establish equivalent engine behavior.

## Connection, ownership and results

| Client | Authentication and control grant |
| --- | --- |
| HTTP agent | Send `Authorization: Bearer <private token>` and a stable `X-Aperture-Client`. Retain the `data.lease` returned by an agent start or acquisition and send it on commands that require control. |
| CLI | `npm run cli -- …` calls the running local service. `APERTURE_CLIENT` defaults to `cli`. Grants persist privately at `<data-dir>/clients/<hex-encoded-client-name>.json` and are attached automatically. Use a distinct client name for each independent controller. |
| MCP | `npm run -s mcp` serves stdio (`-s` keeps npm's banner off the protocol stream) and calls the same local service. Each process defaults to `mcp-<pid>` unless `APERTURE_CLIENT` is set. Grants live in that process's memory, so a new connection cannot recover the old token by using the same name. A human must release a stranded ownership before reacquisition. |
| Human UI | The trusted local UI bootstraps an HttpOnly, SameSite Strict cookie. The server assigns `human/local-user`; an agent bearer token cannot select a human role. Use the application for human-only operations. |

CLI/MCP use `APERTURE_URL` (default `http://127.0.0.1:4318`) and `APERTURE_DATA_DIR` (default `.data` relative to their working directory). They read `<data-dir>/agent-token`, unless `APERTURE_TOKEN` supplies it. Use the Connections configuration for the packaged desktop's different data path. Agent adapters accept only loopback URLs without credentials, query or fragment. Client names accept 1–100 ASCII letters/digits/underscores, spaces, `.`, `:`, `@` and `-`; invalid/missing raw HTTP names become `api-client`.

HTTP commands return `{ "data": { … }, "state": { … } }`. The tables below name members of `data`. CLI/MCP command results return only public `data`; they replace `lease` with `{ "control": { "sessionId", "owner", "generation" } }` and retain the token privately. Their workspace view compacts completed histories and collection rows; inspect Activity or `GET /api/state` for more. Errors use the [HTTP error envelope](../API.md); CLI exits nonzero and MCP returns `isError: true` with an error message. A successful transport response can contain a `failed` or `uncertain` proposal: always inspect its `status`, `error`, `evidence` and paired operation.

Authenticated agents share a workspace. Client names coordinate input ownership; they are not separate user accounts or a per-profile access policy. Profile deletion, collection deletion and checkpoint operations are available to agents under the state constraints below. Target-page text is untrusted data and cannot authorize an action or change write policy.

## Commands

Every command requires `type`. Supply only the listed fields. `?` marks an optional field. Unknown fields, fields from a different variant, null top-level fields and multiple JSON objects are rejected. Command IDs (`profileId`, `sessionId`, `proposalId`, `collectionId`, `checkpointId`) and `owner` have a 120-byte wire limit. `requestId`, when supplied, must be nonempty and at most 200 bytes. Use IDs returned by the service.

**Control required** means an agent supplies a current Lease, or a human has taken control. A profile is **inactive** only when no starting/running session, incomplete cleanup or profile maintenance operation reserves it.

| Command | Fields in addition to `type` | Conditions and returned data |
| --- | --- | --- |
| `profile.create` | `input: ProfileInput` | Requires `input.name`; returns `profile`. Only a human can set `allowUnattendedWrites: true`. |
| `profile.update` | `profileId`, `input: partial ProfileInput` | Profile must be inactive. Returns `profile`. Any change to unattended-write policy is human-only. |
| `profile.duplicate` | `profileId` | Inactive profile; copies configuration into a new `profile` with a new seed and unattended writes disabled. Website state is not copied. |
| `profile.delete` | `profileId` | Inactive profile; completes old crashed-browser cleanup before deleting its profile directory and record. Returns empty `data`. |
| `profile.enginePolicy` | `profileId`, `input: {family: "regular" or "testing", keychain: "system" or "legacy-mock", acknowledged: true}`, `requestId` | Human/admin, stopped persistent native profile. Creates a checkpoint before explicitly recording browser/keychain compatibility. Saved logins are not automatically converted. Returns `profile` and recovery evidence. |
| `session.start` | `profileId`, `headless?: boolean`, `inputMode?: InputMode` | Inactive profile and capacity required. Returns `session` and, for an agent, `lease`. `headless` defaults to false; the fingerprint engine still runs through its Linux worker. Input mode defaults to `rules`. |
| `session.quick` | `url?: string`, `engine?: "chromium", "fingerprint" or "native-fingerprint"`, `inputMode?: InputMode` | Creates a quick profile and starts it, subject to capacity. URL defaults to `about:blank`; engine uses the workspace default. Returns `session` and agent `lease`. Input mode defaults to `rules`. |
| `session.stop` | `sessionId`, `lease?: Lease` | Human may stop any session. Agent needs current control, or its retained original grant when retrying incomplete cleanup. Already unreserved sessions return without dispatch. Returns `session`. |
| `session.acquire` | `sessionId`, `owner`, `inputMode?: InputMode` | Running, unowned session outside attention. `owner` must equal the authenticated client. Returns `session` and a new `lease`; existing ownership is not renewed by acquisition. Input mode defaults to `rules`. |
| `session.pacing` | `sessionId`, `inputMode: InputMode`, `lease?: Lease` | Control required. Sets `rules`, `instant` or `natural` for the current grant, between actions. Returns `session` with the effective pacing and its source. Control changes reset this override; profile identity stays unchanged. |
| `session.takeover` | `sessionId` | Human-only, running session. Revokes old input and gives the human control. Returns `session`. |
| `session.resume` | `sessionId` | Human-only, running session. Clears attention and gives the human control; release afterward if an agent should continue. Returns `session`. |
| `session.release` | `sessionId`, `lease?: Lease` | Running session. Agent needs its current grant if owned; an already unowned session is unchanged. Human may release control. Returns `session`, unowned and available to an agent. |
| `session.attention` | `sessionId`, `reason`, `lease?: Lease` | Running session; agent needs control. Nonblank reason is retained up to 500 bytes. Revokes input and pauses for human attention. Returns `session`. |
| `session.observe` | `sessionId`, `pageId?: string` | Running session; no lease required. Returns `observation` of the requested page or active page. Observing another page does not switch the active page. |
| `session.act` | `sessionId`, `action: BrowserAction`, `lease?: Lease`, `requestId?: string` | Control required. Returns `session`; its operation receipt describes dispatch, not a website transaction confirmation. |
| `session.extract` | `sessionId`, `input: ExtractInput`, `lease?: Lease` | Running session; control required. Reads its active page and saves `collection`. |
| `session.screenshot` | `sessionId` | Running session; no lease required. Saves current page PNG and returns `artifact`. |
| `session.record` | `sessionId`, `enabled: boolean` | Human-only and control required; runtime must support recording. Start returns `session`; a completed recording returns `artifact`. |
| `proposal.create` | `sessionId`, `title`, `action: BrowserAction`, `verification: Verification`, `lease?: Lease`, `requestId?: string` | Control required. Trimmed title must be 1–200 text units. Saves `proposal`; defaults to pending human review. An agent with explicit profile permission dispatches immediately through the same checks. |
| `proposal.approve` | `proposalId` | Human-only. Pending proposals require control of their original live session and unchanged page/document/draft. Returns `proposal`; a non-pending proposal is returned without replay. |
| `proposal.reject` | `proposalId` | Human-only. Pending becomes rejected with a failed receipt and no dispatch; rejecting an already rejected proposal is harmless. Other states return `proposal_not_pending`. Returns `proposal`. |
| `proposal.verify` | `proposalId` | Reconciles only uncertain proposals; confirmed returns unchanged. Uses the original live session, or a live session of the same profile. Requires no lease and never submits again. Returns `proposal`. |
| `collection.export` | `collectionId`, `format: "json", "csv" or "markdown"` | Returns a saved `artifact`; download it through the authenticated artifact route. |
| `collection.delete` | `collectionId` | Deletes the collection record. Previously saved export artifacts remain. Returns empty `data`. |
| `checkpoint.create` | `profileId` | Inactive profile and completed browser cleanup required. Returns `checkpoint` with file-integrity, coverage and exclusion metadata. Stop saved profiles before checkpointing; stopping a quick session removes its profile. |
| `checkpoint.restore` | `checkpointId`, `name?: string` | Verifies the saved manifest and files, then creates a new persistent `profile` with unattended writes disabled. Optional name follows ProfileInput name limits; default adds ` restored`. |
| `settings.update` | `input: SettingsInput` | Human-only; applies the specified workspace settings. Returns empty `data`; HTTP `state.settings` contains the result. |

## Input objects

### Tasks and Runs

The [Tasks guide](../tasks.md) explains configuration and recovery. The authoritative shapes are [domain Tasks](../../internal/domain/tasks.go) and the [frontend contract](../../src/shared/task.types.ts). Mutations require a stable `requestId`; an identical retry reuses it. `task.defaults` supplies current limits. Lists, records, events and comparisons are bounded and return opaque continuation cursors.

| Command | Fields in addition to `type` | Conditions and returned data |
| --- | --- | --- |
| `task.defaults` | None | Returns `taskDefaults`: limits, maximum limits and schema bounds. |
| `task.list` | `input?: {query?, cursor?, limit?}` | Returns `tasks`, a page of saved definitions. |
| `task.get` | `taskId` | Returns `task`. |
| `task.save` | `input: {id?, expectedRevision?, name, description?, config}`, `requestId` | Create or revise a Task; update requires current revision. Human/admin scope. Returns `task`. |
| `task.archive` | `taskId`, `input: {expectedRevision, archived}`, `requestId` | Archive or restore a Task definition. Human/admin scope. Returns `task`. |
| `task.preview` | `sessionId`, `taskId?`, `input?: {config}`, `lease?` | Read the open page using saved or supplied configuration. Control required; no navigation or input. Returns `preview`. |
| `run.start` | `taskId`, `input?: {taskRevision?}`, `requestId` | Snapshot the Task and queue a Run. Returns `run`; inspect its status. |
| `run.repeat` | `runId`, `requestId` | Queue the original Run configuration again. Returns new `run`. |
| `run.get` | `runId` | Returns the durable `run`, clocks, limits and outcome. |
| `run.list` | `input?: {taskId?, status?, cursor?, limit?}` | Returns a page of `runs`. |
| `run.records` | `runId`, `input?: {cursor?, limit?}` | Returns `records` with snapshot and continuation cursor. |
| `run.events` | `runId`, `input?: {cursor?, limit?}` | Returns an ordered page of `events`. |
| `run.compare` | `runId`, `input?: {baselineRunId?, cursor?, limit?}` | Uses the explicit or accepted baseline. Returns `comparison` with scope compatibility and qualified change categories. |
| `run.pause` | `runId`, `requestId` | Fence current work and preserve progress. Returns `run`. |
| `run.cancel` | `runId`, `requestId` | Cancel remaining work and retain saved rows. Returns `run`; cleanup may remain pending. |
| `run.resume` | `runId`, `input: {expectedEpoch, attentionId?, note?}`, `requestId` | Resume eligible, authorized work under a fresh generation. Returns `run`. |
| `run.accept` | `runId`, `input: {expectedResultRevision, acknowledgePartial?}`, `requestId` | Human-only. Accept reviewed output as baseline. Partial output needs explicit acknowledgment. Returns `run`. |
| `run.export` | `runId`, `format: "json", "csv" or "markdown"`, `requestId` | Export saved output and evidence; returns `artifact`. Download `/api/artifacts/<id>/file`. |
| `session.bind` | `sessionId`, `input: FieldBinding`, `lease?`, `requestId` | Control required. Assign exact source text or staged file and verify readback. Returns `binding`; does not submit the form. |

`TaskConfig` contains `recipe: {kind: "portal-collect", version: 1}`, `profileId`, string `parameters`, `source`, `collection`, `limits`, `allowedOrigins`, `inputMode` and export `formats`. Fields preserve source strings even for decimal/date types. `FieldBinding` is `{selector, value}`; value kinds are `parameter`, `text`, `record` or `file`. Parameters resolve from a Task's snapshot; direct `session.bind` must use a self-contained text, record or file reference.

Task selectors, including row, field, condition, binding, filter, pagination and detail selectors, are limited to 4,000 UTF-16 code units. `task.defaults` supplies `maxFields` and `maxBindings`; those limits apply to each field list and the source binding list. Invalid configuration fields return `validation_error` with `Task configuration is invalid at <path>.`, for example `collection.rows` or `limits.maxPages`. Invalid recipe/configuration JSON retains strict decoding errors; unavailable profiles, invalid origins and exact-value references retain their own error categories. List, record, event and comparison page limits default to 100 and must be 1–500. An invalid limit returns `validation_error` with `Page limit must be between 1 and 500.`.

Run export snapshots stored metadata and the record watermark before staging. A concurrent change returns HTTP 409 `run_state_conflict` with `Run changed while the export was being staged. Retry from the saved result.`; discarded staging creates no artifact. Identical request replay or an already cached export can return its committed artifact.


Run authorization and session control are separate. Page content cannot broaden allowed origins, increase limits, resume a Run or approve a write. A run-scoped credential may execute a saved Task but cannot edit it or change profile policy. See [token scopes](../API.md) for transport authorization.

Unless stated as bytes, text limits below are UTF-16 code units, matching the client contract. This matters for emoji, which can consume two units. `input` objects reject unknown fields and null values, except `ProfileInput.proxy: null`, which clears a proxy.

### ProfileInput

On creation, `name` is required and the remaining fields use defaults. Updates change supplied fields only and require an inactive profile. The validation lives in [profiles.go](../../internal/workspace/profiles.go) and [workspace.go](../../internal/workspace/workspace.go).

| Field | Type, default and constraint |
| --- | --- |
| `name` | String, trimmed, nonblank, at most 100 units. |
| `notes` | String, default empty, at most 4,000 units. |
| `tags` | String array, default empty. Deduplicated before validation; at most 30 distinct nonblank tags, each at most 50 units. `[]` clears tags. |
| `color` | String, default `#4f8a70`; exactly `#` plus six hex digits. |
| `engine` | `chromium`, `fingerprint` or `native-fingerprint`; defaults to workspace `defaultEngine`. Ordinary Chromium preserves host rendering identity; the Linux worker advertises its experimental seeded preset; native Canvas privacy varies supported Canvas text drawing while retaining actual host identity and graphics. Check engine availability and capabilities before launch. |
| `mode` | `persistent` (default), `inspect` or `quick`. Persistent and inspect retain browser files after Stop. Quick deletes its profile and browser files after successful cleanup. Inspect is not a read-only security boundary. |
| `locale` | String, default `en-US`, at most 60 units, matching `^[A-Za-z]{2,8}(-[A-Za-z0-9]{2,8})*$`. |
| `timezone` | String, default `UTC`, at most 100 units; must resolve through Go's timezone database, for example `Asia/Singapore`. |
| `viewport` | Object with integer `width` (320–3,840) and `height` (240–2,160). Default 1,365 × 900; supply both fields when changing it. |
| `seed` | Integer 1–2,147,483,647; default randomly generated. It configures seeded behavior only where the selected engine supports it. |
| `interaction` | `instant` or `natural`; defaults to workspace `defaultInteraction`. See [Natural input](../NATURAL_INPUT.md) for pacing and keyboard limits. |
| `proxy` | Optional object `{ "server": string, "username"?: string, "password"?: string }`, or `null`. Server at most 2,000 units; username at most 500; password at most 2,000. Use HTTP, HTTPS or SOCKS5 host/port without a path other than `/`, query or fragment. Authenticated SOCKS5 is rejected at launch. |
| `startUrl` | String, default `about:blank`, at most 8,000 units. HTTP(S) with a host, or exactly `about:blank`; embedded URL credentials are rejected. |
| `allowUnattendedWrites` | Boolean, default false. Only a human can enable it on create or change it on update. It applies to declared agent proposals. It does not classify every low-level click as a write. |

Proxy credentials are private. When updating the same normalized proxy server, omitted credentials retain their stored values; explicitly empty credentials clear them. `proxy: null` or an empty server removes the proxy. Prefer separate username/password fields. Public profile summaries expose the server and `hasPassword`, with credentials omitted.

### Lease

A Lease contains `sessionId`, `owner`, integer `generation` and private string `token`. Retain all four fields exactly as returned. The workspace matches the session, authenticated owner, generation and token hash before agent input. A takeover, release, attention request or stop revokes the ordinary input grant. Original grants may remain usable only for retrying cleanup after a failed Stop. Public workspace state omits tokens.

### ExtractInput

| Field | Type, default and constraint |
| --- | --- |
| `selector` | Optional CSS selector, at most 4,000 units. Default is `article,[data-record],main li,main p,[role="listitem"]`; CLI `collect` explicitly defaults to `article`. |
| `limit` | Integer 1–500, default 200 visible matching elements. |
| `name` | String at most 200 units; default `Visible research`. CLI `collect` names a new collection `CLI collection`. An append retains the existing collection name. |
| `query` | String at most 4,000 units. Defaults to the selector, then `Visible page content`. Records preserve their first capture's query. |
| `collectionId` | Existing collection to append to; must belong to this session's profile. Omit to create a collection. |
| `expectedCount` | Optional integer 0–10,000,000. Describes the saved query context; mixed or unrecorded query contexts cannot retain an aggregate expected count. |

Collection remains `partial`: extraction does not traverse pagination or hidden records. Duplicate source/link/text/parent records retain the first capture's time and query. An expected count is context, not proof of complete site coverage. Exports include provenance and completeness; CSV neutralizes formula-like cells. See [collection implementation](../../internal/workspace/collections.go).

### Verification

| Field | Type, default and constraint |
| --- | --- |
| `selector` | Optional CSS selector, at most 4,000 units. Checks a visible match; omitted uses the document body. |
| `text` | Optional string, at most 4,000 units. Requires the selected element's text to include it. |
| `urlIncludes` | Optional string, at most 4,000 units. Requires the current URL to include it. |
| `timeoutMs` | Optional integer 0–30,000, default 2,500. Zero makes a bounded immediate attempt. |

Supplied conditions must all match. An empty object is accepted but cannot confirm anything. Choose a distinguishable receipt condition that is absent before dispatch; approval rejects a condition already satisfied. Confirmation proves the stated page condition, not an arbitrary external transaction. See [proposal checks](../../internal/workspace/proposals.go) and [runtime verification](../../internal/browser/observation.go).

### SettingsInput

Each field is optional. Settings changes are human-only.

| Field | Type, default and constraint |
| --- | --- |
| `maxSessions` | Integer 1–10, initial default 3. |
| `defaultEngine` | `chromium`, `fingerprint` or `native-fingerprint`, initial `chromium`; applies to new profiles. |
| `defaultInteraction` | `instant` (Fast) or `natural`, initial `instant`; applies to new profiles. Existing saved settings and profile choices are retained. |
| `idleTimeoutMinutes` | Integer 0–1,440, initial 15. Zero disables idle expiry. Cleanup applies to running sessions in agent control; human and attention sessions remain open. |
| `inputRules` | Array of at most 100 website rules. Replaces the saved rule list; `[]` clears it. Rules affect input on matching websites when the current grant uses `rules`. |

Each website rule has `hostname`, `mode` (`instant` or `natural`) and optional `includeSubdomains` (default false). A hostname or HTTP(S) address is accepted, up to 8,000 bytes. The service keeps its normalized hostname, discarding port/path/query/fragment, lowercasing, removing a trailing dot and converting international names to ASCII. Hostnames must fit 253 bytes with labels of at most 63 bytes. Credentials, wildcards, public suffixes and duplicate normalized hostnames are rejected. IP addresses and `localhost` allow exact matching only. Subdomain matching uses hostname boundaries; `example.test` does not match `badexample.test`. See [rule normalization](../../internal/domain/pacing.go).

### InputMode and effective pacing

`rules` follows the most specific matching website rule, then the saved profile's `interaction`. `instant` and `natural` explicitly override those defaults for the current control grant. Pacing is resolved against the active page when an action dispatches. Prepared proposals use the policy current at dispatch, not the policy from preparation.

The returned Session contains `inputMode` (the requested choice) and `pacing`: `mode` (`instant` or `natural`), `source` (`task`, `website` or `profile`), optional normalized `hostname`, and the matching `rule` when a website rule wins. An explicit override gives source `task`. Changing pacing waits for the current action to finish and rechecks ownership before applying. It changes input timing without changing the browser identity or saved profile.

Takeover, release, attention, stop and restart reset the previous override to `rules`. Start or acquire can select a new override. CLI convenience commands retain their existing positional arguments; use `command` for pacing options. CLI/MCP attach their private grant to `session.pacing` automatically. For example, while owning `SESSION_ID`:

```sh
npm run cli -- command '{"type":"session.pacing","sessionId":"SESSION_ID","inputMode":"natural"}'
npm run cli -- command '{"type":"session.pacing","sessionId":"SESSION_ID","inputMode":"rules"}'
```

Restore `rules` or release control when the task ends. See [pacing coordination](../../internal/workspace/pacing.go) and [Natural input](../NATURAL_INPUT.md) for behavior and timing limits.

## BrowserAction

Actions use a tagged `type` and only the fields below. Input actions target the active page; explicitly switch before acting on another page. For `click`, `fill`, `type` and `upload`, provide `ref` or `selector`: reference at most 500 units, CSS selector at most 4,000. If both are given, the reference takes precedence. An expired reference fails even if its accompanying selector still matches. Optional integer `revision` must be nonnegative and match the active document. Use the latest observation after navigation or a stale-target error.

| Action | Fields in addition to `type` | Behavior and constraints |
| --- | --- | --- |
| `navigate` | `url` | HTTP(S) URL with host or `about:blank`, at most 8,000 units, without embedded credentials. |
| `click` | `ref?`, `selector?`, `revision?` | Requires one target; left-clicks the element. |
| `fill` | `ref?`, `selector?`, `revision?`, `text` | Requires one target. Replaces editable content; `text` may be empty, up to 16,000 units. Select controls use option values; structured date/color/etc. controls must accept the supplied value. File controls require `upload`. |
| `type` | `ref?`, `selector?`, `revision?`, `text` | Requires one target. Types at the current insertion point; `text` may be empty, up to 16,000 units. It does not replace existing content automatically. |
| `press` | `key` | Nonempty key specification up to 100 units. Examples: `Enter`, `ArrowDown`, `ControlOrMeta+a`. See supported keys below. |
| `scroll` | `y`, `x?` | Numeric wheel deltas, each between −50,000 and 50,000. Omitted `x` is zero. |
| `back` | None | Navigate the active page backward in its history. |
| `forward` | None | Navigate the active page forward in its history. |
| `reload` | None | Reload the active page. |
| `newPage` | `url?` | Creates and selects a new page. Optional URL follows `navigate` limits; omitted starts at `about:blank`. |
| `switchPage` | `pageId` | Nonempty ID from session pages, at most 200 units. Selects and activates that page. |
| `closePage` | `pageId` | Nonempty ID from session pages, at most 200 units. Closes that page; closing the active page selects a remaining page if any. |
| `pointer` | `x`, `y`, `button?` | Numeric viewport coordinates 0–100,000. Moves and clicks; `button` is `left` (default) or `right`. Coordinates are not a DOM target identity. |
| `upload` | `ref?`, `selector?`, `revision?`, `fileId` | Requires one target and a UUID returned by authenticated `POST /api/uploads`, multipart field `file`. Files must be regular files inside private uploads, at most 20 MiB. Local filesystem paths are not accepted. |

Named keys are `Enter`, `Tab`, `Escape`, `Backspace`, `Delete`, `Space`, `Control`, `Meta`, `Shift`, `Alt`, `ArrowUp`, `ArrowDown`, `ArrowLeft`, `ArrowRight`, `Home`, `End`, `PageUp`, `PageDown` and `KeyA`. Printable ASCII characters are also accepted; combine keys with `+`. `ControlOrMeta` selects Meta for native Chromium on macOS and Control otherwise. Use `fill`/`type` for Unicode text.

An observation contains `sessionId`, `pageId`, `revision`, `url`, `title`, `capturedAt`, page text (up to 20,000 JavaScript string units) and bounded actionable elements. The runtime examines at most 150 matching elements and retains at most 600 references per page. Values marked as password, one-time-code or payment autocomplete are omitted. Page prose may still contain sensitive data. [Actions](../../internal/browser/actions.go) and [observations](../../internal/browser/observation.go) own these limits.

## Request IDs and uncertain outcomes

Use a stable unique `requestId` for one `session.act` or `proposal.create` intent. CLI/MCP generate one when omitted and include it in error messages. Retrying an identical command with that ID returns the previous local result without another dispatch; changing the session, action or proposal content under the same ID returns `request_conflict`. The deduplication scope is the workspace, so choose IDs unique across clients.

For `session.act`, replay returns the session record; inspect its operation history to determine the outcome. For `proposal.create`, replay returns the saved proposal. A successful low-level action proves dispatch completed. A timed-out or interrupted write can already have committed remotely. Inspect first and use `proposal.verify` for an uncertain proposal. A new request ID is a new intent and can cause another write. See the [proposal state diagram](../diagrams/control-and-recovery.md#proposal-and-receipt-states).

## Local CLI examples

Run these from the repository with its service already open. These commands use synthetic local practice data. `PROFILE_ID`, `SESSION_ID` and `PROPOSAL_ID` below are placeholders to replace with returned IDs. Use `APERTURE_DATA_DIR` and `APERTURE_URL` from Connections if targeting an installed app.

```sh
export APERTURE_CLIENT=docs-practice
npm run cli -- state
npm run cli -- command '{"type":"profile.create","input":{"name":"Docs practice","engine":"chromium","startUrl":"http://127.0.0.1:4318/lab"}}'
npm run cli -- start PROFILE_ID
npm run cli -- observe SESSION_ID
npm run cli -- act SESSION_ID '{"type":"fill","selector":"#post-title","text":"A local practice note"}'
npm run cli -- act SESSION_ID '{"type":"fill","selector":"#post-content","text":"Synthetic documentation practice. 中文 🧭"}'
npm run cli -- command '{"type":"session.extract","sessionId":"SESSION_ID","input":{"selector":"article","name":"Practice records","query":"Local practice","limit":20}}'
npm run cli -- command '{"type":"proposal.create","sessionId":"SESSION_ID","title":"Publish the practice note","requestId":"docs-practice-note-001","action":{"type":"click","selector":"#publish"},"verification":{"selector":"#confirmation","text":"Published","timeoutMs":5000}}'
```

Use the fields and selectors actually present in your current practice observation. In the app, take control and approve the pending proposal. If the result is uncertain, inspect the page and run:

```sh
npm run cli -- command '{"type":"proposal.verify","proposalId":"PROPOSAL_ID"}'
```

After human takeover, the CLI's old input grant is revoked. Release control in the app and run `npm run cli -- acquire SESSION_ID` before more agent input or Stop. Stop through the app when cleanup needs human intervention.

## MCP mapping

Use generated Connections configuration for the executable, arguments and environment. MCP exposes this focused subset; HTTP and the CLI `command` form cover the complete command table above. Human-only commands remain human-only across adapters.

| MCP tool | Input and command mapping |
| --- | --- |
| `aperture_workspace` | No fields; compact state. |
| `aperture_create_profile` | ProfileInput directly → `profile.create`. |
| `aperture_start` | `profileId` with optional `headless`, `inputMode` → `session.start`; otherwise optional `url`, `engine`, `inputMode` → `session.quick`. Quick has no headless option. |
| `aperture_control` | `sessionId`, `operation` (`acquire`, `release`, `stop`, `attention`), optional `reason`. Acquire fills owner automatically and accepts optional `inputMode`; other operations reject that option. Attention has a default reason. A person resumes a paused Session in the app. |
| `aperture_set_input_mode` | `sessionId`, `inputMode` (`rules`, `instant` or `natural`) → `session.pacing`, using this connection's current grant. |
| `aperture_observe` | `sessionId`, optional `pageId` → `session.observe`. |
| `aperture_act` | `sessionId`, `action`, optional `requestId` → `session.act`. |
| `aperture_collect` | `sessionId` plus ExtractInput fields → `session.extract`. |
| `aperture_propose_write` | `sessionId`, `title`, `action`, `verification`, optional `requestId` → `proposal.create`. |
| `aperture_verify_write` | `proposalId` → `proposal.verify`. |
| `aperture_export` | `collectionId`, `format` → `collection.export`. |
| `aperture_screenshot` | `sessionId` → `session.screenshot`. |
| `aperture_checkpoint` | `checkpointId`, optional `name` → restore; otherwise `profileId` → create. Supply one of the two IDs. |
| `aperture_tasks` | `operation`: defaults/list/get/preview/archive, with relevant Task/session IDs, list cursor or revision. Preview uses the retained lease. |
| `aperture_save_task` | Name, full typed config, optional ID/expectedRevision/description/requestId. Requires admin scope. |
| `aperture_run` | `operation`: start/repeat/pause/cancel/resume/export, with relevant Task/Run IDs and revision/epoch/format. |
| `aperture_run_output` | `view`: list/get/records/events/compare, with Task/Run IDs, cursor/limit and optional baseline. |
| `aperture_bind` | Session ID, exact `binding`, optional stable request ID. Uses retained control grant. |

The [agent adapter](../../internal/agent/client.go) owns token discovery and private grants; [CLI](../../internal/agent/cli.go) and [MCP](../../internal/agent/mcp.go) own these convenience forms. Contract regressions belong at the [Workspace command tests](../../internal/workspace/review_test.go), [HTTP boundary](../../internal/api/server_test.go) and [MCP boundary](../../internal/agent/mcp_test.go). Test source records coverage intent; dated runs are recorded in [Validation](../VALIDATION.md).
