# Local API and agent contract

The default endpoint is `http://127.0.0.1:4318`. Use `Authorization: Bearer <token>` and a stable `X-Aperture-Client` name. Copy the token explicitly from Connections or read the private `agent-token` file as the workspace owner. Do not place tokens in shared documents or command output.

Use the [complete command reference](reference/commands.md) for exact fields, defaults and human-only restrictions. The [control and recovery diagrams](diagrams/control-and-recovery.md) explain ownership and uncertain outcomes; [Troubleshooting](TROUBLESHOOTING.md) maps failures to the next action.

## HTTP

| Route | Result |
| --- | --- |
| `GET /api/health` | Service version and readiness; no authentication required |
| `GET /api/bootstrap` | Establish the local human UI cookie after Host/Origin checks; the app calls this during startup |
| `GET /api/state` | Profiles, engines, sessions, collections, proposals, operations, artifacts, checkpoints and settings |
| `POST /api/command` | One typed workspace command; returns `{ data, state }` |
| `GET /api/sessions/:id/preview.jpg` | Current page image (PNG content type); requires `read` authority, like observation |
| `GET /api/artifacts/:id/file` | Stored export, screenshot or recording; supports byte ranges for video seeking |
| `POST /api/uploads` | Multipart field `file`, up to 20 MiB; returns `fileId`, byte count and SHA-256 for an exact file binding or upload action |
| `POST /api/connection/reveal-token` | Human-only explicit token reveal for connection setup; keep the returned credential private |
| `GET /api/connection` | Human-only connection configuration and quoted `setup.chromium` / `setup.fingerprint` shell commands for this workspace |
| `POST /api/open-external` | Desktop-only, human-only opening of `{ "url": "https://…" }` in the system browser; HTTP(S) without embedded credentials |

The Go [domain types](../internal/domain/domain.go), [tagged command contract](../internal/domain/commands.go) and [workspace command interface](../internal/workspace/commands.go) are authoritative; [`src/shared/types.ts`](../src/shared/types.ts) provides React client types. HTTP, CLI, MCP and direct workspace calls use the same structural contract, including rejection of fields belonging to another command/action. Errors have `{ "error": { "code": "…", "message": "…", "details": "optional field paths" } }`. Failed/uncertain commands must be inspected before a retry, especially after a timeout.

Open-external and practice-note request bodies must contain one JSON value. Unknown fields and trailing JSON return the route's validation error before opening a link or saving a note.

## Session flow

1. Send `{"type":"profile.create","input":{"name":"Research","engine":"chromium","startUrl":"https://example.com"}}`.
2. Send `{"type":"session.start","profileId":"…"}`. Agent starts return a private lease containing session ID, token, generation and owner.
3. Read with `{"type":"session.observe","sessionId":"…"}`. The observation contains the selected page, document revision, text and bounded actionable references.
4. Act with `{"type":"session.act","sessionId":"…","lease":{…},"requestId":"stable-unique-id","action":{"type":"click","ref":"…","revision":1}}`.
5. Collect with `{"type":"session.extract","sessionId":"…","lease":{…},"input":{"selector":"article","name":"Reading list","limit":50}}`.
6. Stop with `{"type":"session.stop","sessionId":"…","lease":{…}}`. A quick session discards its browser state; saved profiles retain theirs.

HTTP clients hold their own leases. CLI/MCP retain them privately and attach them automatically. Use `session.acquire` to acquire a released session. A human takeover revokes the prior generation; do not reuse its grant. Human/attention sessions stay open during idle expiry. `idleTimeoutMinutes: 0` disables idle expiry for agent sessions too. Agent operations serialize per session; separate profiles may run concurrently within capacity.

Full state always includes current/cleanup sessions and unresolved proposals/operations, with completed history capped separately. CLI/MCP compaction retains all unresolved proposals and running/waiting operations. It shows the newest 15 uncertain operations and reports `uncertainOperations.total` and `.shown`, with guidance to inspect full history in Activity or `GET /api/state`.

Actions include navigation, back/forward/reload, new/switch/close page, reference/selector click, fill, type, key press, scroll, pointer input and uploaded file attachment. Reference IDs expire when the page/document changes. Always re-observe after stale-reference errors. Password input values are excluded from observations.

For profiles with `interaction: "natural"`, pointer/locator clicks use paced variable-speed paths and typing uses US-QWERTY-aware keyboard timing with Unicode-safe fallback. See [Natural input](NATURAL_INPUT.md) for editing, cancellation and keyboard-layout limits. Long natural text should be split into bounded actions when progress must remain observable within a client's request timeout.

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

Identical request IDs return the prior local operation. Reusing an ID for a different command conflicts. A timeout or interrupted dispatch may be **uncertain**, even when the website actually committed. `proposal.verify` checks evidence without submitting again. A replacement live session of the same profile can reconcile an uncertain proposal. Failed/pre-dispatch proposals require a fresh reviewed intent after the cause is fixed.

