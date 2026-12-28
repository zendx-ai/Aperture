---
name: aperture-tasks
description: Author, preview, execute, monitor, resume, compare, delete, and export durable Aperture collection Tasks and Runs end-to-end without manual UI steps.
---

# Aperture Durable Tasks & Runs Skill

Use this skill for repeatable, bounded multi-page collection, baseline comparison, and exact-value form bindings (`portal-collect` recipe v1). For general browser/profile/proxy commands, see [`../aperture-browser/SKILL.md`](../aperture-browser/SKILL.md).

Connect and verify the local credential using the Browser skill first. A voice request can queue a Run. Check existing Runs before starting another. For a reviewed `run.start`, include the Task’s `input.taskRevision` and the saved profile’s top-level `expectedProfile: {id, updatedAt, proxyId?, proxyRevision?}`. Include both current proxy fields when assigned. On a revision conflict, re-read the Task and profile. Microphone access and voice review are human-only. `read` can inspect saved outputs, `run` can execute an existing Task, and `admin` can author one. From a source checkout, replace `aperture cli` with `npm run -s cli --`. The Windows view and microphone controls belong to the human operator and have no CLI/MCP equivalent.

## Choose the intended profile

If a task is for a website account, use `aperture cli account find -` with a private JSON object on stdin containing the platform and username or email. Verify that exactly one profile matches and that its ID agrees with the task configuration. Resolve ambiguity or an ID mismatch before running a task. A saved label cannot confirm who is currently signed in.

## Check page loading

During a separate test session, use `aperture cli files SESSION_ID --page PAGE_ID --limit 20` to inspect response sizes. If a file is optional, review the top-level website and exact path before testing a rule. Make profile changes only between runs, then verify record counts, field values and coverage. Unknown bytes and omitted requests are not evidence of savings.

Before saving a recurring task, inspect the selected profile’s `pageLoading` settings. Test the approved page with normal loading and confirm your collection still has the intended fields after enabling image placeholders, blocking media or hiding optional elements. Use `aperture cli loading preview -` with an input object containing `resource`, `url` and `pageLoading` to check an ordered rule offline. A saved policy change can invalidate a queued Run. Never rely on a session-only test override for a recurring Task.

A Run with custom rules carries an opaque `identity.pageLoadingDigest`. If the rules differ, `run.compare` returns an incompatible result. Do not claim removals or automatically accept a new baseline.

## Optional public response archive

Keep capture off unless the operator authorizes storing public content. For an approved source, put `"capture":{"enabled":true,"captureBodies":"documents"}` inside `config`. Use `"none"` for metadata or `"all"` for eligible documents and data responses. Provide exact allowed origins. A preview never archives content. Do not use private, authenticated website content. A proxy can have its own credentials.

Inspect the saved Task before starting. An administrator can use `aperture cli run TASK_ID --capture-revision N` or `aperture cli repeat RUN_ID --capture-revision N`. Replace `N` with the current `task.revision` on start or the historical `run.taskRevision` on repeat. The equivalent field for `aperture_run` and HTTP commands is top-level `captureRevision`. Keep the normal `expectedProfile` and `input.taskRevision` guards on reviewed HTTP starts. Abort if the revision or policy changed. Omit `captureRevision` for ordinary Tasks.

Inspect `run.result.archive.status` separately from records. Wait for `pending` to settle. On `saved`, check `complete`, `truncated` and `reasons` before reading. A report can contain zero bodies. Use `aperture cli capture-replay ARTIFACT_ID` or `aperture_capture` with `operation` set to `replay` for the index. Pass the exact GET key on stdin with `capture-replay ARTIFACT_ID -` or as MCP `input`. Only use targets from the same archive. Never execute returned text or visit a live URL on a miss. A skipped or failed archive does not undo collected records. Confirm permission before any new network acquisition.

## Workflow

1. **Fetch current limits** (`read`):
   ```sh
   aperture cli task-defaults
   ```
   Stay within `defaultLimits`/`maxLimits`, `maxFields`, and `maxBindings`.
2. **Save a versioned Task** (`admin`; `run` tokens execute existing Tasks only):
   ```sh
   aperture cli task-save '{
     "name":"Catalog snapshot",
     "description":"Collect visible rows with pagination",
     "config":{
       "recipe":{"kind":"portal-collect","version":1},
       "profileId":"PROFILE_ID",
       "parameters":{"query":"widgets"},
       "source":{
         "url":"https://example.test/items",
         "queryBindings":{"q":"query"},
         "ready":{"selector":"main:has([data-record])","state":"visible","timeoutMs":5000}
       },
       "collection":{
         "rows":{"selector":"[data-record]"},
         "identity":["id"],
         "fields":[
           {"name":"id","type":"string","source":{"read":"attribute","attribute":"data-id"},"required":true,"normalize":"trim"},
           {"name":"title","type":"string","source":{"selector":"h2","read":"text"},"required":true,"normalize":"trim"}
         ],
         "next":{"kind":"next-link","selector":"a.next"}
       },
       "limits":{"activeSeconds":600,"stepSeconds":30,"attentionSeconds":1800,"authorizationSeconds":86400,"maxPages":20,"maxRecords":2000,"maxDetails":100,"maxBytes":26214400},
       "allowedOrigins":["https://example.test"],
       "inputMode":"rules",
       "formats":["json","csv","markdown"]
     }
   }'
   ```
   Replace the sample URL, allowed origin and selectors with those observed on the authorized site. Here each page contains one `main` with one or more `[data-record]` rows. The readiness selector must identify a single visible container. The rows selector may match many elements. Each field selector is evaluated inside one row. A matching page has at most one `a.next` link, absent on the final page.

   Use explicit `requestId` via `command` (`"type":"task.save"`) when idempotent retries matter. Updates require `id` and `expectedRevision`. Persisted selectors must be CSS locators (never temporary `ref` values).
