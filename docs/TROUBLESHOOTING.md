# Troubleshooting Aperture

Start with the visible error code and the affected profile/session ID. Read [Activity](API.md#session-flow) for an operation's stored outcome before retrying a write. The [command reference](reference/commands.md) describes accepted fields; [control and recovery](diagrams/control-and-recovery.md) explains the state transitions. Browser-layer codes below are shown in uppercase; some commands normalize them to lowercase, for example `STALE_OBSERVATION` becomes `stale_observation`.

## Find the correct local workspace

Repository `serve`, CLI and MCP commands default to `.data/` under their working directory. The packaged macOS app defaults to `~/Library/Application Support/aperture-browser/workspace`. The Windows desktop uses `%LOCALAPPDATA%\Aperture\workspace`. `APERTURE_DATA_DIR` overrides these defaults. Connections provides matching `APERTURE_DATA_DIR`, `APERTURE_URL` and executable arguments; use those values together. Starting a client against another directory can look like missing data even when the original workspace is intact.

Private files include `workspace.sqlite`, `workspace.key`, `agent-token`, `profiles/`, `clients/`, `uploads/`, `artifacts/` and `checkpoints/`. The practice site has separate `practice.sqlite` data. Installed Chrome for Testing lives under `engines/chrome/`. Keep these beneath the private data directory. Stop the controller before backing up that entire directory, including its key and database sidecars. Public state omits managed proxy credentials and lease tokens; screenshots, recordings, website prose and arbitrary research text can still contain sensitive information.

Path sources: [service CLI](../cmd/aperture/main.go), [Mac data directory](../desktop/host.go), [Windows data directory](../desktop/windows/Program.cs), [agent client](../internal/agent/client.go), [Workspace storage](../internal/workspace/workspace.go).

## Windows desktop startup

Extract the entire **Windows x64 desktop** ZIP before opening **Aperture.exe**. A terminal window by itself usually means you downloaded the CLI archive. Check that the `runtime` folder, `WebView2Loader.dll` and WebView2 assemblies are beside the GUI executable. Install or repair the [WebView2 Evergreen Runtime](https://developer.microsoft.com/microsoft-edge/webview2/) if startup reports it missing. Browser sessions also need a separate Google Chrome installation.

If the workspace is rejected, use a private directory on a local NTFS volume. Avoid network shares, junctions and shared folders. Keep the existing workspace intact. Close the desktop before starting a standalone service on the same port or pointing a second process at the same workspace.

## Diagnose an agent connection

If two MCP instances use the same credential and `APERTURE_CLIENT`, only one owns its grants. The other can read state, but leased tools return `client_owner_busy` and retry ownership on the next leased command. A CLI holder is allowed up to five seconds to finish; its conflict message identifies the CLI. Stop the owning instance or configure a distinct `APERTURE_CLIENT` for the independent controller. CLI calls cannot borrow a live MCP instance's grants. Do not delete `.owner` or `.lock` files to bypass ownership; the OS releases the lock when its process exits.

Keep the same credential and client name when restarting the owning MCP. It automatically recovers eligible running sessions with persisted grants. Use `aperture cli recover SESSION_ID --request-id ID` to recover explicitly or replay a lost recovery reply. MCP stays running while the workspace is down or the credential is rejected; reconnect or rotate the credential in Connections, then restart that client after changing its token source. One ineligible saved session does not block the others; `recoveryNotices` explain startup failures. Attention, external attachment, cleanup and Run ownership require their human recovery path first. **Return to agent** in the Browser banner returns an interrupted agent session without granting a lease; the agent's next recover receives the optional note. Recovery after `stale_lease` never retries the failed action. Inspect its original request and operation IDs, then observe before preparing a new action. A service restart closes its browsers, so a crashed session requires a new start.

Run `aperture doctor` with the environment copied from Connections. Use `--project /absolute/folder` when checking a project other than the current directory. Doctor never launches a browser, executes another client's configured command, or writes grant/client/configuration files.

For example, a stopped local service produces:

```text
FAIL endpoint: local service is unreachable or unhealthy; Fix: open Aperture and match APERTURE_URL to the endpoint in Connections
SKIP version: endpoint check failed
SKIP credential: endpoint, version or token check failed
SKIP mcp: credential check failed
```

Each check reports `PASS`, `FAIL` or `SKIP`. Apply the `Fix:` on every failure, then retry. Any failure exits nonzero. Missing optional configs, valid files without an `aperture` entry and files over 1 MiB skip. Malformed files and invalid entries fail; no entry across all inspected locations also fails. Static configuration checks continue after an endpoint or credential failure, with their network checks skipped. Outside credential files and different configured endpoints are checked locally only. Health and credential checks have three-second deadlines; the diagnostic handshake has ten seconds.

For a token-source failure, restore or explicitly rotate the client in Agent access. `APERTURE_TOKEN` overrides `APERTURE_TOKEN_FILE`; an explicit invalid token file never falls back to the default admin credential. Private directories must be real directories with mode 0700; token and grant files must be regular files with mode 0600. Do not remove lock files to recover control. See [client setup](agents-setup.md) for formats and standard locations.

## Startup, engines and connection

| Symptom or error | Cause | Action |
| --- | --- | --- |
| `workspace_in_use` | Another controller owns the same private database. | Use the already running app, close that controller, or launch an isolated workspace with a different `APERTURE_DATA_DIR`. The lock is held by the process; deleting the lock file is not a recovery procedure. |
| `bind: address already in use` | Another process owns the selected local port. | Use its Connections information if it is the intended app. For a second isolated instance, set a separate data directory and `APERTURE_PORT`; connect clients with the matching `APERTURE_URL`. |
| `AUTH_REQUIRED` or “open Aperture first” | The service is not running, the client points at the wrong directory, or its token differs. | Run `aperture doctor` with the configured environment. Reconnect that client in Connections; clear stale `APERTURE_TOKEN` overrides. Keep tokens out of logs and shared shell transcripts. |
| UI loses authentication after restart | The trusted UI cookie and launch secret belong to the old service process. | Reopen the desktop app, or open the new **Open Aperture** address the restarted service prints; reloading the old address cannot authenticate. Agent tokens and UI cookies serve different roles. |
| `HOST_FORBIDDEN` or `ORIGIN_FORBIDDEN` | Request uses a nonlocal host or an unrelated browser origin. | Use the loopback address provided by the app and its trusted interface. An external website must not be used as the workspace control surface. |
| CLI/MCP rejects the URL | Adapter endpoint is not a permitted loopback URL. | Use `http://127.0.0.1:<port>` (or local `localhost`/`::1`) with no credentials, path beyond `/`, query or fragment. |
| Native `ENGINE_UNAVAILABLE` | The browser selected for a new profile is unavailable. | Install regular Google Chrome, or explicitly set `APERTURE_CHROMIUM_PATH` to a compatible executable, then refresh Engines. `setup-browser` installs Chrome for Testing; use Settings → Browser compatibility recovery on a stopped, checkpointed saved profile to choose its testing policy explicitly. |
| `persona-chromium` `ENGINE_UNAVAILABLE` | Its verified local build is absent, altered, unsupported on this platform or no longer matches the profile's saved build pin. | Follow the [engine guide](../engine/README.md) and run the generated `setup-persona-chromium` command with its build export. Use the same private data directory as the service. An existing profile needs its originally pinned build; installing a different build does not migrate it. |
| `persona-chromium` starts slowly or times out while macOS shows a password prompt | The engine is waiting for access to the **Chromium Safe Storage** keychain entry that encrypts its cookies. | Enter your password and choose **Always Allow**. **Allow** covers one request only. A rebuilt engine asks again. |
| A profile names `native-fingerprint` | Aperture no longer ships that engine. | Create a `persona-chromium` profile and move the old one to Trash. Its files stay until you delete it permanently. See [ADR 0022](adr/0022-retire-native-fingerprint.md). |
| `display_unavailable`, `sandbox_unavailable` or `browser_libraries_missing` | A Linux host lacks a display, blocks Chrome's sandbox or misses system libraries. | Follow the [server guide](server.md#fix-a-problem). |
| Fingerprint engine says “Checking…” | Docker discovery runs asynchronously and caches availability. | Refresh after discovery completes. Native sessions can start while optional worker discovery runs. |
| Fingerprint `ENGINE_UNAVAILABLE` | Docker is unavailable, or the pinned worker image/labels are absent or outdated. | Start Docker Desktop, then run `npm run setup:fingerprint` from the repository or the setup command shown under Settings → Browser engines. A current Linux worker is required even on macOS. |
| Fingerprint `ENGINE_LAUNCH_FAILED` | Docker cannot launch the worker, lacks resources, or the private profile/upload path contains a comma. | Read the engine reason, check Docker resources and image setup, and use a private workspace path without commas. Retry only after failed-session cleanup completes. |
| `proxy_changed` | A profile assignment, saved endpoint or reviewed check changed while editing. | Reopen the profile or choose **Review updated connection**. Confirm the destination before entering new credentials. An agent must re-read the assignment and review it before submitting another edit. |
| `proxy_ip_mismatch` | The latest exit address differs from the profile requirement, even if the country matches. | Check the assignment with the provider. Use the [fixed IP guide](proxy-pools.md) to review the stopped profile. Never replace an expected IP just to pass the check. |
| `proxy_ip_check_failed` / `proxy_check_changed` | The check failed, the response was ambiguous or the connection changed during verification. | Check the saved endpoint, credential status, echo configuration and revision. Perform a fresh check after correcting the cause. |
| `proxy_error` / `invalid_proxy` / `proxy_unsupported` | Unsupported scheme, unreachable server, wrong credentials, or relay failure. | Stop the profile, correct its HTTP, HTTPS, or SOCKS5 proxy configuration in the app, and retry. Do not interpret a failed proxy launch as permission to switch to direct traffic. |
| UI assets missing / blank app | The built frontend is absent or the asset path is wrong. | From the repository run `npm run build`; the desktop host needs `dist/index.html`. For an installed app, rebuild/repackage it with assets. `APERTURE_ASSET_DIR` is an explicit override, not a browser-engine path. |
| `invalid_workspace_key` or checkpoint proxy decryption fails | The original private key is missing, damaged or replaced. | Preserve the directory and restore the matching original `workspace.key` from a stopped-workspace backup. A new key cannot decrypt old proxy configuration or proposal payloads. |

`APERTURE_CHROMIUM_PATH` selects native browser discovery, `APERTURE_FFMPEG_PATH` selects an optional recording encoder, and `APERTURE_DOCKER_DIR` selects fingerprint build files. These are different inputs. Native Chromium identifies the host; fingerprint mode identifies its real Linux worker and declared capabilities. For tested environments and open release limits, use [Validation](VALIDATION.md).

`APERTURE_CHROMIUM_PATH` does not replace the verified executable for `persona-chromium`. That engine installs under `engines/persona-chromium/` inside the service's private data directory. Keep the matching build export when backing up a profile's `.aperture-persona-build` pin. The engine does not fall back to ordinary Chrome when verification fails.

If the saved pin itself is invalid, restore a verified checkpoint into a new profile or create a fresh profile. Reinstalling the default engine does not repair that profile's identity record. If a build's files are damaged, stop sessions using it, preserve the damaged build directory outside `engines/persona-chromium/builds/`, and reinstall its original verified export. The installer preserves an existing damaged directory for inspection instead of overwriting it.

## Control, target selection and cleanup

| Symptom or error | Cause | Action |
| --- | --- | --- |
| `profile_busy` / `PROFILE_BUSY` | A session or incomplete cleanup reserves the profile. | Find it in Sessions and retry Stop. Wait for confirmed cleanup before editing, duplicating, deleting, checkpointing or reopening that profile. |
| `settings_unavailable` | Aperture could not verify saved settings or the saved session limit is invalid. | Check workspace storage and permissions. If **Review session limit** appears, use it to reach **Settings → Local capacity** and save a valid limit. Existing sessions stay accessible. Unrelated settings and retention edits leave the original record intact. An explicit 0 means unlimited; recovery of a missing or legacy-default limit preserves other preferences. |
| `capacity: null` in the CLI or full MCP view | The service returned incomplete or contradictory capacity data. | Treat availability as unknown. A missing report does not mean the limit is zero. See [capacity and session ownership](agents-setup.md#separate-windows-or-a-shared-session). |
| `capacity_exceeded` | Starting, running and cleanup-pending sessions fill the configured fleet limit. | Stop an unneeded session or complete its cleanup. A person can set the limit to 0 for unlimited or to any positive whole number in Settings. |
| `control_busy` on acquire | Another controller owns the session, or it awaits attention. | Retain the original grant when you already own it. Otherwise have the person resume/take control as needed, then release; acquire a fresh grant under your client name. |
| `invalid_owner` | `session.acquire.owner` differs from the authenticated client. | Match raw HTTP `owner` to `X-Aperture-Client`. CLI/MCP set the owner automatically. |
| `lease_required` | An agent is sending controlled input without its grant. | Start a session as that agent or acquire a released session. Reuse its returned grant; CLI/MCP attach it automatically. |
| `frame_out_of_scope` | The locator or observation scope names an excluded frame. | Inspect an allowed frame or start a new session with the intended allowed origins. Control is preserved. |
| `unavailable` | Credential usage could not be persisted. | Restore workspace storage and retry; HTTP 503 does not revoke the credential. |
| `stale_lease` | Takeover, release, attention, stop or restart invalidated the grant. | Inspect current control. The same credential and client can recover an eligible running agent session; CLI and MCP attempt this without retrying the action. For attention, use the human recovery path. Other ownership requires release before acquisition. |
| Input pacing differs from the profile setting | The current control grant overrides it, or a more specific website rule matches. | Inspect the Session's `inputMode` and `pacing.source`. Choose `rules` to restore website/profile policy, or choose Fast/Natural for the current grant. A person edits persistent website rules in Settings. |
| Pacing override disappears after handoff | Overrides belong to the control grant and reset when control changes. | After acquiring the new grant, select `inputMode` again if the task needs it. CLI uses the `command` form; MCP uses `aperture_set_input_mode`. |
| Pacing change waits or returns `stale_lease` | It waits for an active action and rechecks the grant before applying. | Let the action finish, or take over when needed. After takeover, inspect state and choose pacing under the new controller. |
| `validation_error` while saving website rules | A rule has an unsupported mode/hostname, duplicates a normalized host, or enables subdomains for an IP/localhost. | Use one hostname rule per site, Fast or Natural mode, and exact matching for local addresses. See [SettingsInput](reference/commands.md#settingsinput) for bounds. |
| `human_required` | An agent attempted takeover, resume, recording, approval/rejection, settings changes or a protected write-policy change. | Perform the decision in the trusted app. `aperture_control` exposes resume, but the current Workspace still requires a human. |
| `STALE_OBSERVATION` | The document changed, reference expired, target was replaced, or input focus moved during typing. | Observe again, inspect the actual draft and use its current reference/revision. If input began, check what was applied before continuing. |
| `TARGET_NOT_FOUND` | The selector does not match the active page. | Inspect session pages, use `switchPage` if needed, then observe and choose a matching target. Observing a `pageId` alone does not switch the action target. |
| `PAGE_CLOSED` | The selected tab is gone or all pages closed. | Select another returned page ID or create `newPage`. Obtain new references before input. |
| `SESSION_CLOSED` / `session_not_running` | The browser stopped or was lost. | Inspect the session's cleanup state; complete Stop if needed, then start the saved profile again. Use the new session ID and grant. |
| `browser_stop_failed` / `CLEANUP_UNCONFIRMED` | Browser termination or private state cleanup is unconfirmed. | Retry Stop. An agent may use its original cleanup grant if retained; otherwise a human stops it. Preserve ownership records until cleanup succeeds. |
| Controller shutdown returns `CLEANUP_UNCONFIRMED` | An owner record, incomplete launch intent, live owned-profile process or failed process inspection prevents confirmed cleanup. | Preserve the private workspace and its `runtime-owners/` records. Restart the controller and retry Stop for the affected session. `aperture serve` exits nonzero when cleanup fails; a supervisor must retain that workspace. |
| `action_interrupted` / `ACTION_CANCELLED` | Control changed or the caller canceled while work was running. | Inspect the page and operation receipt. Continue from observed state; do not assume the action applied nothing. |
| `BROWSER_INSPECTION_FAILED` | Inspection timed out while the browser may still exist. | Retry read-only inspection. Keep the session reserved until Stop confirms cleanup. |
| Agent session closes while idle | Idle expiry applies to agent-controlled sessions. | Start the saved profile again. If the workflow needs longer waits, a person can adjust `idleTimeoutMinutes`; zero disables expiry. Human/attention sessions are preserved. |

## Writes and recovery

| Symptom or error | Cause | Action |
| --- | --- | --- |
| Proposal remains pending after “approve” attempt | The caller lacks human control of the original session. | Take control in the app, inspect the proposed draft and approve. A stopped/restarted session cannot be substituted for approval of the old pending draft. Reject it and prepare a fresh intent after inspection. |
| Failed proposal: “The proposal page or document changed” | Page, document or address changed after preparation. | Inspect the current destination and prepare a new proposal with current action/verification. The failed proposal is not replayed. |
| Failed proposal: “Draft inputs changed after preparation” | Editable content changed after preparation. | Review the current content and prepare a new proposal. Approval is bound to the captured draft. |
| Failed proposal: “The requested confirmation was already present” | The chosen receipt condition already matched before dispatch. | Choose a condition that identifies the new outcome, then prepare a fresh proposal. A generic old “Published” message cannot prove another publication. |
| `request_conflict` | The same request ID was reused for different content. | Inspect the original operation. Reuse its ID only for an identical retry; allocate a new ID only for a deliberate new intent. |
| Client timeout, `receipt_failed`, or uncertain proposal | Input may have run, but confirmation or durable receipt completion is missing. | Inspect Activity and the website. For an uncertain proposal, use `proposal.verify`; it checks the original condition without submitting. Retain the failed call's request ID. |
| `proposal_not_uncertain` | Verification was requested for a pending, failed or rejected proposal. | Handle the actual state: review pending, inspect/fix failed, or leave rejected. Confirmed proposals return unchanged. |
| `proposal_not_pending` | Rejection raced with execution or the proposal already finished. | Inspect its current status. Rejection cannot undo a dispatched action. |
| `proposal.verify` still reports uncertain | The current page does not satisfy the recorded condition. | Inspect/select the receipt page in the original profile's live session. In the practice site, use **Check status** to reveal a saved receipt, then Verify again. Absence of confirmation is not proof that no write occurred. |
| Restart shows crashed sessions or uncertain operations | Recovery revoked grants and preserved incomplete evidence. | Finish cleanup, reopen the saved profile, inspect the page and reconcile uncertain proposals. Recovery never automatically replays writes. |

## Collection, capture and checkpoint results

| Symptom or error | Cause | Action |
| --- | --- | --- |
| Collection has fewer rows than a website total | The collector only reads visible matching elements, capped by `limit`. | Inspect selector, pagination and the recorded boundary. Continue deliberate captures if appropriate; keep the collection labelled partial. |
| `collection_profile_mismatch` | Append uses another profile's collection. | Use that collection's profile or create a separate collection. |
| Expected count disappeared | Saved records now span mixed or unknown query contexts. | Read `terminationReason` and per-record queries. Use separate collections when a count applies to one query. |
| `INVALID_FILE` / `INVALID_UPLOAD` | File was not uploaded to this workspace, is unavailable, or exceeds the limit. | Upload a regular file up to 20 MiB through `POST /api/uploads`, then use its returned UUID. A local path is not a `fileId`. |
| Recording unavailable or `RECORDING_ERROR` | FFmpeg is missing/nonexecutable, capture failed, or encoding could not finish. | Install/select a working encoder through `PATH` or `APERTURE_FFMPEG_PATH`, refresh engine capabilities, and start capture under human control. Check Artifacts and Activity for a finalized result; do not assume a partial file is a valid recording. |
| `checkpoint_failed` | Browser files could not be copied and verified, or include unsupported file types. | Confirm the profile is stopped, complete cleanup and inspect file permissions/storage capacity. Existing profile files remain the source of truth. |
| `checkpoint_corrupt` | Manifest/file hashes, paths, profile metadata or proxy decryption failed validation. | Preserve the checkpoint and original profile; restore a known-good checkpoint with its matching workspace key. Restore always creates a new profile. |
| Restored profile still needs website login | Authentication may depend on OS keychain, hardware or website policy outside the checkpoint. | Read the checkpoint's coverage/exclusions and complete login manually. File integrity does not promise portable website acceptance. |

Source-backed regressions live in [Workspace tests](../internal/workspace/workspace_test.go), [review regressions](../internal/workspace/review_test.go), [HTTP tests](../internal/api/server_test.go) and [real browser tests](../internal/browser/runtime_test.go). When reporting a problem, include the error code, command type, public session/engine state, environment and dated steps to reproduce. Share synthetic reproductions and redacted diagnostics; keep private keys, tokens, browser profiles and raw captures private.


## Agent credentials and release candidates

| Symptom or error | Cause | Action |
| --- | --- | --- |
| `SCOPE_REQUIRED` | The named agent token lacks the required command scope. | Use an appropriately scoped connection; a run token cannot edit saved Task definitions or profile policy. Human-only operations remain in the local app. |
| “Open Aperture from the desktop app or the address printed by aperture serve” | The window was opened without the launch URL's `#bootstrap=` secret, or the service restarted with a new one. | Open the desktop app, or the **Open Aperture** address printed by the service you are running. A bare service address never grants local operator authority. |
| `AUTH_REQUIRED` after rotation or revocation | The old credential has been persistently rejected. | Replace the configured token from Connections. Reacquire control; the previous lease was fenced. |
| `TOKEN_REVOKED` when copying the default token | The default local credential was revoked and its private file removed. | Replace that token in Connections to restore local CLI/MCP access. Restart does not recreate a revoked credential. |
| Access change reports work still draining | Revocation succeeded but some interrupted work has not finished cleanup. | Treat the old token as unusable, inspect attention/cleanup state and retry the same revoke/replace after cleanup. Already dispatched website effects remain possible. |
| Private token permissions or regular-file error | Data/credential files are exposed or use an unexpected file type. | Restore the intended owned directory with mode `0700` and regular token/registry files with mode `0600`. Do not follow a symlink to a shared credential file. |
| Native export was cancelled | No destination was chosen in the system save panel. | Export again and choose a writable destination. Download-requested does not mean a file was saved. |
| Source changed during candidate build | A file changed between staging and the provenance check. | Wait for edits to finish, then rebuild. The previous recognized candidate is preserved until staging succeeds. |
| Release gate reports `BLOCKED(external)` | Signing/notarization authority or exact clean-machine evidence is missing. | Complete the specific external prerequisite in the [release guide](RELEASE.md); never treat an unsigned local smoke as production approval. |
| Vulnerability scan returns zero but the gate fails | JSON-mode vulnerability findings are independent of its process exit status. | Read the listed advisories, update the affected dependency/toolchain, rebuild, and rerun the exact candidate audit. |

## Restore a migration backup

Before each schema migration to version N, Aperture saves `workspace.sqlite.pre-v<N>` beside the existing database. Schema v3 removes legacy profile modes; v4 moves operation history into its own table. Each backup is a WAL-consistent SQLite online backup, verified with `PRAGMA quick_check`, with mode `0600`. Every migration attempt publishes a new backup with the next free numbered suffix, preserving earlier backups. Opening a newer schema with an older application is unsupported.

1. Stop the app and service. Confirm browser cleanup before changing workspace files.
2. Preserve the entire private data directory, including `workspace.key`, profile files and the current database with its WAL and SHM files.
3. Move `workspace.sqlite`, `workspace.sqlite-wal` and `workspace.sqlite-shm` out of the active data directory together. Never pair an older database with newer sidecars.
4. Choose the newest backup for the target migration version. Attempts use `workspace.sqlite.pre-v3`, then the next free `.pre-v3.1`, `.pre-v3.2`, and later suffixes; v4 uses `.pre-v4` the same way. Copy that backup to `workspace.sqlite`, preserving mode `0600`. Keep every original backup. Temporary `.tmp-*` files are unpublished and are never restore backups.
5. Start the application version that supports the backup's schema, with the same workspace key and referenced private files.

A `pre-v4` backup contains schema v3 and needs an application version that supports v3. Restoring it loses operations and other database changes recorded after that backup. A database rollback cannot undo browser-state changes made after the backup. Preserve both versions when diagnosing a failed migration; do not delete profiles or regenerate the workspace key.

## Agent journey and browser work

| Symptom | Recovery |
| --- | --- |
| Client cannot connect or doctor reports configuration trouble | Confirm the running workspace, loopback URL, selected credential source and client name. Use the connection instructions in [API](API.md); diagnostic MCP cannot run browser tools. |
| `client_owner_busy` | Stop the other MCP instance or wait for the CLI command using that client name. Assign distinct `APERTURE_CLIENT` names to independent controllers. Do not delete lock files to steal a live grant. |
| `credential_changed`, rejected credential or unsafe grant files | Restart/reconnect with the intended credential. Keep grant directories private (`0700`) and files regular/private (`0600`). Old credential-bound grants cannot establish new authority. |
| Recovery refuses a grant | Inspect the live session and attention state. Recovery needs the same credential/client and a running session without cleanup or a Run controller. A human return creates a new generation; stale leases stay invalid. |
| `externally_controlled` or external disconnect still draining | Detach or take over through Aperture, then wait for bounded inspection and read attention state. Inspect website effects before issuing fresh input; raw external actions have no mediated write guarantee. |
| Observation reference is stale or locator is ambiguous | Observe the current document and choose one reference or a unique selector. Check frame scope and open-shadow traversal. Do not reuse a reference after navigation. |
| Evaluation fails, times out or private replay expires | Read its operation ID and outcome before retrying. Isolated-world evaluation can mutate the page. A new request ID can repeat effects; a lost reply is not proof nothing happened. |
| Console/network entries are missing | Read truncation/dropped-entry metadata. Diagnostic buffers are bounded and do not provide a complete network archive. |
| Download is interrupted after stop/restart | Inspect download status and Artifacts. A completed verified artifact is usable; temporary or interrupted files are not proof of success. Revisit the source deliberately if another download is needed. |
| Attention item persists after manual inspection | Use the permitted review, resume, verify or reconciliation action for that item and revision. A reconciliation note records a decision; it does not create automatic website confirmation. |

These remedies describe current source contracts in [control](../internal/workspace/control.go), [external control](../internal/workspace/external.go), [agent grants](../internal/agent/grants.go), [evaluation](../internal/workspace/evaluate.go) and [downloads](../internal/workspace/downloads.go). They do not replace final-candidate qualification in [Support](SUPPORT.md).