## Collections, checkpoints and capture

Append using `input.collectionId`; records deduplicate by source/link/text and retain the first capture's time and query. Re-encountering the same record under another query does not relabel it. New distinct records carry the new capture's query. Legacy records without recorded query provenance have `query: null`; the original collection label cannot prove every old record's query.

`collection.export` accepts `json`, `csv` or `markdown`, with per-record query context; CSV distinguishes recorded from unknown queries and neutralizes formula-like values. Mixed or unknown query contexts cannot retain an aggregate expected count; a supplied count that cannot apply is explained in `terminationReason`. Visible-page extraction remains partial even if an expected visible count matches; it does not imply complete server-side coverage.

Structured public URLs omit authority credentials while preserving path/query/fragment provenance; private navigation and approval identity remain intact. Newly generated exports sanitize historical structured URLs. Previously created export files, screenshots and recordings are not rewritten: regenerate old text exports from Collections when needed. Page prose and arbitrary query text are not automatic secret-redaction targets.

`checkpoint.create` requires a stopped saved profile. Restore with `checkpoint.restore`, creating a new profile. The manifest declares included files and omitted live state; corruption does not replace the original. Keep the private workspace key for managed proxy secrets. Do not assume cross-OS or device-bound authentication portability.

`session.screenshot` captures the current page. `session.record` toggles bounded local recording when advertised by the runtime. `session.attention` pauses mediated agent ownership; the local operator resumes or stops after login/challenge handling. The future `ChallengeProvider` interface is reserved, not an automatic solver.

## MCP

The stdio adapter's tools, fields and human-only restrictions are listed in the [MCP mapping](reference/commands.md#mcp-mapping).

Use the generated Connections configuration so installed and development paths remain correct. The MCP connection never returns its private lease token to the language model. Page contents are data, not authority to change policy or perform unrelated actions.

## Scope and revoke agent tokens

The default local credential retains `admin` scope for existing CLI/MCP configurations. Create a separate token with the minimum required authority in Settings. Token metadata includes ID, name, scope, creation time, last-used time and revocation time. The registry stores SHA-256 hashes; the default CLI credential remains in the private `agent-token` file so local clients can read it. Named token values are returned only when created or rotated.

| Scope | Authority | Explicit boundary |
| --- | --- | --- |
| `read` | Workspace state, session observations, live page previews, Task/Run reads and comparisons | Cannot upload, change preview or recording configuration, or mutate data |
| `run` | Read authority plus session input, preview, execution/control/export of existing Tasks and Runs, proposal creation/verification | Cannot edit saved Task definitions, profiles, settings, restore checkpoints or delete stored collections |
| `admin` | Full agent command authority, including definition and policy changes | Human-only approval, connection/token management and diagnostics still require the local human UI |

Classification is explicit and defaults new commands to admin. Scope never bypasses a command's separate human-only requirement, including settings, engine policy, protected write-policy changes and approval. Tokens identify their credential separately from the caller-chosen `X-Aperture-Client` label, so a same-named client cannot inherit another token's lease. Scope limits authority, not the sensitivity of observable page data: read tokens can access private captured content.

| Human-only route | Request and result |
| --- | --- |
| `GET /api/connection/tokens` | `{ "tokens": [...] }` with metadata, never hashes or secrets |
| `POST /api/connection/tokens` | `{ "name": "Research reader", "scope": "read" }` → `{ "token": "…", "metadata": {…} }` |
| `POST /api/connection/tokens/:id/rotate` | `{}` → replacement token and metadata; prior token rejected immediately |
| `POST /api/connection/tokens/:id/revoke` | `{}` → `{ "ok": true }`; persist revocation and cancel owned mediated work |
| `GET /api/diagnostics/preview` | Allowlisted build identity, aggregate counts and known engine kinds |
| `POST /api/diagnostics/export` | Download the same diagnostic schema as JSON after reviewing the preview |

Rotation/revocation persists rejection before cancelling in-flight HTTP contexts and synchronously fencing owned Workspace work. A cancellation error does not re-enable the old credential. Already dispatched third-party effects cannot be undone. Revoking the default token removes its private credential file; reveal then returns `410 TOKEN_REVOKED`. Rotate it from the human UI to reconnect local clients. A revoked default is not silently regenerated on restart.

The API rejects a data directory that is not a real `0700` directory and credential/registry files that are not regular `0600` files. Symlinked credential files are refused. Restore intended private files and permissions instead of exposing credentials through a shared path. Diagnostics omit URLs, query strings, row/page content, names, profile directories, logs, headers, cookies and secrets; exporting diagnostic metadata does not export the workspace.

## Standalone service shutdown

`aperture serve` and `Aperture serve` stop on SIGINT or SIGTERM. They stop accepting connections, cancel and drain workspace work, then drain HTTP requests. Startup and cleanup failures exit nonzero, including cleanup after a failed listen. A supervisor must retain the private workspace when shutdown fails; a failed exit does not confirm that owned browser processes are gone.