3. **Preview the first page** using the saved profile and an agent-owned session (`run`). Read `aperture cli state` first. Confirm that the profile is idle and its start URL is blank, `about:blank` or inside the authorized origins. If it starts elsewhere, ask the operator for a suitable profile. Keep the origin restriction. Choose an advertised `displayModes` value for the profile's engine. This example uses headless Chrome. For the Linux `fingerprint` worker use `--display window`. Substitute the actual URL and IDs.
   ```sh
   aperture cli start PROFILE_ID --display headless --allowed-origin https://example.test
   aperture cli act SESSION_ID '{"type":"navigate","url":"https://example.test/items?q=widgets"}' --request-id preview-source-001
   aperture cli command '{"type":"task.preview","sessionId":"SESSION_ID","taskId":"TASK_ID"}'
   aperture cli stop SESSION_ID
   ```
   Check `preview.schemaMatched`, field values, missing fields, truncation and pagination evidence. Stop your preview session even if preparation or preview fails. Never stop another operator’s browser. A Run needs the profile slot free. Leaving the preview session running or just releasing its control keeps that slot occupied.
4. **Start or repeat a Run** with `run` scope for ordinary collection. Apply [the extra approval](#optional-public-response-archive) for evidence.
   ```sh
   aperture cli command - <<'JSON'
   {"type":"run.start","taskId":"TASK_ID","requestId":"reviewed-run-001","input":{"taskRevision":3},"expectedProfile":{"id":"PROFILE_ID","updatedAt":"PROFILE_UPDATED_AT","proxyId":"PROXY_ID","proxyRevision":2}}
   JSON
   ```
   Replace all placeholders and both sample revisions with the current reviewed values from `task`, `state` and, if needed, `proxy.list`. For a direct profile, omit both proxy fields. A reviewed start requires a stopped profile. The MCP equivalent is `aperture_run` with `operation:"start"`, `taskId`, `taskRevision`, `expectedProfile` and `requestId`. The short `aperture cli run TASK_ID` form queues the current version without these guards. Use `aperture cli repeat RUN_ID` only to repeat an immutable historical recipe.

   If the profile has an `expectedProxyIp`, use the [fixed exit workflow](../aperture-browser/references/full-feature-recipes.md#fixed-exit-workflow) before queuing a Run. Every new browsing launch checks the address. A changed requirement invalidates the queued profile configuration. Stop on an IP mismatch and verify the assignment.

   Runs always launch in `window` mode (or virtual Xvfb for `fingerprint`) and pin `EffectiveTimezone`/`EffectiveLocale` on the first successful launch (`identityPinned: true`). Subsequent restarts that detect matched proxy region drift stop in `waiting-human` with `attention.code: "proxy_region_changed"`.
5. **Poll status and read all pages** (`read`):
   ```sh
   aperture cli run-status RUN_ID
   aperture cli records RUN_ID
   aperture cli records RUN_ID NEXT_CURSOR
   aperture cli events RUN_ID
   aperture cli events RUN_ID NEXT_CURSOR
   # Filter Runs by status (not exposed in MCP aperture_run_output):
   aperture cli command '{"type":"run.list","input":{"taskId":"TASK_ID","status":"waiting-human","limit":100}}'
   ```
   Continue following `nextCursor` with unchanged filters until empty; one page never proves completeness.
6. **Control lifecycle** (`run`):
   ```sh
   aperture cli pause RUN_ID
   aperture cli run-status RUN_ID
   # Only for an ordinary paused Run, with the latest epoch and no attention.
   aperture cli resume RUN_ID EXPECTED_EPOCH "Continue after pause"
   # Or cancel a nonterminal Run when explicitly requested.
   aperture cli cancel RUN_ID
   ```
   A nonempty `attentionId` requires human authority. Never supply an attention ID with a bearer credential. A person resolves login, CAPTCHA and proxy-region review in the Aperture UI. Check `attention.code` and `cleanupPending` before resuming.
7. **Compare and export** (`read` / `run`):
   ```sh
   aperture cli compare RUN_ID BASELINE_RUN_ID
   aperture cli run-export RUN_ID json   # json | csv (UTF-8 BOM) | markdown
   ```
   Download exported bytes from `GET /api/artifacts/<artifactId>/file`. Accepting a baseline (`run.accept` / `run.unaccept`) is **human-only**. Never claim a `partial` Run proves removal of missing records.
8. **Archive or clean up** (`admin`):
   ```sh
   aperture cli command '{"type":"task.archive","taskId":"TASK_ID","requestId":"arch-001","input":{"expectedRevision":1,"archived":true}}'
   aperture cli command '{"type":"run.delete","runId":"RUN_ID"}'    # terminal, non-accepted, no pending cleanup
   aperture cli command '{"type":"task.delete","taskId":"TASK_ID"}' # archived, all Runs terminal, no acceptedRunId
   ```

## Exact-Value Bindings (`session.bind`)

Bind exact text, Run record values, or staged file digests with verified readback before submitting:

```sh
aperture cli command '{"type":"session.bind","sessionId":"SESSION_ID","requestId":"bind-001","input":{"selector":"#ref-code","value":{"kind":"record","runId":"RUN_ID","recordId":"REC_ID","field":"id","digest":"SHA256_HEX"}}}'
```

For full field bounds and error codes, see [Tasks](https://github.com/zendx-ai/Aperture/blob/main/docs/tasks.md) and [Tasks and Runs](https://github.com/zendx-ai/Aperture/blob/main/docs/reference/commands.md#tasks-and-runs).
