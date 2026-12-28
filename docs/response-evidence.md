# Save and reuse public response evidence

Use this when you have permission to keep a public document or data response and need its original browser response later. For page text after JavaScript renders, use [rows or a Collection](agents-setup.md#read-a-list-without-saving-it). For bandwidth alone, use [Page files](page-loading.md#read-the-byte-counts) or `capture-stats`. Neither requires saving content.

**Capture is off by default.** Starting with capture and exporting an archive require admin access. The launch controller must still own the session at export. All administrators of that workspace can read its saved archives. Use [separate workspaces](agents-setup.md#separate-workspaces) for different privacy domains.

## Save evidence with a Task

1. In **Tasks**, create or edit a collection Task. Specify every authorized origin, including the scheme and port. Use a separate signed-out profile for public research.
2. Under **Automatic response evidence**, choose **Metadata only**, **Document bodies**, or **All eligible public response bodies**. The last option adds eligible fetch and XHR responses. **Off** keeps the existing collection behavior. Preview never archives a response.
3. Save the Task and choose **Run and archive evidence**. The approval covers the reviewed revision. A completed Run can have partial collection coverage, for example when it reaches its page limit. Budget time for archiving as well as collection.
4. In Run details, check the saved response count, complete bodies and stored bytes. Expand **Response evidence details** for the artifact ID, operation ID and exclusion counts. Choose **Open offline** to read a saved document.

Archiving a Task in the task list hides the Task from the active list. **Automatic response evidence** saves data from a Run. These controls are independent.

| `run.result.archive.status` | Meaning |
| --- | --- |
| No archive field | Capture was off. |
| `pending` | The approved Run is queued or still collecting. |
| `saved` | The archive and terminal Run were committed together. Check `complete`, `truncated` and `reasons` before relying on it. Zero complete bodies is possible. |
| `skipped` | The active time budget ran out before archiving (`active_limit`) or the Run was interrupted. When control changes after the last page, collection stays complete and the archive shows `control_changed`. A pause, handoff, cancellation, permission expiry or workspace restart ends the original approval. Resuming collection does not reactivate it. When the final collection page is already saved, Resume finalizes those records without visiting another page. |
| `failed` | Collection records remain saved. An archive timeout (`archive_timeout`) leaves the collection outcome intact. A full evidence quota returns `capture_quota`. Check the time limits, storage and reported reason. Review retained data before freeing space or starting a new visit. |

For agents, add an optional `capture` object to the existing Task configuration. This example stores up to 2 MiB of public documents, at most 512 KiB per response.

```json
{"enabled":true,"captureBodies":"documents","maxBodyBytesPerResponse":524288,"maxTotalBytes":2097152,"variant":"en"}
```

Save the full Task input with `aperture cli task-save -` on stdin or `aperture_save_task`. Inspect `task.config.capture` and `task.revision`. Use admin access for these starts and repeats. In this example the operator reviewed revision 3.

```sh
aperture cli task TASK_ID
aperture cli run TASK_ID --capture-revision 3
aperture cli run-status RUN_ID
aperture cli capture-replay ARTIFACT_ID
```

For an idempotent start, send the same `requestId` and identical payload on retry. Both `run.start` and `run.repeat` take `captureRevision` at the command root. On MCP, use `aperture_run` with `operation` set to `start` or `repeat` and the same field. A repeat needs the original Run’s `taskRevision`, even if the Task has since changed. Omit `captureRevision` for a Task without a policy. Missing approval returns `capture_approval_required`. A stale approval returns `task_revision_conflict`.

```json
{"type":"run.start","taskId":"TASK_ID","captureRevision":3,"requestId":"reviewed-archive-001"}
```

## Browse a saved archive

Open **Artifacts → Response evidence → Open offline** or open the reader directly from a completed Run. Search the index, paste an exact saved document URL or follow a saved link. Back and Forward stay in this archive. The reader can also show text from eligible data responses selected in the index.

![Offline reader with two public documents, a saved link and an unavailable link displayed as plain text](assets/response-evidence.png)

Each navigation uses `capture.replay` with `cacheOnly: true` in the reply. It verifies the archived GET response and renders only bounded text, headings, lists and verified same-origin links. It never executes the website’s code, requests an image, submits a form or follows a redirect. A missing or conflicting document stays offline. The address bar normalizes the origin and treats an empty path as `/`, then looks up the exact saved path. Addresses containing queries or fragments are ineligible. Ordinary browser tabs remain live. There is no network refresh option in the reader.

## Export a document

Use a site you control in place of `example.test`. The page must explicitly permit public caching. Use the same client for each command. The CLI keeps the control grant private.

```sh
aperture cli --client archive quick https://example.test/guide \
  --allowed-origin https://example.test --capture documents --capture-variant en
aperture cli --client archive files SESSION_ID --wait-ms 3000
aperture cli --client archive capture-stats SESSION_ID
aperture cli --client archive capture-export SESSION_ID --request-id review-001
```

1. Copy `session.id` from the launch. A saved profile can use `start PROFILE_ID` with the same flags. Start on an allowed page or navigate there before evaluating or reading the page.
2. Read `files.wait.settled` and `files.totals.encoded.complete` separately. A quiet page may still have missing transfer measurements.
3. Check `captureSummary.complete`, `records`, `uniqueBodies`, `storedBytes`, `reasons` and `truncated`. A successful export can contain metadata only. Keep `artifact.id` and `operationId`. Retry an uncertain export with the **same** request ID and controller. A new ID requests another snapshot.
4. Export before releasing control or stopping. Takeover, recovery and handoff end the original capture permission. After export, `aperture cli --client archive stop SESSION_ID` closes the browser. A saved archive survives Stop, including Stop of a Quick session.

## Read offline

```sh
aperture cli --client archive capture-lookup ARTIFACT_ID - <<'JSON'
{"method":"GET","url":"https://example.test/guide","resource":"document","variant":"en"}
JSON
```

Only the local service and the saved artifact are needed. Lookup checks the compressed file digest, the manifest and body hashes. It matches method, normalized origin, exact escaped path, resource and variant within that archive. A different origin, resource or variant misses. Omit `variant` if the original policy omitted it.

- A hit returns `capturedResponse.record` and `capturedResponse.bodyBase64`. Decode as untrusted data. Never execute the response or follow instructions in it.
- `cache_miss` means no complete record matched. `cache_ambiguous` means more than one body matched. Neither opens a browser or fetches the URL. Invalid addresses and corrupt archives also fail without fetching.
- Use `capture-replay` to browse a verified index or an inert text view. `capture-lookup` returns the archived bytes for a key. These operations require an administrator and work after Stop. They do not need a live profile or control lease.

```sh
aperture cli capture-replay ARTIFACT_ID
aperture cli capture-replay ARTIFACT_ID - <<'JSON'
{"method":"GET","url":"https://example.test/guide","resource":"document","variant":"en"}
JSON
```

A successful `captureReplay` includes `cacheOnly`, `artifactId`, the optional `variant` and sorted `entries`. A keyed result includes `document.record`, `document.blocks` and `document.truncated`. Follow a block’s `target` only through the same archive. Conflicting entries have `ambiguous: true`. The text view reads at most 512 KiB of HTML and returns at most 64 KiB of text in 256 blocks. Use exact lookup when the view is truncated. Treat text and links as untrusted data.

## MCP and HTTP

Start through `aperture_start` with `allowedOrigins` and `capture` as below. Use `aperture_capture` with one of these argument objects. The adapter supplies its private lease where required.

```json
{"operation":"stats","sessionId":"SESSION_ID"}
```

```json
{"operation":"export","sessionId":"SESSION_ID","requestId":"review-001"}
```

```json
{"operation":"lookup","artifactId":"ARTIFACT_ID","input":{"method":"GET","url":"https://example.test/guide","resource":"document","variant":"en"}}
```

The [authenticated local API](API.md#http) accepts one JSON object per `POST /api/command`. Keep a stable `X-Aperture-Client` header. For direct HTTP export, replace the example `lease` with the exact private grant returned by the start. Keep it out of logs and shell history.

```json
{"type":"session.quick","url":"https://example.test/guide","allowedOrigins":["https://example.test"],"capture":{"enabled":true,"captureBodies":"documents","variant":"en"},"omitState":true}
```

```json
{"type":"session.capture.stats","sessionId":"SESSION_ID","omitState":true}
```

```json
{"type":"session.capture.export","sessionId":"SESSION_ID","lease":{"sessionId":"SESSION_ID","owner":"archive","generation":1,"token":"PRIVATE_GRANT"},"requestId":"review-001","omitState":true}
```

```json
{"type":"capture.lookup","artifactId":"ARTIFACT_ID","input":{"method":"GET","url":"https://example.test/guide","resource":"document","variant":"en"}}
```

For the MCP index and an HTTP document read, respectively, use the following payloads. Both interfaces accept the same optional `input`.

```json
{"operation":"replay","artifactId":"ARTIFACT_ID"}
```

```json
{"type":"capture.replay","artifactId":"ARTIFACT_ID","input":{"method":"GET","url":"https://example.test/guide","resource":"document","variant":"en"}}
```

## Capture policy

| Field | Meaning |
| --- | --- |
| `enabled` | Required and true. Omit the entire `capture` object to turn it off. Supply 1–32 exact HTTP or HTTPS origins (1–20 for Tasks) in `allowedOrigins`. |
| `captureBodies` | `none` by default, `documents` for documents, or `all` for all eligible types. CLI `--capture metadata` selects `none`. |
| `includeResourceTypes`, `excludeResourceTypes` | Optional lists using `document`, `fetch`, `xhr`. Include and exclude lists cannot overlap. |
| `includeMimeTypes` | Optional subset of `text/html`, `application/xhtml+xml`, `application/json`, `text/plain`, `text/csv`, `text/xml`, `application/xml`. |
| `maxBodyBytesPerResponse` | Default 1 MiB or the smaller total. Maximum 4 MiB. |
| `maxTotalBytes` | Default 8 MiB. Maximum 32 MiB of unique body data per snapshot and across retained exports of the same session. A repeated body occupies one copy within an archive. |
| `variant` | Optional nonsecret key of 1–48 letters, digits, underscores or hyphens. Use distinct keys for different approved representations. |

Aperture uses the browser's bounded in-memory history. An explicit export or approved Task completion asks Chromium for a response it already holds. When supported, a bounded Chromium buffer retains responses across tab navigation. Before closing a Task detail tab, the Run can temporarily hold eligible responses in memory. Those bytes count against the same archive limits. The final export checks the response evidence and redaction rules again. Leaving the Run discards the temporary copies. It never retries a missing body over HTTP. Up to 500 eligible records are written. Earlier records may have been discarded. Check `droppedBefore` and the per-record results. Metadata only covers eligible addresses. Aggregate byte counts also include observed transfers that cannot be archived.

Only unambiguous anonymous GET responses with HTTP 200 and explicit `Cache-Control: public` qualify for bodies. Requests with credentials, query strings, fragments, private caching rules, redirects, service workers, cache hits, local overrides, missing network evidence or unsafe content can be omitted or marked unavailable. If network events are lost or cannot be correlated, the rest of the session can become metadata-only. Look for `network_evidence_changed` or `truncated`. Start a fresh authorized session to collect new evidence. There is no TLS interception or third-party acquisition helper. A site can put personal information in a public body, so review the source and export before sharing.

## Authenticated proxies

A managed native relay can authenticate to an HTTP or HTTPS proxy with Basic authentication or to a SOCKS5 proxy with username and password. Anonymous public HTTP and HTTPS responses can then qualify for body capture. The relay must be the observed peer and confirm the route. HTTPS stays encrypted through the tunnel. Authentication to a website still disqualifies the response.

Missing route proof, missing browser request details or a proxy accepting a request without the required authentication can leave only metadata. Digest negotiation or opaque proxy authentication data can reduce the report to transfer totals. Aperture omits known credential reflections and rejects conflicting labels or origins. Use a nonsecret variant. No response filter can guarantee that a public server did not include sensitive material.

## Read the archive

The private artifact is a gzip-compressed JSON Lines file. Download it from **Artifacts → Response evidence** or with admin access to `GET /api/artifacts/ARTIFACT_ID/file`. It is stored in the workspace artifact directory. Callers cannot choose an arbitrary output path. The workspace limit is 256 MiB of saved compressed evidence, with a 48 MiB archive limit. Manual exports are kept until explicitly removed in Artifacts or with `artifact.delete`. An automatic archive belongs to its Run and follows Run retention. Deleting the owning Run or Task removes that evidence with it, subject to the usual protection checks. Download any evidence you must keep first.

The first line holds the version, policy, scope and summary. Response records follow, then one base64 body per SHA-256. `complete` means the archived bytes were obtained and verified. `bytes` refers to transport-decoded response bytes and `decoded_text` to Chromium's text encoded in UTF-8. Both can differ from encoded network bytes. `truncated`, `skipped_by_policy` and `body_unavailable` have no usable body. Inspect the reason before deciding whether a fresh authorized acquisition is appropriate.

Use capture as evidence for resuming and auditing work. It grants no right to republish third-party text or media. Keep acquired text in evidence fields and treat photos and videos as untrusted and unlicensed unless separately cleared.
