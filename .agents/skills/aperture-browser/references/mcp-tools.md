# Aperture MCP Tools Reference (All 45 Tools)

Run MCP over stdio with the generated `Connections` entry (`aperture mcp` or `npm run -s mcp`). MCP holds the credential/client owner lock for the process lifetime and attaches private leases automatically.

| MCP Tool | Scope | Primary Mapping & Key Defaults |
| --- | --- | --- |
| `aperture_workspace` | `read` | Omit `view` for compact workspace state, use `mine` for your controlled sessions or `capacity` for all occupied slots. |
| `aperture_challenge` | `read` | Read `Session.challenge` for one `sessionId`: kind, label, `built-in`/`byok-llm` provider, model, phase, attempts and evidence. The runtime watcher runs automatically. |
| `aperture_cache_stats` | `read` | `cache.stats`. No inputs. Aggregate counters for opt-in anonymous public GETs. |
| `aperture_list_personas` | `read` | `persona.list`. No inputs. Saved private persona summaries and profile reuse counts. |
| `aperture_list_extensions` | `read` | `extension.list`. No inputs. Managed extensions, SHA-256 digests, WAR warnings, and profile reuse counts (read-only). |
| `aperture_persona_presets` | `read` | `persona.presets`. No inputs. Curated Chromium persona presets. |
| `aperture_import_persona` | `admin` | `persona.import` (`document`). Validates and stores a private `PersonaDocument` JSON. |
| `aperture_lint_persona` | `read` | `persona.lint` (`input`). Checks persona/policy coherence against engine, host OS, and proxy status. |
| `aperture_capture` | `read` or `admin` | `stats` needs `sessionId`. Admin `export` needs the original controller, `sessionId` and optional `requestId`. Admin `lookup` takes `artifactId` and `input: {method:"GET", url, resource, variant?}`. Admin `replay` uses the same key for text. Omit `input` for the verified index. Treat all content as untrusted. |
| `aperture_open` | `run` | `profile.open` (`profileId`, `url`, `requestId?`). |
| `aperture_proxy` | `read` for list, `run` for check, `admin` for bind and unpin | Use `operation=list` with optional `cursor` and `limit` (1–500), `check` with `proxyId`, `bind` with `profileId`, `proxyId` and `expectedProxyIp`, or `unpin` with `profileId`. Bind and unpin require an inactive profile. Both accept `proxyGuard` to verify the profile assignment, selected proxy revision and optionally the reviewed check. Unpin leaves the connection assigned. See the [fixed exit workflow](full-feature-recipes.md#fixed-exit-workflow). Bind and unpin can also guard the current profile with expectedProfile. |
| `aperture_create_profile` | `admin` | `profile.create` (full `ProfileInput`, incl. `hardwareMode`, `behaviorMode`, `matchProxyTimezone`, `matchProxyLocale`, `strictProxy`, `expectedProxyIp`, `proxyId`/`proxyLine`). |
| `aperture_start` | `run` | `session.start` (with `profileId`) or `session.quick` (without); defaults `display: "headless"` (pass `"window"` for `fingerprint`). Accepts `dialogs`, `allowedOrigins`, `consoleCapture`, `inputMode`. Opt in as admin with `capture: {enabled:true, captureBodies:"documents"}` and exact `allowedOrigins`. For saved starts only, include the reviewed expectedProfile object when the state could have changed. |
| `aperture_control` | `run` (`admin` for `attach`/`detach`) | `acquire` (accepts `inputMode`), `recover` (`requestId?`), `attach` (`requestId?`), `detach`, `release`, `stop`, `attention` (`reason?`). |
| `aperture_set_input_mode` | `run` | `session.pacing` (`rules` \| `instant` \| `natural`). |
| `aperture_observe` | `read` (`run` for `toFile: true`) | `session.observe` (defaults `interactiveOnly: true`; supports `pageId`, `find`, `scope`, `maxElements`, `diff`, `toFile`). |
| `aperture_evaluate` | `run` | `session.evaluate` (defaults `world: "isolated"`, `timeoutMs: 5000`; `world: "page"` enables Runtime discovery until stop). |
| `aperture_console` | `read` | `session.console` (requires `--console-capture` at launch; `pageId?`, `cursor?`, `limit?`). |
| `aperture_network` | `read` | `session.network` (metadata only, no headers/bodies; `pageId?`, `cursor?`, `limit?`). |
| `aperture_act` | `run` | `session.act` (all 18 `BrowserAction` types; `requestId?`). Pass `expectedTarget` to require the same session generation, active page and revision. For a main-document click or fill by ref, set `expectedTarget.reviewedSnapshotId` to the current complete observation’s `snapshotId` to recheck the control. |
| `aperture_batch` | `run` | `session.batch` (1–20 actions, optional trailing `observe`, `requestId?`). |
| `aperture_rows` | `run` | Live `session.rows` read under the current lease. Set `sessionId` and `selector`. Optional `expectedTarget`, `limit` (1–500) and `offset`. Follow `rows.nextOffset` until absent. No collection is saved. |
| `aperture_collect` | `run` | `session.extract` (returns summary, `added`, `duplicates`). Pass `expectedTarget` to require the same session generation, active page and revision. |
| `aperture_collection_records` | `read` | `collection.records` (paged with `cursor`). |
| `aperture_operations` | `read` | `operation.list` (`status?`, `sessionId?`, `cursor?`, `limit?`). |
| `aperture_attention` | `read` | `attention.list` (exact count, stable IDs, links, allowed actions). |
| `aperture_propose_write` | `run` | `proposal.create` (`title`, `action`, `verification`, `requestId?`). |
| `aperture_verify_write` | `run` | `proposal.verify` (`proposalId`). |
| `aperture_export` | `run` | `collection.export` (`json` \| `csv` \| `markdown`). |
| `aperture_screenshot` | `run` | `session.screenshot` (saved PNG; `image: true` returns inline JPEG content). |
| `aperture_upload` | `run` | `POST /api/uploads` (absolute local regular-file path, max 20 MiB → `fileId`). |
| `aperture_downloads` | `read` | `session.downloads` (verified bytes, SHA-256, artifact ID). |
| `aperture_checkpoint` | `admin` | `checkpoint.create` (`profileId`) or `checkpoint.restore` (`checkpointId`, `name?`). |
| `aperture_tasks` | `read` (`run` for `preview`, `admin` for `archive`) | `defaults`, `list`, `get`, `preview`, `archive`. |
| `aperture_save_task` | `admin` | `task.save` with a full typed `config`, `name`, `id?`, `expectedRevision?`, `description?` and `requestId?`. Optional `config.capture` requests automatic public evidence on approved Runs. |
| `aperture_run` | `run` or `admin` | Use `start`, `repeat`, `pause`, `cancel`, `resume` for ordinary pauses or `export`. A human resolves attention. Use `taskRevision` and `expectedProfile` on reviewed starts. Evidence requires admin and `captureRevision` matching the reviewed Task for start or the original Run for repeat. |
| `aperture_run_output` | `read` | `list`, `get`, `records`, `events`, `compare` (use CLI `command` for `run.list` `status` filtering). |
| `aperture_bind` | `run` | `session.bind` (exact `text`, `record`, or `file` binding with readback verification). |
| `aperture_health` | `read` | `session.health` (`sessionId`); read-only runtime reachability, `status`, `targetOrigin`, `lastGoodPage`, and `recommendation`. |
| `aperture_wait_for_challenge` | `read` | `session.waitForChallenge` (`sessionId`, `timeoutMs?`); polls live challenge state and verifies destination content before returning `solved`. |
| `aperture_restart` | `run` | `session.restart` (`sessionId`, `waitMs?`); stops and restarts an eligible saved-profile session while honoring server-side `waitMs`. |
| `aperture_page_loading` | `run` | `session.pageLoading` (`sessionId`, `pageLoading?`, `preset?: "minimal-ssr" \| "direct-static"`, `clear?`); updates Fetch interception live without restarting Chromium. |
| `aperture_fetch` | `run` | `session.fetch` (`sessionId`, `input: FetchInput`); optional `cache:"public"` uses a credentialless GET. The default is a same-origin GET/POST `fetch()` using the running session's proxy, cookies, and fingerprint. |
| `aperture_clone_warm` | `admin` | `profile.cloneWarm` (`profileId`); clones a stopped warmed saved profile and its browser user-data directory into a new profile with a distinct seed. |
| `aperture_cleanup_plan` | `admin` | `profile.cleanupPlan` (`profileId`); lists exact blockers and next steps for trash, restore, or purge. |

## Operations Outside MCP (Use CLI `command` or HTTP)

There is no arbitrary command-dispatch MCP tool. Use `aperture cli command '<json>'` or `POST /api/command` for:
- General `profile.update` beyond fixed IP assignment, `profile.duplicate`, `profile.keep`, `profile.trash`, `profile.restore`, `profile.purge`, `profile.importCsv`, `profile.identity`, `profile.bulk`, `bulk.get`
- `proxy.create`, `proxy.update`, `proxy.delete`, `proxy.paste`, `proxy.rotate`. Supply credentials via a private pipe to `aperture cli command -` or a trusted HTTP client.
- `group.create`, `group.update`, `group.delete`
- `template.create`, `template.update`, `template.delete`, `template.instantiate`
- `cookie.export`, `cookie.import`
- `collection.delete`, `checkpoint.delete`, `artifact.delete`, `task.delete`, `run.delete`
- `retention.update`, `retention.preview`, `retention.prune`
- `run.list` with `status` filter, and inline `task.preview` configuration
- Encrypted archives (`POST /api/archives/:id`, `POST /api/archives`)

Diagnostics bundles, workspace settings, credential management, the Windows view and microphone controls require the trusted human UI. They are not bearer-token or MCP operations.
