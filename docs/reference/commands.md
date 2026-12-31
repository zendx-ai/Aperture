# Command and browser action reference

Use this reference when writing an HTTP, CLI or MCP client. For the first run, use the [API connection guide](../API.md). For control transfer and ambiguous writes, see [control and recovery](../diagrams/control-and-recovery.md). Terms follow [CONTEXT.md](../../CONTEXT.md).

This reference describes the current source contract, including the wave 2 implementations. Source availability is separate from qualification in an engine, desktop package or external client; consult the [support matrix](../SUPPORT.md) and dated ticket evidence. A runtime that lacks an optional capability can return `not_implemented` or an engine-specific unsupported error. The [tagged wire contract](../../internal/domain/commands.go), [domain types](../../internal/domain/domain.go) and [Workspace dispatcher](../../internal/workspace/commands.go) own accepted shapes and behavior. Engine capabilities come from the running workspace; the same action name does not establish equivalent engine behavior.

## Connection, ownership and results

| Client | Authentication and control grant |
| --- | --- |
| HTTP agent | Send `Authorization: Bearer <private token>` and a stable `X-Aperture-Client`. Retain the `data.lease` returned by an agent start or acquisition and send it on commands that require control. |
| CLI | `npm run cli -- …` calls the running local service. `--client NAME` overrides `APERTURE_CLIENT`, which defaults to `cli`. Grants persist at `<data-dir>/clients/<credentialId>/<hex-encoded-client-name>.json` with mode 0600. A process holds the client owner lock for its load-request-save transaction. Valid grants are reused without rotation; a live MCP owner's grants cannot be borrowed. |
| MCP | `npm run -s mcp` serves stdio (`-s` keeps npm's banner off the protocol stream) and calls the same local service. `mcp --client NAME` overrides `APERTURE_CLIENT`, which defaults to `mcp`. It holds the credential/client owner lock until exit and recovers eligible sessions with saved grants at startup. A conflicting instance can read state but cannot start, acquire, recover or send leased commands. Set a distinct client name for each independent controller. |
| Human UI | The trusted local UI bootstraps an HttpOnly, SameSite Strict cookie. The server assigns `human/local-user`; an agent bearer token cannot select a human role. Use the application for human-only operations. |

CLI/MCP use `APERTURE_URL` (default `http://127.0.0.1:4318`) and `APERTURE_DATA_DIR` (default `.data` relative to their working directory). Token precedence is `APERTURE_TOKEN`, then `APERTURE_TOKEN_FILE`, then `<data-dir>/agent-token`. An explicitly configured missing, empty or unreadable file fails without fallback. **Connections → Connect a client** creates a reusable scoped token file and sets a stable client label. Use the [client setup guide](../agents-setup.md) for formats and installation. Agent adapters accept only loopback URLs without credentials, query or fragment. Client names accept 1–100 ASCII letters/digits/underscores, spaces, `.`, `:`, `@` and `-`; invalid/missing raw HTTP names become `api-client`.

`aperture doctor [--project ABSOLUTE_FOLDER]` and `aperture cli doctor` check the connection without launching a browser or changing grant/client/configuration files. The diagnostic MCP mode lists tools, but refuses every tool call and takes no owner lock or grants. Failures include a fix and make doctor exit nonzero; missing optional client configurations skip.

The UI keeps command requests open until they settle. After 30 seconds their pending controls show "Still working". Read requests may time out. A launch rejected for invalid browser preferences keeps the actionable instruction to repair the profile's `Default/Preferences`; the server log records the underlying cause without the workspace path.

HTTP commands return `data` and normally a `state` summary. All commands accept `omitState?: boolean`. CLI and MCP set this by default. A committed action also omits the summary if it cannot be read. Keep the receipt and refresh with `GET /api/state`. The tables below name members of `data`. CLI/MCP command results return only public `data`; they replace `lease` with `{ "control": { "sessionId", "owner", "generation" } }` and retain the token privately. Workspace collections contain summaries with `recordCount`, never rows. Read rows through `collection.records` and history through `operation.list`. Errors use the [HTTP error envelope](../API.md); CLI exits nonzero and MCP returns `isError: true` with an error message. On partial `session.batch` failure, HTTP/CLI/MCP errors preserve `operationId` and `batch: { completed, total }`. A successful transport response can contain a `failed` or `uncertain` proposal: always inspect its `status`, `error`, `evidence` and paired operation.

Authenticated agents share a workspace. Client names coordinate input ownership; they are not separate user accounts or a per-profile access policy. Profile deletion, collection deletion and checkpoint operations are available to agents under the state constraints below. Target-page text is untrusted data and cannot authorize an action or change write policy.

## Commands

Use the exact field names shown here. Repeated command or action fields are rejected, including equivalent escaped names. Profile, saved connection, template and workspace settings also reject duplicate or miscapitalized configuration fields. An omitted field in a partial edit leaves that setting untouched. Send a documented clear value to remove it.

Every command requires `type` and optionally accepts `omitState?: boolean`. Supply only the listed fields. `?` marks an optional field. Unknown fields, fields from a different variant, null top-level fields and multiple JSON objects are rejected. Command IDs (`profileId`, `sessionId`, `proposalId`, `collectionId`, `checkpointId`) and `owner` have a 120-byte wire limit. `requestId`, when supplied, must be nonempty and at most 200 bytes. Use IDs returned by the service.

**Control required** means an agent supplies a current Lease, or a human has taken control. A profile is **inactive** only when no starting/running session, incomplete cleanup or profile maintenance operation reserves it.

| Command | Fields in addition to `type` | Conditions and returned data |
| --- | --- | --- |
| `profile.keep` | `profileId`, `name`, `requestId` | Admin. Save a Quick session as a persistent profile before Stop. |
| `account.find` | `input: {platform, username?, email?}` | Read. Match an account to saved profiles using a platform and at least one exact identifier. The desktop can also use the separate human-only `{query}` form. Returns `accountMatches`. |
| `account.list` | `profileId` | Admin. Read the selected profile’s private `accounts` list, including any required exit IP and recorded launch check. |
| `account.save` | `profileId`, `input: {platform, username?, email?, id?, expectedRevision?}` | Admin. Add a label or replace one by ID and revision. Returns the updated `accounts` list. |
| `account.remove` | `profileId`, `input: {id, expectedRevision}` | Admin. Remove only this label. Returns the remaining `accounts` list. The website and browser session are unaffected. |
| `profile.create` | `input: ProfileInput` | Requires `input.name`; returns `profile`. Supports `proxyId` or `proxyLine` (not both), `groupId`, `expectedProxyIp`, `strictProxy` and `geolocation`. Only a human can set `allowUnattendedWrites: true`. |
| `profile.update` | `profileId`, `expectedProfile?`, `input: partial ProfileInput` | Profile must be inactive. Returns `profile`. Changing unattended-write policy or disabling `strictProxy` is human-only. |
| `profile.duplicate` | `profileId` | Inactive profile; copies configuration into a new `profile` with a new seed and unattended writes disabled. Website state is not copied. |
| `profile.delete` | `profileId` | Alias of `profile.trash`. Moves an inactive profile to Trash, keeps its files and returns `profile`. Use `profile.purge` for permanent deletion. |
| `profile.enginePolicy` | `profileId`, `input: {family: "regular" or "testing", keychain: "system" or "legacy-mock", acknowledged: true}`, `requestId` | Human-only, stopped persistent native profile. Creates a checkpoint before explicitly recording browser/keychain compatibility. Saved logins are not automatically converted. Returns `profile` and recovery evidence. |
| `session.start` | `profileId`, `expectedProfile?`, `pageLoading?: PageLoading`, `preset?: "minimal-ssr" or "direct-static"`, `display?: "window" or "background" or "headless"`, legacy `headless?: boolean`, `inputMode?: InputMode`, `dialogs?: "auto" or "attention"`, `allowedOrigins?: string[]`, `consoleCapture?: boolean`, `capture?: CapturePolicy`, `waitMs?: 0..60000` | Optional [capture](../response-evidence.md) requires admin and explicit allowed origins. Optional `preset` or `pageLoading` overrides loading for this session (`run` scope) without mutating the saved profile; `directStatic` / `direct-static` is rejected while `strictProxy: true`. Inactive profile and capacity required. Server-side `waitMs` queues capacity admission and retries atomically until a slot is free or the bounded wait expires.` Human default is `window`; agent default is `headless`; Task Runs keep `window`. Check engine `displayModes`. An unsupported choice returns `display_unsupported` with a failed start receipt before launch. Returns `session` with display, identity coverage and geometry, and agent `lease`. Input mode defaults to `rules`. |
| `session.quick` | `pageLoading?: PageLoading`, `url?: string`, `engine?: "chromium", "fingerprint" or "persona-chromium"`, `display?: "window" or "background" or "headless"`, legacy `headless?: boolean`, `inputMode?: InputMode`, `dialogs?: "auto" or "attention"`, `allowedOrigins?: string[]`, `consoleCapture?: boolean`, `capture?: CapturePolicy`, `preset?: "minimal-ssr" or "direct-static"`, `waitMs?: 0..60000` | Optional [capture](../response-evidence.md) requires admin and explicit allowed origins. `preset:"minimal-ssr"` applies the warm-after-challenge bandwidth preset (blocks scripts/styles/fonts, placeholders images and blocks media; keeps document/XHR/fetch). `preset:"direct-static"` opts in to credentialless direct-static loading (`image`, `media`, `font`, `stylesheet`) bypassing the proxy on non-`strictProxy` sessions. `waitMs` queues capacity server-side. Creates a disposable profile and starts a Quick session with the same display defaults and checks as `session.start`. URL defaults to `about:blank`; engine uses the workspace default. Returns `session` and agent `lease`. |
| `session.show` | `sessionId` | Human-only. Activates an existing native window or background window and re-verifies its content geometry. Returns `session`. Headless sessions and the Xvfb worker return `display_unsupported`. |
| `cache.stats` | None | Read aggregate in-memory public GET cache statistics. See [cache accounting](../page-loading.md#public-read-cache). |
| `persona.list` | None | Read. Returns compact `personas` summaries and profile reuse counts from the private persona store. |
| `persona.presets` | None | Read. Returns built-in curated Chromium `personaPresets` summaries. |
| `persona.get` | `id` | Read. Returns the full private `persona` document JSON for `id`. |
| `persona.lint` | `input: {policy, profileId?, engine?, engineMajor?, personaId?, proxyVerifiedStatic?}` | Read. Evaluates persona/policy coherence rules and returns `lintFindings`. |
| `persona.import` | `input: PersonaDocument` | Admin. Verifies and saves a captured or exported `PersonaDocument` privately under `personas/`. Returns `personaSummary` and `lintFindings`. |
| `persona.createFromPreset` | `input: {presetId, id?, name?}` | Admin. Materializes a curated preset into the private persona store and returns `personaSummary`. |
| `persona.delete` | `id` | Admin. Deletes an unreferenced persona document; returns `persona_in_use` if referenced by a saved profile. |
| `session.health` | `sessionId` | Read-only runtime/session health inspection. Never mutates session status or leases. Returns `health` with `healthy`, `status` (`running`, `unresponsive`, `crashed`, `starting`, `stopped`), `runtimeReachable`, `recommendation` (`continue`, `wait`, `restart_profile`, `stop`, `start_profile`), `recoverable`, sanitized `targetOrigin`, `lastGoodPage`, and `reason`. |
| `session.waitForChallenge` | `sessionId`, `timeoutMs` (optional 100..120000) | Polls the live challenge watcher until a terminal state. A solved frame is accepted only after live inspection confirms the active page is no longer an empty/host-only challenge shell; otherwise the session challenge becomes `manual_attention` with `manualAttention:true`. `unresolved` stays distinct with `manualAttention:true`. Returns `challenge` and `session`; timeout returns `wait_timeout`. |
| `session.fetch` | `sessionId`, `input: FetchInput`, `lease?` | Same-origin in-page GET or POST. `input` accepts `url`, optional `method`, `headers`, `body`, `timeoutMs` (100–60000), `maxBytes` (1–4194304) and `cache`. Ordinary reads retain the session's request context. Set `cache: "public"` for an [anonymous public GET](../page-loading.md#public-read-cache) without custom headers or body. Returns `fetch` with `url`, `status`, `headers`, `body`, `bytes`, `truncated`, `durationMs`, normalized `contentEncoding`, optional `encodedBytes`, `cacheStatus`, `networkStatus` and `savedBytes`. On revalidation or stale fallback, `networkStatus` identifies the actual server reply while `status` describes the returned body. `bytes` counts returned UTF-8 bytes. `encodedBytes` uses available encoded body length, excluding headers. |
| `session.pageLoading` | `sessionId`, `input: {pageLoading?: PageLoading \| null, preset?: "minimal-ssr" \| "direct-static"}`, `lease?` | Live session-level PageLoading update without restarting Chromium. Reinstalls Fetch interception on existing frame targets; existing parsed documents remain, subsequent requests/navigations use the new policy. `{"pageLoading":null}` disables interception; `{"preset":"minimal-ssr"}` applies the warm-after-challenge preset; `{"preset":"direct-static"}` opts in to host-direct static asset loading on non-`strictProxy` proxied sessions (CDNs see host IP). Returns `pageLoading` (null when cleared). Requires a runtime that implements live updates (`not_implemented` otherwise). |
| `profile.cloneWarm` | `profileId` | Admin. Clones a stopped, previously warmed saved profile together with its browser user-data directory (cookies, localStorage, IndexedDB, cached files), excluding Singleton/DevTools transient files. The clone gets a distinct seed/profile ID; bind it to a distinct proxy/sticky session before launch. Returns `profile`. |
| `session.reopen` | `sessionId`, `display: "window" or "background"` | Human-only. Replaces a running headless session after confirmed browser cleanup, on the same profile under human control. Keeps a disposable profile disposable. Refuses a Run controller, a nonterminal owning Run, starting, stopping or cleanup. Open pages and unsaved form input may be lost; the UI asks for confirmation. Returns the new `session`. |
| `session.restart` | `sessionId`, `lease?: Lease`, `waitMs?: 0..60000` | Run. Stops an eligible saved-profile session (running under the caller's lease, or already crashed/stopped cleanly) and launches a fresh session on the same profile, honoring `waitMs` server-side. Refuses disposable profiles, maintenance sessions, active Runs, human/external control, and human-attention holds. Returns the new `session` and `lease`. |
| `session.stop` | `sessionId`, `lease?: Lease` | Human may stop any session. Agent needs current control, or its retained original grant when retrying incomplete cleanup. Already unreserved sessions return without dispatch. Returns `session`. |
| `session.stopIdle` | `input?: {includeAttention?: boolean, idleMinutes?: 0..1440}` | Human-only. Bulk-stops idle reserved agent sessions (and optionally stale `attention` sessions when `includeAttention: true`) while skipping sessions with active input or maintenance tasks. Returns `stopIdle {stopped, skipped, failed?}`. |
| `session.acquire` | `sessionId`, `owner`, `inputMode?: InputMode` | Running, unowned session outside attention. `owner` must equal the authenticated client. Returns `session` and a new `lease`; existing ownership is not renewed by acquisition. Input mode defaults to `rules`. |
| `session.pacing` | `sessionId`, `inputMode: InputMode`, `lease?: Lease` | Control required. Sets `rules`, `instant` or `natural` for the current grant, between actions. Returns `session` with the effective pacing and its source. Control changes reset this override; profile identity stays unchanged. |
| `session.takeover` | `sessionId` | Human-only, running session. Revokes old input and gives the human control. Returns `session`. |
| `session.resume` | `sessionId`, `to?: "human"` or `"agent"`, `note?` | Human-only. Omitted `to` defaults to human. Return to agent requires attention that interrupted an agent-owned session, including its human takeover. It restores the previous owner and credential with generation + 1 but no lease. The next recover returns the optional note with a stable ID; notes remain readable on the session for 24 hours. |
| `session.release` | `sessionId`, `lease?: Lease` | Running session. Agent needs its current grant if owned; an already unowned session is unchanged. Human may release control. Returns `session`, unowned and available to an agent. |
| `session.attention` | `sessionId`, `reason`, `lease?: Lease` | Running session; agent needs control. Nonblank reason is retained up to 500 bytes. Revokes input and pauses for human attention. Returns `session`. |
| `session.observe` | `sessionId`, `pageId?`, `find?`, `scope?: {ref}` or `{selector}`, `interactiveOnly?`, `maxElements?`, `diff?`, `toFile?` | Running session; no lease required. Returns `observation` of the requested page or active page. Observing another page does not switch the active page. Observation v2 uses filters, frame references, bounded coverage and serialized diff baselines; see [observation options](#observation-options). `toFile: true` requires run authority and registers the full snapshot as a read-authority observation artifact. |
| `session.act` | `sessionId`, `action: BrowserAction`, `expectedTarget?: ExpectedTarget`, `lease?: Lease`, `requestId?: string` | Control required. Returns `session` and `operationId`; its operation receipt describes dispatch, not a website transaction confirmation. |
| `session.batch` | `sessionId`, `input: {actions: BrowserAction[], observe?: ObserveOptions}`, `lease?: Lease`, `requestId?: string` | Control required. Runs 1 to 20 actions sequentially under one control grant, stops on first error, and optionally captures a trailing observation (`data.batch: {completed, total}`). Fails if empty or over 20 actions; an unattended dialog policy inside `actions` requires human authority. On partial failure, `data.batch` and `error.operationId` record how many actions completed; if all actions succeed and trailing observation fails, the operation settles as `succeeded` while returning the observation error with `data.batch`. |
| `pageLoading.preview` | `input: {url, resource, site?, pageLoading?}` | Read. Supply the top-level origin in `site` if any rule uses it. Evaluates a GET locally without sending the request. Returns `decision.action` and a one-based `decision.rule` for an explicit match. |
| `session.overrides` | `sessionId`, `lease?: Lease`, `input: {operation, sourceId?, previewId?, mode?, find?, content?}` | Admin and control. [List, inspect, preview, enable, disable, discard or clear test resources](../page-loading.md#preview-and-enable). Returns `overrides`. Do not retry a lost mutation blindly. |
| `session.rows` | `sessionId`, `input: RowQuery`, `expectedTarget?: ExpectedTarget`, `lease?: Lease` | Run. Requires control. Returns a [live row page](#rowquery) from the active top document. No saved collection. |
| `session.extract` | `sessionId`, `input: ExtractInput`, `expectedTarget?: ExpectedTarget`, `lease?: Lease` | Running session; control required. Reads its active page and returns a `collection` summary with explicit `added` and `duplicates` counts. |
| `session.screenshot` | `sessionId`, `image?: boolean` | Running session; run authority required, no lease required. Saves current page PNG and returns `artifact`. `image: true` also returns a JPEG derived from that PNG with MIME type and dimensions; longest side at most 1568 px, quality 80, never upscaled. |
| `session.record` | `sessionId`, `enabled: boolean` | Human-only and control required; runtime must support recording. Start returns `session`; a completed recording returns `artifact`. The completed artifact reports `skippedFrames` when later frame captures failed; earlier frames are retained. |
| `session.pick` | `sessionId`, `pageId?`, `point: {x, y, pageId, docKey, previewFrameId}` or `ref`, `within?: TaskLocator`, `revision?`, `allowedOrigins?`, `requestId?` | Human-only with live human control. Inspects the previewed document (`DOM.getNodeForLocation` on target root frames and `elementFromPoint` in same-origin iframes/open shadow roots) or observation reference without clicking the target DOM, briefly highlights via overlay, and returns ranked CSS candidates (or row-relative candidates checked across rows when `within` is supplied), match counts, and repeating `rowSuggestions`. Accepts 0–32 canonical `allowedOrigins`; rejects stale previews (`stale_preview`) and non-origin/out-of-scope entries. |
| `proposal.create` | `sessionId`, `title`, `action: BrowserAction`, `verification: Verification`, `lease?: Lease`, `requestId?: string` | Control required. Trimmed title must be 1–200 text units. Saves `proposal`; defaults to pending human review. An agent with explicit profile permission dispatches immediately through the same checks. |
| `proposal.approve` | `proposalId` | Human-only. Pending proposals require control of their original live session and unchanged page/document/draft. Returns `proposal`; a non-pending proposal is returned without replay. Draft checks include the targeted frame for selection and hover. For reviewed clicks, the controller checks the draft again after moving the pointer, then confirms the target at the press location. |
| `proposal.reject` | `proposalId` | Human-only. Pending becomes rejected with a failed receipt and no dispatch; rejecting an already rejected proposal is harmless. Other states return `proposal_not_pending`. Returns `proposal`. |
| `proposal.verify` | `proposalId` | Reconciles only uncertain proposals; confirmed returns unchanged. Uses the original live session, or a live session of the same profile. Requires no lease and never submits again. Returns `proposal`. The session inspected must remain under the same control generation. External control blocks inspection even on a replacement session. |
| `collection.records` | `collectionId`, `input?: {cursor?, limit?}` | Read scope. Returns `collectionRecords: {items, nextCursor, total}`. Default limit 100, maximum 500. |
| `operation.list` | `input?: {cursor?, limit?, status?, sessionId?}` | Read scope. Returns `operations: {items, nextCursor}`, newest first. Default limit 100, maximum 500. |
| `collection.export` | `collectionId`, `format: "json", "csv" or "markdown"` | Returns a saved `artifact`; download it through the authenticated artifact route. |
| `collection.delete` | `collectionId` | Deletes the collection record. Previously saved export artifacts remain. Returns empty `data`. |
| `checkpoint.create` | `profileId` | Inactive profile and completed browser cleanup required. Returns `checkpoint` with file-integrity, coverage and exclusion metadata. Stop saved profiles before checkpointing; stopping a quick session removes its profile. |
| `checkpoint.restore` | `checkpointId`, optional `name: string` | Verifies the saved manifest and files, then creates a new persistent `profile` with unattended writes disabled. Omitting the name keeps the original default with a " restored" suffix. A supplied name must be nonblank and at most 100 units; invalid names return `validation_error` naming `name` over Execute and HTTP. |
| `settings.update` | `input: SettingsInput` | Human-only; updates workspace settings (engine, input, enhanced defaults / `enableAllEnhancedDefaults`, `defaultHardwareMode`, `defaultBehaviorMode`, `defaultMatchProxyTimezone`, `defaultMatchProxyLocale`, echo including optional nullable `echoTimezoneField`, timeout, capacity). Retention settings use `retention.update`; HTTP `state.settings` contains the result. |
| `retention.update` | `input: RetentionSettings` | Admin; configures scheduled daily pruning (`enabled`, default `false`) and positive bounded `1..3650` day windows (`operationsDays`, `runsDays`, `artifactsDays`). Returns `retention`. |
| `retention.preview` | — | Admin; scans settled operations, terminal Runs, and artifacts against retention windows without deleting anything. Returns `retentionPreview` with `previewId`, cutoff timestamp, `policyRevision`, per-kind eligible counts with oldest/newest timestamps, and protected bucket counts with reasons. |
| `retention.prune` | `previewId`, `requestId` | Admin; deletes only items still eligible under `previewId` (even as a confirmed one-off while scheduled retention is off), enforcing `artifactsDays` precedence over Run deletion, preserving replay-prevention tombstones (`replay_expired` / `request_conflict`), skipping newly protected items, recording a durable resumable operation, and returning `retentionPrune`. |

## Wave 2 commands

Authority is checked before dispatch. `requestId` is required wherever listed without `?`.

| Command | Fields besides `type` | Authority and result |
| --- | --- | --- |
| `session.recover` | `sessionId`, `requestId` | Run. Same credential and client must still own a running agent session, without attention, cleanup, external attachment or a Run controller. Cancels and drains old input, rotates the generation and token, then returns `session`, private `lease` and `resumeNotes`. Identical requests privately replay the same grant for ten minutes while valid. Changed payload: `request_conflict`; expired or revoked reply: `replay_expired`. Tombstones remain so the request never executes twice. CLI recover accepts `--request-id ID`; automatic recovery retries a transport failure once with the same ID and excludes release, Stop and attention. Ordinary acquire remains `control_busy`. |
| `session.dialog` | `sessionId`, `dialogId`, `accept: boolean`, `promptText?` | Human-only. Answers the current attention dialog; stale IDs return `stale_dialog`. Leaves control in attention until explicit resume. |
| `session.downloads` | `sessionId` | Read. Returns tracked downloads with status, bytes, suggested name and, on completion, artifact ID and SHA-256. Completed artifacts survive Stop and Quick session removal. |
| `session.evaluate` | `sessionId`, `pageId?`, `frame?: [selector...]`, `expression`, `world?: "isolated"` or `"page"`, `timeoutMs?`, `requestId`, `lease?` | Run. Control required; refused during external control. Defaults: isolated world, 5,000 ms. Timeout 1–30,000 ms. Returns `evaluation` and `operationId`. The checked document and execution context are pinned before dispatch. |
| `session.console` | `sessionId`, `pageId?`, `cursor?`, `limit?` | Read. In-memory console and exception history. Limit 1–200, default 50. Returns `console: {items, nextCursor, droppedBefore}`. No lease required; available during external control. |
| `session.network` | `sessionId`, `pageId?`, `cursor?`, `limit?` | Read. In-memory request metadata, without headers or bodies. Limit 1–200, default 50. Returns `network: {items, nextCursor, droppedBefore}`. No lease required; available during external control. |
| `session.capture.stats` | `sessionId` | Read. Returns `captureStats` with browser-observed totals for retained requests by page and resource. Does not read response bodies. |
| `session.capture.export` | `sessionId`, `requestId`, `lease` for agents | Admin and original controller. Exports a [private gzip evidence archive](../response-evidence.md) and returns `artifact`, `operationId` and `captureSummary`. Retry the same request ID while still in control. |
| `capture.lookup` | `artifactId`, `input: {method:"GET", url, resource, variant?}` | Admin. Verifies an exact archived match and returns `capturedResponse.record` and `capturedResponse.bodyBase64`. A miss returns `cache_miss`. No network fallback or live workspace refresh. |
| `capture.replay` | `artifactId`, `input?: {method:"GET", url, resource, variant?}` | Admin. Without a key, list verified archive entries. An exact key opens an inert document. `captureReplay.cacheOnly` is true. The reader never visits a live URL. |
| `session.files` | `sessionId`, `pageId?`, `find?`, `limit?`, `timeoutMs?` | Read. Optional wait of 1–30000 ms for stable observed activity. Totals cover all retained matches before the display limit. Current document in the specified or active tab. Case-insensitive URL substring up to 512 bytes. Limit 1–500, default 100. Largest known transfers first. Includes `totalEncodedBytes {known,lowerBound,pending,unknown,complete}` alongside legacy transfer fields; `known == lowerBound` and `complete` is true only when no request is pending/unknown and no diagnostic events were dropped. Includes the tab revision and a one-based rule number for an explicit block. No lease required. Unavailable during external control. See [response fields](../page-loading.md#block-a-file-on-one-website). |
| `session.attach` | `sessionId`, `requestId` | Admin. Human control returns `control_busy`; attach from attention preserves its reason. While a just-ended attachment's bounded inspection runs, attach waits up to five seconds, then returns `control_busy`. Fences input and active Runs with reason `external_control`, revokes the current lease and reserves exclusive external control. Returns private `attachment: {sessionId, generation, ticket, wsUrl, httpUrl, expiresAt}`. A 32-byte ticket expires after 60 seconds and admits one connection; discovery does not consume it. Identical requests replay only an unexpired, unconsumed ticket. Changed payload: `request_conflict`; ended replay: `replay_expired`. Admission creates a running `external_control` history operation. |
| `session.detach` | `sessionId` | Admin. Attachment owner or human UI. Closes both sockets, invalidates references and baselines, attempts bounded inspection and leaves the session in attention with `external_control_ended` and any preserved reason. An admitted external-control operation becomes `uncertain`, recording `externalControl: {owner, since, until, endReason}`. It remains a separate reconcilable outcome after resume. Runs and unknown effects remain unresolved. |
| `profile.open` | `profileId`, `url`, `requestId`, `lease?` | Run. HTTP(S) only. Atomically acquires an unowned running session or validates human control/current agent lease; checks allowed origins. Returns `session`, `operationId` and a privately replayable agent `lease` when applicable. Same request ID never opens a second tab. |
| `attention.list` | `cursor?`, `limit?` | Read. Returns `attention: {items, nextCursor, total}`, newest first. Default limit 100, maximum 500. Stable IDs and links identify the owning transition; actions reflect the caller's authority. Linked uncertain operation/proposal evidence forms one item. |
| `outcome.reconcile` | `kind: "operation"`, `"proposal"` or `"run"`, `id`, `outcome`, `reason`, `expectedRevision`, `requestId`; grouped form: `kind: "evaluations"`, `sessionId`, `members: [{id, expectedRevision}]`, `outcome`, `reason`, `requestId` | Human-only. Outcomes `applied`, `not_applied`, `partial`, `unresolved`; use the item's positive `revision`. A trimmed reason of 1–2000 text units is required. Returns a separate `reconciliation` with actor, time and target links. Stale evidence returns `revision_conflict`; changed replay returns `request_conflict`. Grouped reconciliation checks every listed member and commits per-operation records plus replay atomically; stale members reject the batch, and new/unlisted operations stay unresolved. Returns `reconciliation.records` for groups. Preserves original evidence and Run completeness. |

## Wave 3 commands

Commands below define the implemented Wave 3 proxy, group, bulk, template, deletion, transfer, and identity operations.

| Command | Fields besides `type` | Authority and contract |
| --- | --- | --- |
| `proxy.list` | `cursor?`, `limit?` | Read. Returns paged `proxies: {items, nextCursor, total}` (limit 1–500). |
| `proxy.check` | `proxyId` | Run. Sends one observed echo check through the shared transport pinned to the current revision. |
| `proxy.create` | `input: ProxyInput`, `requestId` | Admin. Parses endpoint/credentials with `ParseProxyLine`, seals secrets, returns `proxy`. |
| `proxy.update` | `proxyId`, `input: ProxyInput` | Admin. Set `input.expectedRevision` to the reviewed connection revision to reject stale changes with `proxy_changed`. Refuses connection edits while reserved sessions use the proxy; bumps revision and clears `lastCheck`/`acceptedProxyCountry` on connection/credential changes; enforces `proxy_credentials_required` when changing endpoint while credentials exist. |
| `proxy.delete` | `proxyId` | Admin. Refuses with `proxy_in_use` blockers when referenced by any live/trashed profile or nonterminal Run. |
| `proxy.paste` | `input: {lines, duplicates?}`, `requestId` | Admin. Parses 1–1,000 proxy lines (`skip` default or `create`), returning redacted `pasteOutcomes`. |
| `proxy.rotate` | `proxyId`, `input?`, `requestId` | Admin. Calls sealed rotation URL directly (`method?: "GET" \| "POST"`, 15s, no redirects or retries, loopback/private targets rejected), refuses while sessions run, marks prior routes stale, runs a follow-up echo check, and returns separate `rotation` and `proxy` results. The request ID is reserved and old route evidence invalidated before dispatch. If completion cannot be persisted, `rotation_uncertain` prevents redispatch with that ID. Check the current route before considering any new request. New receipts preserve the original proxy revision and follow-up check. If an older receipt lacks that evidence, the response omits `data.proxy` and sets `data.rotation.historicalCheckUnavailable`. |
| `proxy.acceptCountry` | `proxyId`, `input: {revision, country}` | Human-only. Records `acceptedProxyCountry` when a successful proxy check on the matching revision observed that assigned ISO country. |
| `group.create` | `input: {name, color?, order?}` | Admin. Creates a workspace profile group with server-allocated ID. |
| `group.update` | `groupId`, `input: {name?, color?, order?}` | Admin. Updates a profile group. |
| `group.delete` | `groupId` | Admin. Deletes a group and clears `groupId` on referencing profiles and templates in one transaction. |
| `profile.bulk` | `input: {action, profileIds, params?}`, `requestId` | Admin (`start`/`stop` actions require `human`). Runs bounded concurrent per-item `addTags`, `removeTags`, `setGroup`, `assignProxies`, `start`, `stop`, `trash`, `cookieExport` or `cookieImport` over 1–200 unique profiles, checking item state and credential revocation (`request_conflict` on changed payload replay). For `setGroup`, supply `groupId` or explicit `null` to clear the group. For `assignProxies`, supply exactly one of `proxyId` or `proxyIds`. An explicit empty `proxyIds` array clears the assignment. Missing or ambiguous selections and invalid start options are rejected before scheduling. Group and proxy assignments commit with the per-item receipt, so a failed receipt rolls back the assignment. |
| `bulk.get` | `operationId` | Read. Returns `bulk` operation status, counts and per-item redacted outcomes. |
| `template.create` | `input: {name, fromProfileId? \| settings?}` | Admin. Saves allowlisted reusable settings (engine, viewport, locale, timezone, interaction, startUrl, groupId, tags, geolocation, strictProxy), excluding profile secrets, notes, seeds and strict-country acceptances. |
| `template.update` | `templateId`, `input: TemplateInput` | Admin. Updates an allowlisted template. |
| `template.delete` | `templateId` | Admin. Deletes a template. |
| `template.instantiate` | `templateId`, `input: {count}`, `requestId` | Admin. Creates 1–100 numbered profiles with fresh seeds and `allowUnattendedWrites: false` idempotently. |
| `profile.cleanupPlan` | `profileId` | Admin. Read stored blockers for Trash, Restore and Purge, including session, Run and retained resource IDs. The plan does not inspect or stop browser processes, grant authority or guarantee that deletion will succeed. |
| `profile.trash` | `profileId` | Admin. Moves an inactive profile to Trash (`trashedAt`). |
| `profile.restore` | `profileId` | Admin. Restores a trashed profile (`trashedAt: null`) and atomically clears `allowUnattendedWrites`. |
| `profile.purge` | `profileId`, `requestId` | Admin. Permanently deletes a trashed profile once all nonterminal Runs, unresolved items and dependents are resolved/deleted. |
| `task.delete` | `taskId` | Admin. Deletes an archived Task whose Runs are all terminal without an `acceptedRunId`, cascading terminal Runs/artifacts and releasing source bindings. If a local file cannot be removed, `cleanup_pending` indicates the records were deleted and startup will retry file removal. |
| `run.delete` | `runId` | Admin. Deletes a terminal Run (not `acceptedRunId`, no pending cleanup), its records/events/pages and owned artifacts. If a local file cannot be removed, `cleanup_pending` indicates the records were deleted and startup will retry file removal. |
| `run.unaccept` | `runId` | Human-only. Clears a Task's `acceptedRunId` when matching the named Run. |
| `checkpoint.delete` | `checkpointId` | Admin. Deletes a checkpoint record and its saved files. |
| `artifact.delete` | `artifactId` | Admin. Deletes a standalone `session` or `profile` artifact and its private file. |
| `cookie.export` | `profileId`, `format: "json" \| "netscape"` | Admin. Exports cookies from a stopped profile via headless maintenance session. |
| `cookie.import` | `profileId`, `input: {format, mode, fileId}`, `requestId` | Admin. Imports cookies (`merge` or rollback-protected `replace`) via headless maintenance session. |
| `profile.importCsv` | `input: {fileId, duplicates?}`, `requestId` | Admin. Imports profiles with optional proxy lines under `error` (default), `create` or `reuse`. |
| `profile.identity` | `profileId` | Read. Returns typed observed/configured identity traits and read-only local extension inventory. |

`GET /api/whoami` accepts any agent token and returns `{credentialId, name, scope, client, clientNote}`. `client` is a caller-supplied label. A UI cookie has no agent credential and receives `TOKEN_REQUIRED`.

`GET /api/events` streams committed workspace changes over Server-Sent Events (`read` scope, `Authorization` header or UI cookie only; query-string tokens rejected). Reconnection uses `Last-Event-ID`; stale/invalid/future cursors emit `event: reset`, bounded slow-subscriber overflow closes after `reset`, and idle streams close immediately on token revocation, rotation or shutdown.

`GET /api/sessions/:id/screencast` opens a single-viewer interactive WebSocket screencast (`human` UI cookie, loopback peer, and live human control required; agent/admin bearer tokens rejected with `HUMAN_REQUIRED`). `Page.startScreencast` runs on the active page while screencast frame events route through the coordinator with bounded queues, per-frame acquisition and child-frame origin checks, generation/page/document/viewport fencing (`STALE_SCREENCAST_FRAME`), serialized input through workspace locks, and automatic cleanup of held buttons, keys, and IME composition on disconnect, control loss, or navigation.

### Website accounts

Use [website account labels](../guide.md#website-accounts) to look up a saved profile. The same account may appear on more than one profile. Labels never sign in, collect credentials or prove which user is signed in.

For an agent, `account.find` requires the platform and a username, email or both. Values match exactly after trimming and ignoring case. If both identifiers are present they must occur on one label. The human UI can instead search by a nonempty substring with `input: {query}`. An agent cannot use that form at any scope. The result `accountMatches: {items, total, truncated}` returns one entry per matched active saved profile, ordered by name and ID. Each entry has `profileId`, `profileName` and `platform`. The limit is 200 profiles. Resolve ambiguous results before choosing an ID. No lookup opens a session.

The three management commands work on a stopped or running saved profile. They return `accounts: {profileId, items, expectedProxyIp?, lastVerifiedExit?}`. An item has `id`, `revision`, `platform` and at least one of `username` or `email`. Use a single line per field. The limits are 80 characters for platform, 160 for username and 254 for email. Add without an ID. Repeating an identical normalized add returns the existing item. To edit, send both `id` and the latest `expectedRevision` plus all desired fields. Omitting an optional identifier removes it. Revisions start at one. After a conflict, read the current list and review the new values before making another change.

`lastVerifiedExit` contains `exitIp`, an optional `country` and `checkedAt` from a successful checked launch for this saved profile and the current revision of its assigned proxy. It can be absent. The history follows retained sessions and does not use a proxy’s most recent shared check. It cannot authorize a future launch. See [fixed exit requirements](../proxy-pools.md).

### Open a saved record in its profile

`profile.open` uses the profile's running session and opens a new tab. Agents controlling it supply their current lease; CLI and MCP attach the saved grant automatically. An unowned eligible session is acquired together with the request reservation. The receipt records dispatch, not confirmation of a website transaction. Reusing `requestId` with another profile or URL returns `request_conflict`.

`profile_stopped` requires an explicit `session.start`, followed by `profile.open` with a new request ID. Conflicts return `control_busy`, `in_attention`, `externally_controlled`, `run_busy`, `profile_deleted`, `session_starting`, `session_stopping` or `cleanup_pending`. Their messages include a credential-redacted copy URL. No conflict opens the OS browser. An acquired grant remains in the sealed reply for a failed open as well as a successful open. HTTP errors carry that private grant in `data.lease`, and CLI/MCP retain it without changing the failed action into success. Domain conflicts are replayable; transient storage and runtime errors before admission can be retried. Private outcome ciphertext expires after ten minutes; its nonsecret sensitive-reply tombstone is never pruned. Full profile.open reply records expire at this window; a retained compact request identity prevents a used ID from dispatching again. Private grant replay requires current ownership and generation and expires after ten minutes; its tombstone prevents redispatch.

### Guard a delayed action or collection

For a delayed `session.start`, `profile.update` or `run.start`, pass top-level `expectedProfile: {id, updatedAt, proxyId?, proxyRevision?}` from the reviewed profile and its current saved proxy. Omit both proxy fields for a direct connection. Use the **current** connection here, even when changing it. The proposed new connection is pinned separately with `input.proxyGuard`. A guarded Run requires the reviewed profile to be stopped at queue admission. Ordinary unguarded queueing keeps its existing waiting behavior. A stale review returns `profile_changed` before a new action, assignment or Run. For a new Run, also send `input.taskRevision`. After an uncertain response, retry the identical request ID and payload before starting new work.

`session.act`, `session.rows` and `session.extract` accept an optional top-level `expectedTarget`. Use it when a human approval, voice recognition or work on other windows separates observation from execution. Copy `generation` from the same live session and `pageId` and `revision` from the observation. Include a zero revision explicitly. Keep the session ID and any lease on the outer command.

```json
{"type":"session.extract","sessionId":"SESSION_ID","expectedTarget":{"generation":3,"pageId":"PAGE_ID","revision":5},"input":{"selector":"article","limit":25}}
```

All three fields are required when the guard is present. Generation must be a positive integer. The page ID must be nonblank and at most 120 bytes. Revision must be a nonnegative integer. The active page, document and control grant are checked again after queued work. A changed target can return HTTP 409 `stale_target`. Read the new session and observation before constructing a new intent. A guard cannot detect every change to text or controls in the same document. Control, allowed origins, reference checks and write approval still apply.

A top-level history or hash navigation advances the page revision even when the document stays open. For `session.act` with a `click`, `fill`, `hover` or `select` by `ref`, you can also set `expectedTarget.reviewedSnapshotId` to the `snapshotId` from the observation you reviewed. This extra check requires a current, complete cached observation and a named, non-sensitive main-document control. Fill is limited to ordinary text, search and textarea controls. A reviewed select accepts exactly one nonempty option in `labels` for a single-choice menu. The runtime rechecks the reviewed identity, including label, input type and role, before input events. An expired observation requires another review. A page can still change what a control does. If any input may have reached the page, inspect the outcome before acting again.

The guard forms part of a single action’s retry identity. `session.batch` does not accept this guard because an earlier action can intentionally change the page. Batch only a known sequence of operations. Stop at any step that requires inspecting an intermediate result.

### Shared locator and observation options

The shared `Locator` is `{ref}` or `{selector, frames?: string[], shadow?: "open"}`. Each frame selector identifies one iframe, starting at the top document; the final selector addresses that document. The chain has at most five entries. Click, fill, type, upload, wait, hover, select, bindings, page conditions and verification use this shape.

A recognized sensitive input has `sensitive: true` and omits its value. Treat other page text as potentially private. Observation `scope` accepts exactly one reference or selector and covers both text and elements. `maxElements` is 1–500. Observation limits are 20 frames, depth 5, 5,000 candidate nodes per frame and 20,000 text characters. Reference retention is 600 per page and 2,000 per session. `find` searches publishable values and caps results at `min(maxElements, 50)`. Diff replies carry snapshot/base IDs; an incompatible baseline produces a full snapshot. `toFile` requires run authority to create the complete bounded filtered snapshot. The saved artifact has read authority.

`session.start` and `session.quick` accept `allowedOrigins?: string[]`. Omitted is unrestricted; a present list requires 1–32 HTTP(S) origins. Origin restrictions govern mediated observation, evaluation and input; they cannot detect every transient redirect or popup. See [scope checks](#dialogs-downloads-and-ad-hoc-scope).


## State and paged resources

`state.attention` has an exact unresolved `count` and the newest 100 `items`. Sources are active or cleanup-pending sessions in attention, waiting Runs, pending proposals, uncertain operations and proposals, and terminal uncertain Runs. Cleanly stopped sessions produce no item. IDs are `session:<id>`, `run:<id>`, `proposal:<id>` or `operation:<id>`; linked operation/proposal uncertainty uses the proposal ID with both links. A waiting Run replaces its session item and carries `session.takeover`. Session items use their attention occurrence time and offer `session.dialog` when a dialog is open. Item `kind` is `session`, `run`, `proposal`, `outcome` or `evaluations`. Run-linked items also carry `runEpoch` and `attentionId`, so recovery is bound to the displayed obstacle. `attention.list` pages beyond the summary without repeating earlier rows. Human viewers receive the applicable transition actions; agent viewers receive conservative empty action lists and can use separately authorized tools. Uncertain evaluations are grouped under `evaluations:<sessionId>` with exact `count` and newest-first `members: [{id, expectedRevision}]`, including ended sessions. Evaluation groups never contribute to desktop notifications. `state.reconciliations` contains the newest 100 separate human decisions and `state.reconciliationCount` is exact. Compact agent state carries that count and the first ten attention items; use `aperture_attention` for more. Every reconciliation outcome, including `unresolved`, removes that evidence revision from the inbox; changed evidence can produce attention again. Manual decisions never authorize replay or complete partial Runs.

`state.collections` contains `CollectionSummary`, every Collection field except `records`, plus integer `recordCount`. Check `omittedByReadLimit` before interpreting a zero count as an empty result. `session.extract` returns that same summary in `data.collection`. Its `added` and `duplicates` counts describe this capture, including zero counts. `collection.records` returns `CollectionRecordPage {items, nextCursor, total}` in `data.collectionRecords`, with each record's original capture query.

Collection summaries apply the same legacy expected-count rule as extraction and export: mixed or unrecorded capture queries clear `expectedCount` and add an unavailable-count note to `terminationReason`. This normalization affects public reads without rewriting saved records. A missing `collection.records` resource returns `collection_not_found`.

Compact MCP/CLI workspace state retains its existing profile, session, engine, collection, proposal, operation, artifact and checkpoint summaries. It adds the operation and Task/Run counts and omission counts, including `unresolvedRunCount`, but omits Task and Run lists; use the paged Task/Run commands for those.

State contains every `running`, `waiting`, or `uncertain` operation and the newest 50 settled operations. `operationCount` counts all saved operations; `operationsOmitted` counts those absent from this state. `operation.list` returns `OperationPage {items, nextCursor}` in `data.operations`. Its optional `status` is `running`, `waiting`, `uncertain`, `succeeded`, or `failed`; `sessionId` restricts the results to one session. History summaries and details redact URL credentials.

An empty `nextCursor` ends a page sequence. Cursors are opaque and bound to the resource and filters; changing either returns `cursor_invalid`. Page limits may change between requests. Collection cursors identify the next record index and remain valid after append; `total` is the current count. Task, Run, and operation lists use descending creation time and ID keysets. Newer arrivals do not shift later pages or repeat earlier rows. Older offset cursors are rejected. Restart a list without a cursor to include newer arrivals. `run.records` retains its existing snapshot watermark contract.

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
| `run.start` | `taskId`, `input?: {taskRevision?}`, `expectedProfile?`, `captureRevision?`, `requestId` | Snapshot the Task and queue a Run. A Task with capture requires admin and the approved revision in `captureRevision`. Inspect `run.result.archive` for the outcome. |
| `run.repeat` | `runId`, `captureRevision?`, `requestId` | Queue the historical configuration under current checks. When archiving, supply the original Run’s `taskRevision` as `captureRevision` with admin access. Repeating an archived Task returns `archivedSource: true`. |
| `run.get` | `runId` | Returns the durable `run`, clocks, limits and outcome. |
| `run.list` | `input?: {taskId?, status?, cursor?, limit?}` | Returns a page of `runs`. |
| `run.records` | `runId`, `input?: {cursor?, limit?}` | Returns `records` with snapshot and continuation cursor. |
| `run.events` | `runId`, `input?: {cursor?, limit?}` | Returns an ordered page of `events`. |
| `run.compare` | `runId`, `input?: {baselineRunId?, cursor?, limit?}` | Uses the explicit or accepted baseline. Returns `comparison` with scope compatibility and qualified change categories. |
| `run.pause` | `runId`, `requestId` | Fence current work and preserve progress. Returns `run`. |
| `run.cancel` | `runId`, `requestId` | Cancel remaining work and retain saved rows. Returns `run`; cleanup may remain pending. |
| `run.resume` | `runId`, `input: {expectedEpoch, attentionId?, note?}`, `requestId` | Resume eligible, authorized work under a fresh generation. When the final page has already been collected, return a completed `run` without another navigation or archive attempt. |
| `run.accept` | `runId`, `input: {expectedResultRevision, acknowledgePartial?}`, `requestId` | Human-only. Accept reviewed output as baseline. Partial output needs explicit acknowledgment. Returns `run`. |
| `run.export` | `runId`, `format: "json", "csv" or "markdown"`, `requestId` | Export saved output and evidence; returns `artifact`. Download `/api/artifacts/<id>/file`. |
| `session.bind` | `sessionId`, `input: FieldBinding`, `lease?`, `requestId` | Control required. Assign exact source text or staged file and verify readback. Returns `binding`; does not submit the form. |

Run CSV exports start with the UTF-8 byte order mark (`EF BB BF`).

`TaskConfig` contains `recipe: {kind: "portal-collect", version: 1}`, `profileId`, string `parameters`, `source`, `collection`, `limits`, `allowedOrigins`, `inputMode` and export `formats`. Fields preserve source strings even for decimal/date types. Ad hoc `FieldBinding` is `{ref, value}` or `{selector, frames?, shadow?, value}`; value kinds are `parameter`, `text`, `record` or `file`. Parameters resolve from a Task's snapshot; direct `session.bind` must use a self-contained text, record or file reference.

Optional `TaskConfig.capture` uses the [response evidence policy](../response-evidence.md#capture-policy) and the Task’s own origins. Saving a policy turns on evidence for separately approved Runs. A preview never archives data. Omit the top-level `captureRevision` for ordinary starts and repeats. `run.result.archive.status` is `pending`, `saved`, `skipped` or `failed`. A saved response archive has its own `artifactId` and `operationId`. Its counts are separate from collected rows and result exports.

The configuration objects below define the complete field families. Read `task.defaults` and the [Tasks guide](../tasks.md) for valid values, bounds and an end-to-end example; optional fields are marked `?`.

| Object | Fields |
| --- | --- |
| `source` | `url`, `expectedPathPrefix?`, `queryBindings?: {queryName: parameterName}`, `ready?`, `authAttention?`, `bindings?`, `applyFilter?` |
| `PageCondition` | `selector`, `state`, `textIncludes?`, `timeoutMs?`; persisted conditions require selector locators rather than ephemeral refs. Ad hoc conditions can also use `ref?`, `frames?`, `shadow?` where permitted. |
| `source.applyFilter` | `selector`, `frames?`, `shadow?`, `ready?`; explicitly configured retrieval control. |
| `collection` | `rows` (selector string or `{selector, frames?, shadow?}` locator; saved Tasks normalize to `{selector, frames?, shadow?}`), `identity: string[]`, `fields`, `next`, `detail?`, `empty?` |
| `FieldSpec` | `name`, `label?`, `type`, `source`, `required`, `normalize` |
| `FieldSource` | `selector?`, `shadow?`, `read`, `attribute?` |
| `collection.next` | `kind`, `selector?`, `frames?`, `shadow?`, `ready?`; recipe supports bounded next-link/button/load-more navigation. |
| `collection.detail` | `link: FieldSource`, `fields: FieldSpec[]`, `ready?`; one optional detail level. |
| `limits` | `activeSeconds`, `stepSeconds`, `attentionSeconds`, `authorizationSeconds`, `maxPages`, `maxRecords`, `maxDetails`, `maxBytes` |
| `FieldBinding.value` | `kind`, with kind-specific `name?`, `text?`, `runId?`, `recordId?`, `field?`, `digest?`, `fileId?`, `sizeBytes?`. A record pins its Run/record/field/content digest; a file pins staged bytes by ID/digest/size. |

Task selectors, including row, field, condition, binding, filter, pagination and detail selectors, are limited to 4,000 UTF-16 code units. `task.defaults` supplies `maxFields` and `maxBindings`; those limits apply to each field list and the source binding list. Invalid configuration fields return `validation_error` with `Task configuration is invalid at <path>.`, for example `collection.rows` or `limits.maxPages`. Invalid recipe/configuration JSON retains strict decoding errors; unavailable profiles, invalid origins and exact-value references retain their own error categories. List, record, event and comparison page limits default to 100 and must be 1–500. An invalid limit returns `validation_error` with `Page limit must be between 1 and 500.`.

Run export snapshots stored metadata and the record watermark before staging. A concurrent change returns HTTP 409 `run_state_conflict` with `Run changed while the export was being staged. Retry from the saved result.`; discarded staging creates no artifact. Identical request replay or an already cached export can return its committed artifact.


Run authorization and session control are separate. Page content cannot broaden allowed origins, increase limits, resume a Run or approve a write. A run-scoped credential may execute a saved Task but cannot edit it or change profile policy. See [token scopes](../API.md) for transport authorization.

Unless stated as bytes, text limits below are UTF-16 code units, matching the client contract. This matters for emoji, which can consume two units. `input` objects reject unknown fields and null values, except documented clearable optional fields (`ProfileInput.proxyId: null`, `ProfileInput.proxyLine: null`, `ProfileInput.groupId: null`, `ProfileInput.geolocation: null`).

### ProfileInput

On creation, `name` is required and the remaining fields use defaults. Updates change supplied fields only and require an inactive profile. The validation lives in [profiles.go](../../internal/workspace/profiles.go) and [workspace.go](../../internal/workspace/workspace.go).

| Field | Type, default and constraint |
| --- | --- |
| `name` | String, trimmed, nonblank, at most 100 units. |
| `notes` | String, default empty, at most 4,000 units. |
| `tags` | String array, default empty. Deduplicated before validation; at most 30 distinct nonblank tags, each at most 50 units. `[]` clears tags. |
| `color` | String, default `#4f8a70`; exactly `#` plus six hex digits. |
| `engine` | `chromium`, `fingerprint` or `persona-chromium`; defaults to workspace `defaultEngine`. Ordinary Chromium preserves host rendering identity; the Linux worker advertises its experimental seeded preset; `persona-chromium` owns its identity inside the engine. Check engine availability and capabilities before launch. |
| `locale` | String, default `en-US`, at most 60 units, matching `^[A-Za-z]{2,8}(-[A-Za-z0-9]{2,8})*$`. |
| `timezone` | Explicit IANA zone, default `UTC`, at most 100 units. `Local` and an explicitly empty value are rejected. Known aliases are saved canonically, including `Asia/Calcutta` → `Asia/Kolkata`, `US/Pacific` → `America/Los_Angeles`, and UTC equivalents (`GMT`, `Etc/GMT`, `Etc/UTC`, `Etc/Universal`, `Universal`, `Zulu`, and the `GMT0`/`Greenwich` variants) → `UTC`. Launch verifies the browser accepted the zone. |
| `viewport` | Object with integer `width` (320–3,840) and `height` (240–2,160). Default 1,365 × 900; supply both fields when changing it. |
| `seed` | Integer 1–2,147,483,647; default randomly generated. It configures seeded behavior only where the selected engine supports it. |
| `interaction` | `instant` or `natural`; defaults to workspace `defaultInteraction`. See [Natural input](../NATURAL_INPUT.md) for pacing and keyboard limits. |
| `hardwareMode` | Optional `native` (default host hardware) or `same-class` (native engines only; seeded host-bounded `hardwareConcurrency` and OS-matched headless display buckets; retains host GPU/fonts). Rejected on `fingerprint` worker. See [ADR 0007](../adr/0007-hardening-and-same-class-options.md). |
| `behaviorMode` | Optional `standard` (default natural pacing) or `human` (seeded motor persona: viewport-edge entry, asymmetric minimum-jerk curves, 2-key rollover, IME composition, gated plain-text typos). Active when resolved pacing is `natural`. |
| `proxyId` | Optional ID of a saved `Proxy` entity, or `""`/`null` to unlink a proxy. A fixed IP requirement must be explicitly removed before unlinking. Use `proxy.create` / `proxy.paste` to create reusable HTTP, HTTPS or SOCKS5 proxies (all three schemes, with or without credentials, work across native engines and the `fingerprint` worker container relay). |
| `proxyLine` | Optional inline proxy line (`scheme://user:pass@host:port`, `user:pass@host:port`, or `host:port:user:pass`) to create/bind a `Proxy` entity on profile create/update, or `""`/`null` to clear. Mutually exclusive with `proxyId`. |
| `proxyPolicy` | Optional `"optional"` or `"required"`. A required profile can be saved without an assignment, but regular browser startup returns `proxy_required` until a proxy is assigned. Only a person can relax this policy. See also `strictProxy` and `expectedProxyIp`. |
| `proxyGuard` | Optional precondition, never saved. `assignedId` and `expectedProxyIp` describe the profile **before** this edit. Omission inside the guard means none. `selectedId` plus a positive `revision` checks the saved connection being selected or copied. An optional `check` must equal that connection’s successful `lastCheck` object. A mismatch returns `proxy_changed`. |
| `pageLoading` | Optional [PageLoading](../page-loading.md#policy-fields) with `images`, `blockMedia`, `blockAnalytics`, `directStatic`, `rules`, `hide` and `overrideOrigin`. `directStatic` is opt-in (`{enabled, resources?, hosts?}`), off by default, and rejected while `strictProxy: true`. On update omit the field to preserve it or send `null` to restore normal loading. |
| `expectedProxyIp` | Optional IPv4 or IPv6 unicast address, saved in canonical form. Requires a proxy. IPv4-mapped IPv6 becomes IPv4. Empty strings, zone IDs, lists and CIDRs are rejected. Omit to preserve the setting. Explicit `null` clears only the address requirement. A checked profile cannot drop its proxy unless the requirement is removed. |
| `strictProxy` | Boolean, default false. Requires a human-accepted exit country for the current proxy revision. A person must disable it on an existing profile. It can run alongside the IP check. |
| `matchProxyTimezone` | Optional boolean, default `false`. When `true` on a proxied profile, performs a fresh proxy check at launch and applies the exact echo timezone (when configured) or representative country IANA zone ephemerally without modifying the saved profile. Rejected without an assigned proxy; cleared on explicit `proxyId: null`. |
| `matchProxyLocale` | Optional boolean, default `false`. When `true` on a proxied profile, performs a fresh proxy check at launch and applies the exit country's likely BCP-47 locale (driving `navigator.language`, `Accept-Language`, and Chromium `Intl` formatting) ephemerally without modifying the saved profile. OS-installed fonts stay host-authentic. Rejected without an assigned proxy; cleared on explicit `proxyId: null`. |
| `startUrl` | String, default `about:blank`, at most 8,000 units. HTTP(S) with a host, or exactly `about:blank`; embedded URL credentials are rejected. |
| `allowUnattendedWrites` | Boolean, default false. Only a human can enable it on create or change it on update. It applies to declared agent proposals. It does not classify every low-level click as a write. |

With `expectedProxyIp`, a fresh preflight check must match at each browsing launch. A proxy change retains the expectation unless explicitly updated. Duplicates, checkpoints and portable profile archives keep the requirement. Templates exclude it. A queued Run cannot start on a changed address requirement. See [fixed exit IPs](../proxy-pools.md) for the point-in-time limit.

Proxy credentials live on sealed `Proxy` entities (`proxy.create` / `proxy.paste` / `proxy.update`) rather than raw credentials in public profile state. Public profile summaries reference `proxyId` and a redacted server summary with credentials omitted.

Saved profiles are always persistent. `mode` and `disposable` are rejected in ProfileInput. Only `session.quick` creates `disposable: true`; successful Stop or crash cleanup deletes that profile. Send `profile.keep` with `profileId`, a nonblank `name` of at most 100 units and a stable `requestId` to save it before Stop. Admin agents may keep profiles. An already saved profile returns `invalid_action`; use `profile.update` to rename it. A Stop that wins the race returns `profile_not_found` to Keep. Used profiles reject incompatible engine changes at save with the launch policy code.

Existing workspaces migrate to schema v3 after a verified WAL-consistent online backup at `workspace.sqlite.pre-v3`, mode `0600`. Legacy quick and inspect profiles become saved profiles. The migration preserves their proxy, notes and tags; each migration attempt writes a fresh backup. Schema v4 then moves operation documents into an indexed `operations` table and indexes collection summaries. Before that migration, the workspace creates and verifies `workspace.sqlite.pre-v4`, mode `0600`. Each attempt writes to a fresh temporary file, verifies `quick_check` and `user_version`, syncs it, then publishes without overwriting. When the base name exists, the next free `.1`, `.2`, and later suffix is used. Leftover temporary files do not block startup. Each migration commits its data and version together and never overwrites its backup. Schema v5 separates reusable proxy documents. Schema v6 adds a proxy inventory index and a minimum reader version for fixed exit checks. Fresh workspaces start at v6 without migration backups. See [rollback instructions](../TROUBLESHOOTING.md#restore-a-migration-backup).

`session.act` success data includes `operationId` and the original Session snapshot. Error responses include `error.operationId`. An identical request with the same `requestId` returns the original success data or error code, message and HTTP status without another dispatch. While the first attempt runs, replay returns `409 request_in_progress`. If its receipt could not be saved and the attempt has ended, replay returns `409 operation_uncertain` with the operation ID. Acts without `requestId` retain operation history without a replay snapshot. CLI and MCP errors retain `operationId`. Reuse does not issue a retry; inspect the original operation before preparing a new action. IDs retain workspace-wide replay prevention.

Operations rejected before input dispatch are `failed`, including closed sessions/pages, stale observations identified as pre-dispatch, missing or ambiguous targets, invalid actions, invalid upload files or navigation URLs, and validation/control failures. An unconfirmed effect after dispatch is `uncertain`. If a runtime does not identify whether a stale document or cancellation interrupted partial input, the receipt conservatively stays `uncertain`. The real browser reports whether dispatch began for each action failure. Scrolling into view, focusing an element and activating an existing tab are preparation. Dispatch begins at the first mouse, key, text insertion, file selection, navigation, history, tab-open or tab-close call. `session.bind` uses the same flag for Act failures; verification failures after successful input remain uncertain. Clean failed launches and crashes settle to `stopped` with a separate `failureReason`; restarts preserve that reason, generation and `stoppedAt`. Failure reasons record launch or crash failures; a successful Stop retry does not retain cleanup attention text as a failure reason. Incomplete cleanup remains reserved for Stop retry. Uncoded internal failures return `500 internal_error` with a generic message; only the server log has the detail. Attention reasons, proposal evidence and error messages truncate at UTF-8 rune boundaries and remove trailing combining marks only when the cut splits their run. Complete combining sequences at the cut are kept.

### Lease

A Lease contains `sessionId`, `owner`, integer `generation` and private string `token`. Retain all four fields exactly as returned. The workspace matches the session, authenticated owner, generation and token hash before agent input. A takeover, release, attention request or stop revokes the ordinary input grant. Original grants may remain usable only for retrying cleanup after a failed Stop. Public workspace state omits tokens.

### RowQuery

Use `session.rows` to read a list without saving it. The command requires a current control grant and refuses external control. It accepts a CSS selector as data. It cannot run caller-provided JavaScript. For a delayed read, include [expectedTarget](#guard-a-delayed-action-or-collection).

```json
{"type":"session.rows","sessionId":"SESSION_ID","lease":{"sessionId":"SESSION_ID","owner":"CLIENT","generation":1,"token":"LEASE_TOKEN"},"input":{"selector":"main article","limit":50,"offset":0},"omitState":true}
```

| Field | Meaning |
| --- | --- |
| `selector` | Required, nonblank CSS selector up to 4,000 characters. Only the top document is searched. |
| `limit` | From 1 to 500 useful rows. Defaults to 100. |
| `offset` | Zero-based index among all selector matches. Defaults to 0. Range 0 to 2,147,483,647. |

HTTP returns `data.rows`. CLI and MCP return `rows`. The response includes `generation`, `pageId`, `revision`, `sourceUrl`, `capturedAt` and `items`. Each item has `text`, a visible HTTP(S) `href` or `null`, and `truncated: true` if clipped. Duplicate items survive. Successful reads create no record IDs, files, saved collections or workspace change notifications.

For later pages, pass the returned `generation`, `pageId` and `revision` together as `expectedTarget` on the same session. An interrupted grant or a closed tab invalidates the read. Use a new observation to review a control before clicking or filling it.

`matched` counts CSS matches, including hidden and empty nodes. `scanned` counts matches processed in this call. The reader skips hidden and sensitive controls and blank rows without useful links. Each call examines up to 5,000 matches and returns up to 524,288 UTF-16 units of text and links combined. It clips individual texts at 8,000 units and omits links longer than 8,192. If the per-row reading bounds leave no usable data for a match, `omittedByReadLimit` warns that some content was skipped.

Pass the returned `nextOffset` as `offset` while it is present, even if `items` is empty. Only the absence of `nextOffset` ends this traversal. Offsets apply to the live document. Insertions, deletions and reordering can repeat or skip matches between reads, even if the document revision remains unchanged. Use `session.extract` to save visible records or a Task for repeatable collection across pages.

### ExtractInput

Extraction reads the active top document. It skips blank matches unless they have a visible HTTP(S) link. Each saved item has up to 8,000 UTF-16 code units of text, the first visible HTTP(S) link when available, a source URL and a capture time. The bounded text reader for sensitive, hidden or complex subtrees visits at most 5,000 nodes and inspects up to 20,000 UTF-16 code units per match. A clipped record carries `truncated: true`. The collection retains `textClipped: true` even if a clipped match duplicates an earlier complete record. That earlier record keeps its original text and flags. If traversal reaches its limit before finding text or a useful link, the match is skipped and the collection reports `omittedByReadLimit: true`. These matches do not consume a record slot. Both warnings appear in `terminationReason` and survive appending other records. Auto skips nested matches inside an already returned record. Explicit CSS selectors may produce overlapping records. The record limit applies before collection deduplication. When reached, `terminationReason` warns that further matches may exist. Automatic traversal of frames, pagination and shadow roots is outside this command. Use [Tasks](../tasks.md) to configure bounded navigation or structured fields.

| Field | Type, default and constraint |
| --- | --- |
| `selector` | Optional CSS selector, at most 4,000 units. Default is `article,[data-record],main li,main p,[role="listitem"]`; CLI `collect` explicitly defaults to `article`. |
| `limit` | Integer 1–500, default 200 usable matches. |
| `name` | String at most 200 units; default `Visible research`. CLI `collect` names a new collection `CLI collection`. An append retains the existing collection name. |
| `query` | String at most 4,000 units. Defaults to the selector, then `Visible page content`. Records preserve their first capture's query. |
| `collectionId` | Existing collection to append to; must belong to this session's profile. Omit to create a collection. |
| `expectedCount` | Optional integer 0–10,000,000. Describes the saved query context; mixed or unrecorded query contexts cannot retain an aggregate expected count. |

Collection remains `partial`: extraction does not traverse pagination or hidden records. Duplicate source/link/text/parent records retain the first capture's time and query. An expected count is context, not proof of complete site coverage. Exports include provenance and completeness; CSV neutralizes formula-like cells. See [collection implementation](../../internal/workspace/collections.go).

### Verification

| Field | Type, default and constraint |
| --- | --- |
| `ref` | Optional reference from the current Observation, at most 500 bytes. Mutually exclusive with `selector`. Document changes can make it stale. |
| `selector` | Optional CSS selector, at most 4,000 bytes. Checks a visible match. With neither `ref` nor `selector`, text checks use the document body. |
| `frames` | Optional chain of at most five iframe selectors, each nonempty and at most 4,000 bytes. Use with `selector`; omit with `ref`. |
| `shadow` | Optional `"open"` to traverse open shadow roots with a selector. Omit with `ref`. |
| `text` | Optional string, at most 4,000 units. Requires the selected element's text to include it. |
| `urlIncludes` | Optional string, at most 4,000 units. Requires the current URL to include it. |
| `timeoutMs` | Optional integer 0–30,000, default 2,500. Zero makes a bounded immediate attempt. |

Supplied conditions must all match. An empty object is accepted but cannot confirm anything. Choose a distinguishable receipt condition that is absent before dispatch; approval rejects a condition already satisfied. Confirmation proves the stated page condition, not an arbitrary external transaction. See [proposal checks](../../internal/workspace/proposals.go) and [runtime verification](../../internal/browser/observation.go).

### SettingsInput

Each field is optional. Settings changes are human-only.

| Field | Type, default and constraint |
| --- | --- |
| `sessionLimitVersion` | Server-maintained version marker. A settings snapshot may echo the unchanged version. Omit it for individual edits. |
| `maxSessions` | Integer 0 or greater, initial default 0 (unlimited). Set 0 for no session limit; any positive integer sets an explicit limit with no artificial upper bound. Negative or null values are rejected. |
| `downloadMaxBytes` | Integer 1–209,715,200 bytes; initial default 209,715,200 (200 MiB). Applies to newly started sessions. |
| `defaultEngine` | `chromium`, `fingerprint` or `persona-chromium`, initial `chromium`; applies to new profiles. |
| `defaultInteraction` | `instant` (Fast) or `natural`, initial `instant`; applies to new profiles. Existing saved settings and profile choices are retained. |
| `defaultHardwareMode` | Optional `native` or `same-class`, initial `native`; applies to new native-engine profiles (worker profiles fall back to `native`). |
| `defaultBehaviorMode` | Optional `standard` or `human`, initial `standard`; applies to new profiles when resolved pacing is `natural`. |
| `defaultMatchProxyTimezone` | Optional boolean, initial `false`; inherited by newly created proxied profiles only. |
| `defaultMatchProxyLocale` | Optional boolean, initial `false`; inherited by newly created proxied profiles only. |
| `enableAllEnhancedDefaults` | Optional boolean convenience toggle applied before individual default fields in the same request (`true` sets `same-class`, `human`, `true`, `true`; `false` resets them to `native`, `standard`, `false`, `false`). |
| `echoTimezoneField` | Optional nullable string (at most 100 units, no `=`, distinct from effective `echoIpField`/`echoCountryField`) naming the JSON or trace field returning an IANA timezone for exact IP-level checks. |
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

For an element click inside a frame, Aperture checks every enclosing frame and its containers before pressing. A running animation with a possible layout change or an unrecognized property returns `target_not_found`, even between animation steps. Paused effects and recognized paint-only changes such as text color can pass. Wait for a stable layout and observe again. If the operation is uncertain, inspect its receipt before deciding what to do next.

Actions use a tagged `type` and only the fields below. Input actions target the active page; explicitly switch before acting on another page. Click, fill, type, upload, hover and select require exactly one `ref` or `selector`: reference at most 500 UTF-8 bytes, CSS selector at most 4,000 bytes. Optional `frames` and `shadow` require a selector. An expired reference returns `stale_observation`; observe again. Optional integer `revision` must be nonnegative and match the active document.

| Action | Fields in addition to `type` | Behavior and constraints |
| --- | --- | --- |
| `navigate` | `url`, `waitUntil?: "domcontentloaded" \| "commit" \| "none"` | HTTP(S) URL with host or `about:blank`, at most 8,000 units, without embedded credentials. `waitUntil` defaults to `domcontentloaded`; `commit` returns on top-level frame commit and `none` returns after dispatch while preserving scope checks. |
| `click` | `ref?`, `selector?`, `frames?`, `shadow?: "open"`, `revision?` | Requires one target; left-clicks the element. |
| `fill` | `ref?`, `selector?`, `frames?`, `shadow?: "open"`, `revision?`, `text` | Requires one target. Replaces editable content; `text` may be empty, up to 16,000 units. Select controls require `select`; structured date/color/time controls must accept the supplied value. File controls require `upload`. |
| `type` | `ref?`, `selector?`, `frames?`, `shadow?: "open"`, `revision?`, `text` | Requires one target. Types at the current insertion point; `text` may be empty, up to 16,000 units. It does not replace existing content automatically. |
| `press` | `key` | Nonempty key specification up to 100 units. Examples: `Enter`, `ArrowDown`, `ControlOrMeta+a`. See supported keys below. |
| `scroll` | `y`, `x?` | Numeric wheel deltas, each between −50,000 and 50,000. Omitted `x` is zero. |
| `back` | None | Navigate the active page backward in its history. |
| `forward` | None | Navigate the active page forward in its history. |
| `reload` | None | Reload the active page. |
| `newPage` | `url?`, `waitUntil?: "domcontentloaded" \| "commit" \| "none"` | Creates and selects a new page. Optional URL and `waitUntil` follow `navigate` limits; omitted starts at `about:blank`. |
| `switchPage` | `pageId` | Nonempty ID from session pages, at most 200 units. Selects and activates that page. |
| `closePage` | `pageId` | Nonempty ID from session pages, at most 200 units. Closes that page; closing the active page selects a remaining page if any. |
| `pointer` | `x`, `y`, `button?` | Numeric viewport coordinates 0–100,000. Moves and clicks; `button` is `left` (default) or `right`. Coordinates are not a DOM target identity. |
| `upload` | `ref?`, `selector?`, `frames?`, `shadow?: "open"`, `revision?`, `fileId` | Requires one target and a UUID returned by authenticated `POST /api/uploads`, multipart field `file`. Files must be regular files inside private uploads, at most 20 MiB. Local filesystem paths are not accepted. |

These actions use the same leased operation path through `session.act` or `proposal.create`:

| Action | Fields besides `type` | Behavior contract |
| --- | --- | --- |
| `wait` | `condition`, `timeoutMs` | Timeout required, 1–60,000 ms. Exactly one URL substring without state, text with `visible`/`hidden`, or Locator with `visible`/`hidden`/`attached`/`detached`/`enabled`. Text searches the top document only, normalizes whitespace and is not capped by observation limits. Hidden/detached references require their original document to remain current. Polls every 100 ms; timeout returns `wait_timeout` recorded failed. Stop, takeover and revocation cancel it. |
| `hover` | Locator, `revision?` | Moves the pointer to a unique current target using the resolved input mode, without a click. Failure after movement is uncertain. |
| `select` | Locator, `revision?`, exactly one `values: string[]` or `labels: string[]` | Exact matches replace the selection and fire input/change. Rejects missing, ambiguous, duplicate or disabled options before focus. An empty array clears only a multiple select. `fill` on select returns `invalid_action`; use `select`. |
| `dialog` | `policy: "auto"` or `"attention"` | Enabling auto requires a person. Auto accepts alert/beforeunload and dismisses confirm/prompt; agents may request attention, which requires a human response through `session.dialog`. |


Named keys are `Enter`, `Tab`, `Escape`, `Backspace`, `Delete`, `Space`, `Control`, `Meta`, `Shift`, `Alt`, `ArrowUp`, `ArrowDown`, `ArrowLeft`, `ArrowRight`, `Home`, `End`, `PageUp`, `PageDown` and `KeyA`. Printable ASCII characters are also accepted; combine keys with `+`. `ControlOrMeta` selects Meta for native Chromium on macOS and Control otherwise. Use `fill`/`type` for Unicode text.

An observation contains `sessionId`, `pageId`, `revision`, `url`, `title`, `capturedAt`, page text (up to 20,000 JavaScript string units) and bounded actionable elements. The default output cap is 150 elements, configurable up to 500; candidate and frame bounds are listed under [observation options](#observation-options). References retain at most 600 per page. Values marked as password, one-time-code or payment autocomplete are omitted. Page prose may still contain sensitive data. [Actions](../../internal/browser/actions.go) and [observations](../../internal/browser/observation.go) own these limits.

## Request IDs and uncertain outcomes

Use a stable unique `requestId` for one `session.act` or `proposal.create` intent. CLI/MCP generate one when omitted and include it in error messages. Retrying an identical command with that ID returns the previous local result without another dispatch; changing the session, action or proposal content under the same ID returns `request_conflict`. The deduplication scope is the workspace, so choose IDs unique across clients.

For `session.act`, replay returns the original success data or error code, message and HTTP status; an in-flight attempt returns `409 request_in_progress`. Inspect the returned `operationId` in operation history. For `proposal.create`, replay returns the saved proposal. A successful low-level action proves dispatch completed. A timed-out or interrupted write can already have committed remotely. Inspect first and use `proposal.verify` for an uncertain proposal. A new request ID is a new intent and can cause another write. See the [proposal state diagram](../diagrams/control-and-recovery.md#proposal-and-receipt-states).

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

For a [read-only group health report](../agents-setup.md#check-isolated-workers), use `aperture worker pool status --data-dir DIR_A --data-dir DIR_B`. This is a worker command outside `cli`.

## CLI operation map

Use `aperture cli …` with an installed executable, or `npm run cli -- …` from the checkout. `command '<command-json>'` supports every command above under the same authority checks; it does not grant human authority. There is no generic workspace-command MCP tool. The CLI conveniences below intentionally expose fewer options than the wire command.

| CLI form | Operation and options |
| --- | --- |
| `sessions [--mine]` | List reservations or only the running sessions of this client and credential. Set `--client NAME` immediately after `cli` to select the controller. |
| `capacity [--wait-ms N]` | Read current occupancy or wait up to 60000 ms for a free slot. Availability does not reserve a slot. |
| `cleanup-plan PROFILE_ID` | Show read-only cleanup guidance and dependency IDs. Requires admin. |
| `state`; `doctor [--project ABSOLUTE_FOLDER]` | Compact workspace state; bounded connection diagnostics. |
| `create NAME` | `profile.create` with name only; omitted name uses `New profile`. Use `command` for full ProfileInput. |
| `account find -` | Read. Pass the JSON input for `account.find` through stdin. Returns profile matches only. |
| `account list PROFILE_ID` | Admin. Read the profile’s private labels and any verified launch information. |
| `account save PROFILE_ID -` | Admin. Provide the complete label input on stdin. Include the ID and revision for an edit. |
| `account remove PROFILE_ID -` | Admin. Provide `{"id":"ACCOUNT_ID","expectedRevision":1}` on stdin. |
| `start PROFILE_ID`; `quick [URL]` | Saved or disposable start. Options: `--display window|background|headless` (also `--display=…`), legacy `--headless[=true|false]`, `--dialogs auto|attention`, `--console-capture`, repeated `--allowed-origin ORIGIN` up to 32. Use `--capture metadata`, `--capture documents` or `--capture all` with explicit origins, optionally `--capture-variant NAME`. Conflicting display/headless values fail. Use `command` for `inputMode` or a Quick session's explicit engine. |
| `quick [URL] --save-bandwidth` | Quick sessions only. Sets image placeholders and blocks video and audio requests. |
| `loading preview -` | Read a sample and optional policy from stdin. No contact with the website. |
| `health SESSION_ID` | Read runtime reachability and the current recommendation. |
| `cache-stats` | Read `cache.stats` without refreshing the active windows. |
| `fetch SESSION_ID -` | Pass a `FetchInput` object through standard input. |
| `page-loading SESSION_ID --preset minimal-ssr\|direct-static` | Apply the [Minimal SSR or Direct static policy](../page-loading.md#choose-a-preset) to future requests in the session. |
| `capture-stats SESSION_ID` | Show measured and unknown transfers by page and type. |
| `capture-export SESSION_ID [--request-id ID]` | Export eligible public responses after an opt-in start. |
| `capture-lookup ARTIFACT_ID -` | Read one exact lookup key from stdin and return an archived response as inert data. |
| `capture-replay ARTIFACT_ID [-]` | List the saved index. With `-`, read the exact GET key on stdin and open the verified document offline. |
| `files SESSION_ID [--page PAGE_ID] [--find URL_TEXT] [--limit N] [--wait-ms N]` | Read `files.items` for the current document, including known byte counts and eligible file rules. |
| `loading block PROFILE_ID -` | Admin. Prepend one exact, website-specific `blockRule` from stdin to a stopped profile. Preserve unrelated settings and check the current profile revision. |
| `loading set PROFILE_ID -`, `loading reset PROFILE_ID` | Replace the stopped profile’s policy from stdin or explicitly remove it. |
| `overrides SESSION_ID list`, `source SOURCE_ID` | List test resources and explicitly read a selected original. |
| `overrides SESSION_ID preview-file SOURCE_ID FILE`, `preview-replace SOURCE_ID -` | Read a UTF-8 file (or stdin) or a JSON patch on stdin. Review the returned source, before and after. |
| `overrides SESSION_ID enable PREVIEW_ID`, `disable SOURCE_ID`, `discard`, `clear` | Apply the reviewed result, disable a mapping, drop a pending preview or remove all active replacements. |
| `open PROFILE_ID URL [--request-id ID]` | `profile.open`, with retained lease or atomic acquisition. |
| `acquire SESSION_ID`; `release SESSION_ID`; `stop SESSION_ID` | Control lifecycle. Use `command` to set acquire `inputMode`; the adapter fills the authenticated owner. |
| `recover SESSION_ID [--request-id ID]` | Recover eligible control for this credential/client; never repeat interrupted input. |
| `attach SESSION_ID [--request-id ID]`; `detach SESSION_ID` | Admin-only external control; attachment output contains a private ticket. |
| `observe SESSION_ID` | Options: `--page`, `--find`, one of `--scope-ref`/`--scope-selector`, `--interactive-only true|false`, `--max-elements 1..500`, `--diff`, `--to-file`. |
| `evaluate SESSION_ID EXPRESSION` | `--page ID`, repeated `--frame SELECTOR`, `--world isolated|page`, `--timeout 1..30000`, `--request-id ID`. |
| `console SESSION_ID`; `network SESSION_ID` | `--page ID`, `--cursor CURSOR`, `--limit 1..200`. |
| `act SESSION_ID ACTION_JSON` | One BrowserAction. Options include `--request-id ID` and `--expected-target JSON`. |
| `batch SESSION_ID BATCH_JSON` | 1–20 actions and an optional final observation. Use `--request-id ID` for a stable receipt. |
| `upload ABSOLUTE_PATH`; `downloads SESSION_ID` | Private file staging; complete session download metadata. |
| `rows SESSION_ID SELECTOR` | `session.rows` with optional `--limit 1..500`, `--offset N` and `--expected-target JSON`. Reads live text and links. |
| `collect SESSION_ID [SELECTOR]` | `session.extract`, default selector `article`, default name `CLI collection`. Optional `--limit 1..500`, `--name TEXT`, `--query TEXT`, `--append COLLECTION_ID`, `--expected-count 0..10000000` and `--expected-target JSON`. |
| `tasks [SEARCH]`; `task-defaults`; `task TASK_ID` | List/search definitions, current defaults, or one definition. |
| `task-save TASK_INPUT_JSON` or `task-save -` | Save a full Task input object using an argument or stdin. Use `command -` for a stable request ID. |
| `run TASK_ID [--capture-revision N]`, `runs [TASK_ID]`, `run-status RUN_ID` | Start, list and inspect. Supply the reviewed revision only for an archive-enabled start. Use `command -` for additional guards, filters and pagination. |
| `records RUN_ID [CURSOR]`; `events RUN_ID [CURSOR]` | Paged Run rows/events. Use `command` for a custom limit. |
| `compare RUN_ID [BASELINE_RUN_ID]` | Compare with explicit or accepted baseline; use `command` for further pages. |
| `repeat RUN_ID [--capture-revision N]`, `pause RUN_ID`, `cancel RUN_ID` | Repeat, pause or cancel. For a repeat with capture enabled, approve the original revision again. |
| `resume RUN_ID EPOCH [NOTE]` | For an ordinary pause. A nonempty attention ID requires human authority and cannot be used by a bearer agent. |
| `run-export RUN_ID json|csv|markdown` | Saved result packet artifact. |
| `command -` | Read one JSON command from stdin. Use a private pipe or file for credentials. Input and the serialized request are each limited to 2 MiB. |
| `command COMMAND_JSON` | Full tagged contract: profile maintenance/Keep, pacing, attention, exact binding, proposal review preparation/verification, export, checkpoints and all paged reads. Human-only transitions remain in the app. |

For generic CLI `command` (including stdin) and direct HTTP, include a stable `requestId` whenever the command table requires it. These commands are validated before dispatch. CLI shortcuts and typed MCP tools can generate IDs for supported operations. For a retry that must preserve intent, supply the ID explicitly through an available flag or generic CLI command and retain it. A newly invoked convenience command with a new generated ID is a new intent. Lease fields remain private and are injected automatically.

## MCP mapping

Use generated Connections configuration for the executable, arguments and environment. MCP exposes this focused subset; HTTP and the CLI `command` form cover the complete command table above. Human-only commands remain human-only across adapters.

| MCP tool | Input and command mapping |
| --- | --- |
| `aperture_open` | `profileId`, `url`, optional `requestId` → `profile.open`; uses this client’s private grant and returns public control metadata. |
| `aperture_capture` | Use `stats` or `export` with `sessionId`. Export accepts `requestId`. Use `lookup` with `artifactId` and the exact `input` key for bytes. Use `replay` with `artifactId` and optional `input` for the index or a document. See [response evidence](../response-evidence.md). |
| `aperture_challenge` | `sessionId` → read `Session.challenge` for that session (kind, label, provider, model, phase, attempts, origins and evidence). The runtime solver runs automatically; this is a read-only view. |
| `aperture_workspace` | `view?` defaults to `all` for compact state. `mine` lists this controller’s running sessions. `capacity` reports reservations and free slots. |
| `aperture_proxy` | `operation` is `list` (optional `cursor` and `limit` 1–500), `check` (`proxyId`), `bind` (`profileId`, `proxyId`, `expectedProxyIp`) or `unpin` (`profileId`). Maps to `proxy.list`, `proxy.check` or an admin `profile.update` on a stopped profile. Bind and unpin also accept the optional `proxyGuard` precondition. Unpin keeps the proxy. |
| `aperture_create_profile` | ProfileInput directly → `profile.create`. |
| `aperture_start` | `profileId` with optional `display`, legacy `headless`, `inputMode`, `preset`, `pageLoading` → `session.start`; otherwise optional `url`, `engine`, `display`, legacy `headless`, `inputMode`, `preset`, `pageLoading` → `session.quick`. Optional `dialogs`, `allowedOrigins`, `consoleCapture` and admin-only `capture` apply to either start form. `preset: "minimal-ssr" \| "direct-static"` or `pageLoading` overrides loading for that session without mutating the saved profile (`direct-static` is rejected while `strictProxy: true`). Display defaults to `headless`. |
| `aperture_control` | `sessionId`, `operation` (`acquire`, `recover`, `attach`, `detach`, `release`, `stop`, `attention`), optional `reason`. Acquire fills owner automatically and accepts optional `inputMode`; other operations reject that option. Recover and attach accept optional `requestId`. Recover rotates eligible owned control without replaying an action. Attach and detach require admin scope; attach returns a private single-use ticket. Attention has a default reason. A person resumes a paused Session in the app. |
| `aperture_set_input_mode` | `sessionId`, `inputMode` (`rules`, `instant` or `natural`) → `session.pacing`, using this connection's current grant. |
| `aperture_observe` | `sessionId`, optional `pageId`, `find`, `scope`, `interactiveOnly`, `maxElements`, `diff`, `toFile` → `session.observe`. Adapter default: interactive elements. `toFile: true` requires run scope. |
| `aperture_evaluate` | `sessionId`, `expression`, optional `pageId`, `frame`, `world`, `timeoutMs`, `requestId` → `session.evaluate`. |
| `aperture_console` | `sessionId`, optional `pageId`, `cursor`, `limit` → `session.console`. |
| `aperture_network` | `sessionId`, optional `pageId`, `cursor`, `limit` → `session.network`. |
| `aperture_act` | `sessionId`, `action`, optional `requestId` and `expectedTarget` → `session.act`. |
| `aperture_batch` | `sessionId`, `actions` (1–20), optional `observe`, `requestId` → `session.batch`. |
| `aperture_rows` | `sessionId`, `selector`, optional `limit`, `offset` and `expectedTarget` → `session.rows`. Read from `rows.items` and continue with `rows.nextOffset`. |
| `aperture_collect` | `sessionId` plus ExtractInput fields and optional `expectedTarget` → `session.extract`. returns a collection summary, `added`, and `duplicates`. |
| `aperture_collection_records` | `collectionId`, optional `cursor`, `limit` → `collection.records`. |
| `aperture_operations` | Optional `cursor`, `limit`, `status`, `sessionId` → `operation.list`. |
| `aperture_attention` | Optional `cursor`, `limit` → `attention.list`; returns exact count, stable IDs, links and allowed actions. Human reconciliation stays in the app. |
| `aperture_propose_write` | `sessionId`, `title`, `action`, `verification`, optional `requestId` → `proposal.create`. |
| `aperture_verify_write` | `proposalId` → `proposal.verify`. |
| `aperture_export` | `collectionId`, `format` → `collection.export`. |
| `aperture_screenshot` | `sessionId`, optional `image: true` → `session.screenshot`; image content is `image/jpeg` with artifact metadata and dimensions. |
| `aperture_upload` | Absolute local `path` → private upload staging over HTTP; returns `fileId`, size and SHA-256. |
| `aperture_downloads` | `sessionId` → `session.downloads`; tracked download metadata and verified artifact IDs. |
| `aperture_checkpoint` | `checkpointId`, optional `name` → restore; otherwise `profileId` → create. Supply one of the two IDs. |
| `aperture_tasks` | `operation`: `defaults` (no additional fields), `list` (`query?`, `cursor?`, `limit?`), `get` (`taskId`), `preview` (`taskId`, `sessionId`), or `archive` (`taskId`, `expectedRevision`, `archived`, `requestId?`). Preview uses retained control; archive requires admin. Inline preview configuration uses HTTP or CLI `command`. |
| `aperture_save_task` | Name, full typed config, optional ID/expectedRevision/description/requestId. Requires admin scope. |
| `aperture_run` | `operation`: `start` (`taskId`, `taskRevision?`), `repeat`/`pause`/`cancel` (`runId`), `resume` (`runId`, `expectedEpoch`, `note?`, no human attention ID), `export` (`runId`, `format`). Archiving requires `captureRevision` on `start` and `repeat`. All accept `requestId?`. Resolving attention requires human authority; this tool cannot accept a baseline. |
| `aperture_run_output` | `view`: `list` (`taskId?`, `cursor?`, `limit?`), `get` (`runId`), `records`/`events` (`runId`, `cursor?`, `limit?`), `compare` (`runId`, `baselineRunId?`, `cursor?`, `limit?`). Filter Run status through HTTP or CLI `command`; this tool has no `status` field. |
| `aperture_bind` | Session ID, exact `binding`, optional stable request ID. Uses retained control grant. |
| `aperture_cache_stats` | No arguments → `cache.stats`. Returns aggregate counters without URLs, request content or profile identities. |
| `aperture_list_personas` | No arguments → `persona.list`. Returns compact summaries and reuse counts of saved private personas. |
| `aperture_list_extensions` | No arguments → `extension.list`. Read-only inventory of managed extensions, SHA-256 digests, WAR warnings, and profile reuse counts. |
| `aperture_persona_presets` | No arguments → `persona.presets`. Returns curated Chromium persona presets. |
| `aperture_import_persona` | `document` → `persona.import` (admin). Validates and stores a captured `PersonaDocument` JSON privately. |
| `aperture_lint_persona` | `input` → `persona.lint`. Checks persona policy/document coherence against engine, host OS and proxy status. |
| `aperture_health` | `sessionId` → `session.health`; read-only runtime reachability and recycle recommendation. |
| `aperture_wait_for_challenge` | `sessionId`, optional `timeoutMs` → `session.waitForChallenge`; live challenge wait with destination verification. |
| `aperture_restart` | `sessionId`, optional `waitMs` → `session.restart`; restarts an eligible saved-profile session under agent control. |
| `aperture_page_loading` | `sessionId` plus `pageLoading`, `preset: "minimal-ssr" \| "direct-static"`, or `clear: true` → `session.pageLoading`; live interception update without restarting Chromium. |
| `aperture_fetch` | `sessionId` and `input: FetchInput` → `session.fetch`. Use `input.cache: "public"` only for an anonymous same-origin GET. Omit `cache` for regular session reads. |
| `aperture_clone_warm` | `profileId` → `profile.cloneWarm` (admin); clones a stopped warmed saved profile and its user-data directory with a new seed. |
| `aperture_cleanup_plan` | `profileId` → `profile.cleanupPlan` (admin); lists exact blockers and next steps for trash, restore or purge. |

The [agent adapter](../../internal/agent/client.go) owns token discovery and private grants; [CLI](../../internal/agent/cli.go) and [MCP](../../internal/agent/mcp.go) own these convenience forms. Contract regressions belong at the [Workspace command tests](../../internal/workspace/review_test.go), [HTTP boundary](../../internal/api/server_test.go) and [MCP boundary](../../internal/agent/mcp_test.go). Test source records coverage intent; dated runs are recorded in [Validation](../VALIDATION.md).

## Display, identity and geometry

Native engines declare `window`, `background` and `headless` in `displayModes`. The Linux fingerprint worker currently declares only `window`, meaning its headed window inside Xvfb. It has no native host window and no implemented headless selector. An agent must explicitly choose `window` for that engine. Its existing virtual sizing is retained.

Legacy `headless: true` maps to `display: "headless"`; `false` maps to `window`. Supplying a conflicting `display` returns `validation_error` naming `display`. CLI accepts `start <profile-id> --display headless` and `quick [url] --display background`, plus legacy `--headless` or `--headless=false`. Native background windows have no startup window, stay behind other applications and are never activated by Aperture until Show. Page-created popups may bring Chrome forward. Minimizing is not the background mechanism.

`session.identity` contains `coverage: "complete" | "partial"` and up to 20 distinct `gaps: [{context, field, reason, at}]`. Repeated gaps refresh their timestamp, and the newest 20 are kept. Page and iframe overrides complete while the target is paused. Worker overrides, including service workers, are written while the worker is paused and their replies are collected after resume; a failed reply records a gap for that worker. Verification follows resume. An override failure closes the affected page or the page owning an iframe. A verification mismatch on an iframe or worker records a gap without closing the top page. A top-page mismatch fails launch; later mismatches record gaps. Targets that disappear during setup are dropped silently. Only a failed release or close of a target that still exists terminates the browser. Cancelled proxy requests and detached targets do not terminate the session; proxy authentication remains fail-closed. Profile page targets are configured regardless of URL, including `chrome://newtab`; browser UI targets and `chrome-extension://` URLs are excluded and resumed. Coverage describes applied profile settings, not universal website acceptance.

`session.geometry` reports `requested`, observed content/window/screen dimensions, `devicePixelRatio`, `verified`, an optional `reason`, and `virtualDisplay`. Native content size is corrected through real window bounds at launch, when Aperture creates a background window, and at Show, and verified within 2 CSS pixels, without device-metrics emulation. Tab selection and polling observe geometry without resizing. Maximized, fullscreen or manually resized windows report `verified: false` with reason `user_window_state`. Headed viewports exceeding a known host work area report `verified: false`, reason `exceeds_display`. Headless virtual displays keep physical pixels, scale factor and logical work area distinct. The headless screen switch passes the physical size, the host DPR and work-area insets in physical pixels; Chromium divides them by the DPR, so the page's `screen` equals the host's logical size and work area. They use host main-display data on macOS, or a recorded 1920×1080, scale-1 default when unavailable. Worker geometry records its Xvfb display. Unverified geometry must not be treated as an exact viewport.

A short inspection deadline reserves time for current tab metadata. A failed measurement leaves `geometry.verified` false and reports a reason. Check [rendering evidence](../rendering-validation.md#expansion-contexts-and-display-2026-10-10) for historical measurements and the [release checks](../RELEASE.md) for the current candidate requirements.

## Observation options

`session.observe` accepts these optional fields. MCP and CLI default `interactiveOnly` to `true`; the UI and direct runtime default it to `false`.

| Field | Meaning |
| --- | --- |
| `find` | Case-insensitive substring of publishable name, role, tag, type or value. Returns at most `min(maxElements, 50)` elements. Sensitive control values are excluded before matching. |
| `scope: {ref}` or `{selector}` | One connected element. Limits text and elements to its subtree, including open shadow roots and allowed descendant frames. A selector starts in the top document. |
| `interactiveOnly` | Keeps actionable elements when true. Visibility filtering happens before the element cap. |
| `maxElements` | Integer 1 to 500; default 150. |
| `diff` | Compares the preceding successful snapshot with the same resolved scope, find, effective defaults and cap. `diff` and `toFile` do not change filter identity. |
| `toFile` | Writes the complete bounded, filtered snapshot as a JSON observation artifact, including when the inline result is a diff. Requires run authority to create the artifact; reading it requires read authority. |

Snapshots carry `snapshotId`, and compatible diffs carry `baseId`, `diff.added`, `diff.changed` and `diff.removed`. A removal means absence from this filtered, capped result. Diff requests report `baseline: "missing" | "incompatible" | "compatible"`; missing baselines and participating-frame replacements return a full snapshot. Elements carry `frame: {path, origin}`. The exported full snapshot retains the baseline reason. `cacheStatus` is `"full"` for full snapshots, `"cached"` for compatible diffs, and `"full_uncached"` or `"diff_uncached"` for oversized replies. Cache refusal drops the preceding baseline for that filter.

Coverage reports entered `frames`, `excludedOrigins`, `unavailableFrames: [{path, origin, reason}]` and `limitedBy`. Unavailable child frames are coverage gaps; a changed or unavailable top document or requested scope fails the observation. A child frame that leaves allowed origins during capture is excluded from published text and elements. Limits are 20 frames, depth 5, 5,000 candidate elements per frame and 20,000 text characters. Roles and tag names are capped at 64 characters; titles are capped at 500. Open shadow roots are entered; closed roots are excluded. Origins outside `allowedOrigins` are reported without reading their document contents. Frame paths are descriptive; use references or selector chains for input.

References identify a page, frame document epoch and backend node. The same live node keeps its reference across observations. Document replacement, frame removal and target-session replacement expire that frame's references and its descendants. Expired references return `stale_observation`. Retention is 600 references per page and 2,000 per session. Baselines retain at most 8 filters per page and 4 MiB per session, with least recently used eviction; failed snapshots do not advance them.

The shared locator is `{ref}` or `{selector, frames?: [selector...], shadow?: "open"}`. Each frame selector resolves one iframe from the previous document. The final selector resolves in that frame, piercing open shadow roots only with `shadow: "open"`. Zero matches return `target_not_found`; multiple matches return `target_ambiguous`. Bindings, verification and capture conditions use the same resolver. Persisted Task bindings and page conditions require selectors; temporary `ref` locators return `invalid_request` there. Ad hoc `session.bind` still accepts references. Proposal approval checks the main document and the action's target document; unrelated frames do not contribute to its draft digest. Scaled or transformed OOP frames are rejected for clicks until their coordinate mapping is qualified. Scope checks cannot establish that every transient redirect or popup stayed in scope. Naming an excluded frame returns HTTP 403 `frame_out_of_scope`, failed, without revoking control. A top document leaving scope, or navigation after dispatch leaving scope, returns `scope_violation` and revokes agent or Run control into attention. Human control and its generation are preserved. Affected Runs retain the scope failure and its cause.

## Dialogs, downloads and ad hoc scope

Starts default to `dialogs: "auto"`. Policy applies only to mediated agent or Run control. Human window dialogs stay native; human headless dialogs appear in the desk without revocation. Auto accepts alert and beforeunload and dismisses confirm and prompt. The runtime retains 50 redacted history entries; observations include the latest five and `dialogHistoryTotal`. Messages have a 500-byte limit. `dialogs: "attention"` revokes mediated control when a dialog opens. Observation returns cached `dialog {dialogId, pageId, docKey, type, message, defaultPrompt?}` while the page is blocked. The Browser desk exposes Accept, Dismiss and prompt text prefilled from `defaultPrompt`. An explicit empty prompt answer remains empty. Dialog context needed by an unresolved operation is retained on its receipt; ordinary session history remains bounded memory. Answering, native dismissal and tab closure leave attention and revoked leases unchanged. Concurrent dialogs are presented in order.

Downloads use GUID physical filenames under private per-session directories; suggested names are sanitized metadata with control and Unicode format characters removed. The worker mounts its private host directory at `/downloads`. Limits are three concurrent downloads per session, ten per workspace, `downloadMaxBytes` per file and 1 GiB aggregate in flight. Completion verifies a regular private file, size and SHA-256 before publishing an artifact. Interruption cancels the download and removes partial files; Stop and crash interrupt in-flight downloads. Ordinary artifact read authority applies to completed downloads. Observations include active downloads, the last ten finished entries and `downloadsTotal`; `session.downloads` returns the full list for that session.

Omitted `allowedOrigins` is unrestricted. A present list contains 1–32 HTTP(S) origins. Checks compare canonical effective security origins, including inherited frame origins; opaque or unknown frame origins fail closed. Top-level `about:blank` is permitted for startup. Navigation and input check scope before dispatch and after dispatched actions, including errors. The start URL is checked before launch, and startup navigation is checked afterward. A detected violation revokes only mediated control and moves it into attention. Human input and the human preview skip scope checks. Ad hoc startup preserves restored tabs; only Runs retire them. These checks provide mediated control boundaries, not network isolation, and cannot catch every transient redirect or popup.

CLI `upload /absolute/file` and MCP `aperture_upload {path}` read the adapter's opened regular-file descriptor and stream to `POST /api/uploads`; symlinks to regular files are allowed. Direct server-side file paths are rejected. Both sides enforce 20 MiB, and incomplete uploads are removed. Saved Task file bindings and unresolved proposals retain staged uploads through use and expiry. After the last reference is removed, unconsumed uploads expire 24 hours after the later of staging and reference removal. Ad hoc consumed staging is removed after active readers finish. Browser session copies remain until confirmed browser termination.

MCP schemas enumerate action types, display, input mode, dialog policy, wait state and export format. Workspace validation errors include `details.field` for invalid wait settings, for example `action.condition.state`. New browser tests for these behaviors are written and compile, but require the parent's browser qualification run.


### Evaluate and buffered diagnostics

`frame` is a chain of iframe selectors, starting in the top document. Each selector must resolve exactly one iframe. Omit it for the selected page's top document. Restricted sessions compare the frame's effective security origin with `allowedOrigins`; opaque or unknown origins fail closed. A refusal before dispatch records a failed operation. An exception (`evaluation_error`), timeout (`browser_timeout`), or `serialization_error` after dispatch records an uncertain operation.

Evaluation awaits promises. JSON results use `{type: "json", value, truncated: false, bytes}` up to 64 KiB of encoded JSON. `undefined` has `type: "undefined"` and no value. BigInt has `type: "bigint"` and a decimal-string value. Cyclic values and other nonserializable results return `serialization_error`. Larger results omit `value` and return `truncated: true` with a UTF-8 JSON-text prefix of at most 2 KiB in `preview`; the preview is text, not a JSON value to parse. `bytes` describes the full encoded result. Replies are sealed for replay for ten minutes while the original credential, client and grant remain valid. Reusing a request ID with another expression or context returns `request_conflict`.

Aperture passes the original source unwrapped to `Runtime.evaluate`, with `replMode: false`, `awaitPromise`, an execution timeout and `returnByValue: false`. Top-level `let`, `const` and `class` declarations persist in their document's world; redeclaration follows native JavaScript rules. Object results are serialized in that world before transferring a bounded envelope. Primitive values arrive over CDP in full and are capped in the controller. The 64 KiB cap bounds the published result, not all transport.

Isolated evaluation uses the context ID from `Page.createIsolatedWorld` without enabling Runtime discovery. Page-world evaluation uses the checked frame's discovered `uniqueContextId` on its owning target session, verified against the document before dispatch. Both worlds recheck the document after dispatch; a changed document returns `stale_observation` and records an uncertain operation. Expressions are never retried in a replacement context. Isolated numeric context IDs retain a narrow race during a process swap; post-dispatch checks cannot undo effects. The requested deadline bounds execution, including awaited loops, with best-effort target termination after a dispatched timeout or cancellation. Cancellation returns `action_interrupted`. An unfinished post-dispatch scope check returns the value with `scopeVerification: "unverified"`; only an actual scope violation revokes mediated control.

The first explicit `world: "page"` evaluation enables Runtime discovery on the session's page and iframe targets until the session stops. Explicit console capture enables it from launch. Sessions expose `runtimeEnabled` and `runtimeEnabledReason: "page_evaluation" | "console_capture"`, also shown in the Browser desk details. Runtime discovery is a detectable tell. Later isolated evaluations do not disable it, and page-world evaluation does not enable console capture.

The isolated world separates JavaScript globals only. It shares the document, origin permissions and network access with the page. It is not an origin or network sandbox, and an expression can change page state.

Console capture is disabled unless `consoleCapture: true` was supplied at session creation. CLI start/quick uses `--console-capture`; MCP uses the same boolean on `aperture_start`. Without capture, `session.console` returns `{enabled: false, items: [], nextCursor: "", droppedBefore: 0}`. Network capture stays on. External clients and user-opened DevTools can enable Runtime independently.

Each page retains up to 500 entries and 1 MiB per diagnostic history; the session retains at most 4 MiB across both histories. A single console or exception event above 1 MiB can be dropped before decoding so browser replies can proceed. These losses count toward the console history watermark. IDs increase across the session. `droppedBefore` is the greatest evicted ID for the requested history across the session, including retired page buffers. Cursors belong to the same session, history and page filter. The loss watermark is conservative when a page filter is supplied. Network updates replace their buffered version with a newer ID, so continuation reads include status and completion changes. Histories are not persisted and end with the runtime session.

Console entries include `id`, `pageId`, `frame`, `docKey`, `level`, `text`, `url`, `line` and `at`; Aperture consumes protocol values and previews without explicitly invoking getters or stringification. Browser serialization may have observable effects; console capture can increase detectability. Network entries include `id`, `requestId`, `pageId`, `frame`, `docKey`, `method`, `url`, `type`, `status`, `failed`, `errorText`, `bytes`, `startedAt` and `finishedAt`. Redaction happens before buffering: URLs omit user information, query and fragment; known injected values, authorization/cookie values and recognized secret assignments are removed. Console text is capped at 2 KiB. Free-text secrets cannot be recognized exhaustively. Only text uploads of at most 4 KiB and typed/bound values from six bytes are registered. Old values are evicted at the 1 MiB or 4,096-value budget; affected reads report `redaction: "degraded"`. Console arguments are capped before redaction, and a bounded diagnostic queue keeps processing off the coordinator. Dropped queue events also advance `droppedBefore`. Compare that watermark with the last entry ID consumed to detect new loss.

## Managed extensions, synchronizer, schedules, warm-up and devices

`cookie.export` and `cookie.import` also accept `format: "storageState"` to round-trip Playwright-compatible `{cookies, origins}` JSON with full Chromium cookie attributes (`sameSite`, `priority`, `sourceScheme`, `sourcePort`, `partitionKey`) and per-origin `localStorage`.

| Command | Authority | Parameters |
| --- | --- | --- |
| `extension.list` | `read` | None. Lists managed extensions, SHA-256 digests, WAR warnings, and profile reuse counts (also MCP `aperture_list_extensions`). |
| `extension.import` | `admin` | `input: {path, id?}`, `requestId`. Imports an unpacked dir, `.zip`, or `.crx` into `<dataDir>/extensions/` with traversal/symlink/size guards and WAR inspection. |
| `extension.pin` | `admin` | `profileId`, `input: {pins}`, `requestId`. Binds SHA-256-verified managed extensions to a stopped profile (included in Run digest v3). |
| `extension.delete` | `admin` | `id`, `input: {version}`. Deletes an unpinned managed extension version (`409 extension_in_use` if pinned). |
| `sync.list` | `read` | None. Lists semantic staggered multi-window sync groups. |
| `sync.create` | `run` | `input: {name, leaderSessionId, followerSessionIds, minDelayMs?, maxDelayMs?, allowCrossOrigin?}`, `requestId`. |
| `sync.pause` | `run` | `id`. Pauses a sync group. |
| `sync.resume` | `run` | `id`. Resumes a paused sync group. |
| `sync.delete` | `run` | `id`. Deletes a sync group. |
| `sync.dispatch` | `run` | `id`, `input: {actions, leaderLease?, followerLeases?, seed?}`, `requestId`. Dispatches leader then staggered followers preserving per-session leases, motor personas, Proposals, and origin-divergence pause. |
| `warmup.recipe` | `read` | `input: {profileId, urls, dwellSeconds?, scrollSteps?, inputMode?}`. Returns a validated warm-up `TaskConfig` without fabricating trust scores. |
| `schedule.list` | `read` | None. Lists RRULE-based scheduled runs. |
| `schedule.save` | `admin` | `input: {id?, name, taskId, taskRevision?, expectedProfile?, rrule, timezone, jitterSeconds?, missedRunPolicy?, enabled?}`, `requestId`. |
| `schedule.setEnabled` | `admin` | `id`, `enabled`, `requestId`. Enables or disables a schedule. |
| `schedule.delete` | `admin` | `id`. Deletes a schedule. |
| `schedule.triggerNow` | `run` | `id`, `requestId`. Queues the pinned task revision immediately unless the profile already has an active run. |
| `device.list` | `read` | None. Lists discovered physical Android devices and bindings. |
| `device.discover` | `admin` | None. Runs `adb devices -l` and updates device inventory without modifying browser data. |
| `device.bind` | `admin` | `input: {deviceId, profileId}`, `requestId`. Binds a physical device exclusively to one profile (1 device = 1 profile). |
| `device.unbind` | `admin` | `input: {deviceId}`, `requestId`. Unbinds a device when no active lease holds it. |
