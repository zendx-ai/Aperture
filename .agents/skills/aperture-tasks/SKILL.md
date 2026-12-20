---
name: aperture-tasks
description: Author, preview, execute, monitor, resume, compare, delete, and export durable Aperture collection Tasks and Runs end-to-end without manual UI steps.
---

# Aperture Durable Tasks & Runs Skill

Use this skill for repeatable, bounded multi-page collection, baseline comparison, and exact-value form bindings (`portal-collect` recipe v1). For general browser/profile/proxy commands, see [`../aperture-browser/SKILL.md`](../aperture-browser/SKILL.md).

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
         "ready":{"selector":"[data-record]","state":"visible","timeoutMs":5000}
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
   Use explicit `requestId` via `command` (`"type":"task.save"`) when idempotent retries matter. Updates require `id` and `expectedRevision`. Persisted selectors must be CSS locators (never temporary `ref` values).
3. **Preview on a controlled session** before starting unattended work (`run`):
   ```sh
   aperture cli command '{"type":"task.preview","sessionId":"SESSION_ID","taskId":"TASK_ID"}'
   ```
4. **Start or repeat a Run** (`run`):
   ```sh
   aperture cli run TASK_ID
   # Repeat historical snapshot even if the Task was edited/archived:
   aperture cli repeat RUN_ID
   ```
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
   aperture cli cancel RUN_ID
   aperture cli resume RUN_ID EXPECTED_EPOCH "Retry note" ATTENTION_ID
   ```
   Human-only attention (login, CAPTCHA, `proxy_region_changed` review) must be resolved by the operator in the Aperture UI. Check `attention.code` and `cleanupPending` before resuming.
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

For full field bounds and error codes, see [`../../../docs/tasks.md`](../../../docs/tasks.md) and [`../../../docs/reference/commands.md#tasks-and-runs`](../../../docs/reference/commands.md#tasks-and-runs).
