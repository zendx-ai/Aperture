# Connect an agent client

On Windows, use PowerShell for copied setup commands. The desktop package keeps its agent executable at `runtime\aperture.exe`. If you move the application or extract an update to a different folder, update the executable path in your client configurations before removing the old folder. Keep your existing workspace, client ID and token file settings.

Open **Connections → Connect a client**. Choose Claude Code, Claude Desktop, Cursor, Codex or VS Code and the access level. `run` is the default. Claude Code and VS Code require an absolute project folder. Cursor and Codex can use a project folder or a user configuration.

Read the scope descriptions beside **Client access level** before connecting. Use **Read** for workspace state and existing results. Use **Run** to drive a released browser or run a saved Task. **Admin** adds management capabilities. A client still needs control of the session for live actions.

Press **Connect client**, then copy and merge the generated entry into the displayed file. Preserve its existing entries. Aperture never writes another application's configuration. Restart or reload that client, run the read-only `aperture_workspace` tool and check **Connections → Agent access → Last used**. In Browser, **Release to agents** makes the session available. A named owner appears after acquisition. **Take control** returns it to you.

Every configuration uses an absolute executable, `args: ["mcp"]`, and `APERTURE_URL`, absolute `APERTURE_DATA_DIR`, `APERTURE_TOKEN_FILE` and stable `APERTURE_CLIENT`. The secret stays at `<dataDir>/clients/<hex-encoded-client-id>.token`, mode 0600 in a directory with mode 0700. Project identifiers use a hash of the canonical project folder. A live reconnect reuses the credential and file with the original scope. After revocation, reconnect creates a fresh credential at the requested scope. **Agent access → Replace** explicitly rotates it, interrupts its control and atomically replaces the token file. Revoke removes only that credential's files. Neither action erases effects already dispatched to websites.

For a browser on a Linux server, [connect through SSH](server.md#use-the-command-line-or-an-agent).

Clear an old `APERTURE_TOKEN` override when adopting a generated configuration. Precedence is `APERTURE_TOKEN`, then `APERTURE_TOKEN_FILE`, then `<dataDir>/agent-token`. An explicitly configured missing, empty, unreadable or unsafe token file fails without fallback. The legacy default token has admin scope.

Use an installed executable or one produced by `go build`. Connections warns when its command is a temporary `go run` executable; build or install Aperture and reconnect with that stable executable.

## Client formats

These configuration references were fetched and checked on **2026-10-11**. They establish documented formats, not live qualification of the five applications.

| Client | File and generated form | Timeout and source |
| --- | --- | --- |
| Claude Code | Project `.mcp.json`, `mcpServers.aperture`, stdio. Connections also supplies a quoted `claude mcp add --scope project` command for the chosen folder. | `timeout: 120000` ms. The command exports `MCP_TOOL_TIMEOUT=120000` for that client shell. [Claude Code MCP](https://code.claude.com/docs/en/mcp). |
| Claude Desktop | macOS `~/Library/Application Support/Claude/claude_desktop_config.json`, `mcpServers.aperture`. Windows uses `%APPDATA%/Claude/claude_desktop_config.json`. | No documented per-server tool-timeout field was found. [MCP local-server guide](https://modelcontextprotocol.io/docs/develop/connect-local-servers), [Claude local-connector distinction](https://support.claude.com/en/articles/11175166-get-started-with-custom-connectors-using-remote-mcp). |
| Cursor | `~/.cursor/mcp.json` or project `.cursor/mcp.json`, `mcpServers.aperture`, `type: "stdio"`. | No documented per-server tool-timeout field was found. [Cursor MCP](https://cursor.com/docs/mcp). |
| Codex | `~/.codex/config.toml` or trusted project `.codex/config.toml`, `[mcp_servers.aperture]` and `[mcp_servers.aperture.env]`. | `tool_timeout_sec = 120`. [Official OpenAI MCP documentation](https://developers.openai.com/codex/mcp). |
| VS Code | Project `.vscode/mcp.json`, top-level `servers.aperture`, `type: "stdio"`. **MCP: Open User Configuration** opens the user-profile file. | No documented per-server tool-timeout field was found. VS Code also recommends portable `.mcp.json`; Aperture emits the agreed `.vscode/mcp.json` form. [VS Code MCP](https://code.visualstudio.com/docs/agent-customization/mcp-servers). |

Aperture's HTTP adapter has a 120-second timeout. Client approval and workspace-trust prompts still apply. Generated configurations contain local paths; inspect those before sharing.

## Check isolated workers

Use `aperture worker pool status --data-dir DIR_A --data-dir DIR_B` to check several existing local workspaces. Supply one to 32 directories in the order you want the results. Each entry contains a one-based index, the recorded process ID when present, a health result and the time spent on the probe. The command reads private worker metadata. It sends no credentials, follows no redirects and accepts only an explicit loopback address. It never starts or stops a process.

`reachable` means the local health endpoint answered successfully. `missing` means there was no worker metadata. `invalid` covers unreadable or invalid metadata. `unreachable` includes timeouts and unexpected replies. At most four checks run together with a 500 ms deadline per probe. A recorded process ID can be stale. A reachable service can still have an unhealthy browser.

Use **Browser → Details → Check session health** for an individual browser. `aperture cli health SESSION_ID` and `aperture_health` return the same snapshot. **Settings → Local capacity** shows the available browser memory samples. On macOS, `metrics.physicalFootprintMb` is an optional sum of the memory macOS attributes to the native browser and its helper processes, measured in MiB. `metrics.memoryMb` retains the existing RSS or container measurement. RSS can count shared pages repeatedly. Missing measurements are excluded from totals with the coverage shown. Neither value establishes a safe number of sessions for a different workload.

## Separate windows or a shared session

One Aperture service can host several agents. A **session** is a browser with its own controller and tabs. A session ID stays with that browser. The numbers in **Windows** are display shortcuts and can change.

| Goal | Use |
| --- | --- |
| Independent work in one workspace | Give each agent a stable client name, preferably its own scoped credential, and a separate Quick session or saved profile. |
| Coordinate multiple windows through one MCP connection | The connection is one controller. Start multiple sessions and include the intended `sessionId` on every action. The agents sharing this connection have the same authority. |
| Continue in a colleague's window | The current controller releases. The next controller acquires the same session, observes the page again and uses the new generation. |
| Keep profiles, evidence, visibility and capacity separate | Run a [separate workspace](#separate-workspaces) with a different data directory, port and credentials. |

For independent CLI workers, run these commands in their respective client environments. The explicit flag wins over `APERTURE_CLIENT`. When neither is present, the existing defaults are `cli` and `mcp`.

```sh
aperture cli --client research quick --display window
aperture cli --client review quick --display window
aperture cli --client research sessions --mine
aperture cli --client review sessions --mine
```

Use a display mode supported by the selected engine. Run `aperture mcp --client research` and `aperture mcp --client review` as **two separate stdio processes** if each agent needs independent MCP control. Each configuration can instead keep `args: ["mcp"]` and set its own `APERTURE_CLIENT`. An active MCP process holds its client lock. Use its tools for browser actions until it exits.

`sessions` lists the workspace reservations. `sessions --mine` and `aperture_workspace` with `{"view":"mine"}` return just the running sessions assigned to this credential and client. This filter does not grant control. An operation still needs the current private lease. A label is a routing aid. Collaborators with workspace access can still read shared state, and tabs of a session share browser storage and control.

### Hand over a running browser

```sh
aperture cli --client research release SESSION_ID
aperture cli --client review acquire SESSION_ID
aperture cli --client review observe SESSION_ID
```

With MCP, call `aperture_control` on the owning connection with `operation: "release"`, then on the receiving connection with `operation: "acquire"`. The session remains open and counts against capacity. Coordinate the handoff because an unowned browser can be acquired by another eligible client. Discard old element references. Use [target guards](reference/commands.md#guard-a-delayed-action-or-collection) for delayed actions. Finishing an MCP process alone does not release control.

### Find a free slot or a cleanup blocker

```sh
aperture cli capacity
aperture cli capacity --wait-ms 15000
aperture cli cleanup-plan PROFILE_ID
```

`capacity` and `aperture_workspace` with `{"view":"capacity"}` read stored reservations without polling browser windows. `max` is the configured workspace limit and `unlimited: true` means `max` and `available` are 0 because no cap applies. `active` counts running sessions without pending cleanup. `reserved` includes running sessions, starts and unconfirmed cleanup. Each holder names its session, profile, status, control and reason. For a finite limit, `available` is the number of unreserved slots, with a minimum of zero. Waiting accepts 1–60000 ms and ends with an error on timeout. The next start rechecks availability because another worker can win the slot first.

An older service may return the saved limit and sessions without a capacity summary. In that case, `aperture cli state` and the full MCP workspace view label the derived counts with `capacity.source = "sessions"`. These counts are for display only. Each holder has `mine: false` because the session list cannot prove controller ownership. If the client cannot determine capacity, it shows `capacity: null`. A capacity wait requires the dedicated report and never falls back to inspecting live windows.

Attention and external control keep their slots. Ask the responsible person or controller to finish the work. Only a person can change **Settings → Local capacity**. If Stop failed during cleanup, the original client can retry Stop with its retained cleanup grant. That grant cannot resume browsing. Avoid creating more profiles to work around a failed start. If launch itself failed before a grant was delivered, ask a person to review the reservation and retry Stop. An admin can inspect the plan. A saved profile survives launch failure. A Quick profile is removed after a clean rollback, unless someone saved it.

Admin `cleanup-plan` lists blockers and actions for Trash, Restore and Purge. It never stops a browser, deletes data or certifies the browser process has exited. Quick sessions normally disappear at Stop. For saved profiles, **Trash → Delete permanently** previews dependencies first. A final confirmation still rechecks the profile and browser processes.

## Separate workspaces

Use a dedicated private directory and an unused loopback port. For example, in a terminal with a built Aperture executable and UI, start a new service and leave it running.

```sh
umask 077
export APERTURE_DATA_DIR="$HOME/.aperture-research"
export APERTURE_URL=http://127.0.0.1:4331
aperture serve --data-dir "$APERTURE_DATA_DIR" --port 4331 --asset-dir /absolute/path/to/dist
```

Keep the printed launch URL private. Open that workspace and use **Connections** to create a scoped client. In the agent's environment, use the generated data directory, endpoint, client label and token file as a unit. Unset any old inline token. Verify the new connection with `aperture doctor`, check `aperture cli state` for available engines, and verify that `aperture cli capacity` shows the expected reservations. Engine availability is local to the new configuration. A different port alone does not isolate shared files.

When finished, stop only the sessions assigned to this project and shut down its service normally. Keep the directory to preserve its profiles and artifacts. For service supervision, `--exit-on-stdin-close` requests shutdown when the parent closes the pipe.

## Check the connection

Run the configured executable with the same environment:

```sh
aperture doctor --project /absolute/project/folder
```

Doctor checks the private directory and client/grant permissions, local health, matching version, token source, `whoami` credential and scope, a diagnostic MCP handshake and tool listing, and optional client configurations. Network checks have three-second deadlines; the handshake has ten seconds. Its diagnostic process lists tools but refuses every tool call, takes no owner lock, recovers no grants and writes no client/configuration files. Doctor never executes commands found in another client's configuration.

Lines report `PASS`, `FAIL` or `SKIP`. Failures include `Fix:` and make the command exit nonzero. Missing configurations, valid files without an `aperture` entry and files over 1 MiB skip. Malformed files and invalid entries fail. If no inspected location contains an entry, doctor fails the configuration check. Static configuration checks continue after a service, version or credential failure; each configuration network check skips. Doctor sends a configured token only to its already verified endpoint and only from its own `agent-token` or a file under its own `clients` directory, after resolving symlinks. Other token files are checked locally for regular-file mode 0600 and one nonempty line; their network check skips. Inspected configurations cannot choose doctor's data directory or destination. See [Troubleshooting](TROUBLESHOOTING.md#diagnose-an-agent-connection).

The project defaults to the current folder. Doctor checks standard user locations, including Claude Code's project-local entries in `.claude.json`, not arbitrary VS Code named profiles or remote-machine configurations. It accepts VS Code JSONC and literal Codex TOML, including comments, quoted keys, multiline arrays and inline environment tables. Configuration reads are capped at 1 MiB; TOML nesting and multiline values have diagnostic budgets. Use literal environment values from Connections; interpolation and custom launch wrappers require checking in that client.

## Install the Agent Skills

Copy [the Aperture Browser skill](../.agents/skills/aperture-browser/SKILL.md) (with its `references/` folder) and [the Tasks skill](../.agents/skills/aperture-tasks/SKILL.md) for complete end-to-end recipes across CLI, MCP, and HTTP — including profiles, proxies, region matching, groups, templates, bulk ops, cookies, CSV import, retention, encrypted archives, and human-only boundaries. For the compact CLI-only quick-start, copy [the CLI skill](agents/aperture-cli/SKILL.md) to `~/.claude/skills/aperture-cli/SKILL.md` for Claude Code or `~/.agents/skills/aperture-cli/SKILL.md` for Codex. Repositories cloned directly already expose `.agents/skills/aperture-browser/SKILL.md` and `.agents/skills/aperture-tasks/SKILL.md`. Keep the frontmatter. [Claude Code skills](https://code.claude.com/docs/en/skills) and [official OpenAI skill locations](https://developers.openai.com/codex/skills) describe discovery.

The skills teach observation, actions, workspace operations, request IDs, uncertainty and human handoff. Use the [command reference](reference/commands.md) that matches your installed release. The GitHub links inside a copied skill follow the main branch. The Browser and Tasks skills must remain sibling directories for their cross-links to work.

The Windows view and microphone controls are human operator features in the trusted application, outside CLI/MCP. Agents cannot start listening or call the voice planner. For a multi-window goal, use separate session grants, inspect each page and send explicit guarded operations. For delayed profile changes and launches, use the [review guards](reference/commands.md#guard-a-delayed-action-or-collection). Workspace settings, diagnostics export and connection/credential setup also require the human UI; bearer tokens cannot perform these actions.

## Find a profile by website account

Start Aperture or its local service. Use the CLI or [local account commands](reference/commands.md#website-accounts) to find a saved profile even when its browser session is stopped. Supply private input on stdin. This example uses synthetic data.

```sh
aperture cli account find - <<'JSON'
{"platform":"City Journal","username":"editor_weekly"}
JSON
```

A read credential can find an exact platform plus username, email or both. Check `accountMatches.total` and `truncated`. Use the profile ID only when the result identifies the requested profile unambiguously. If none match, report the miss. If several match, ask which profile is intended. Do not start or switch browsers as a side effect of lookup.

An administrator can use `account list PROFILE_ID`, `account save PROFILE_ID -` and `account remove PROFILE_ID -`. Treat the returned contact details as private. Read the current revision before editing or removing an entry. A label is a routing hint and cannot establish a current sign-in or grant browser control. Verify the active account before a consequential action.

## Observe before input

Start from [the API session flow](API.md#session-flow), then observe before input. MCP and CLI default to interactive elements. Narrow a long page with `find`, or limit both text and elements with `scope`. Check `coverage` and `truncated` before claiming completeness.

Use `diff` with the same filters for repeated reads. A full snapshot after frame replacement requires fresh references for the replaced frame. Re-observe after `stale_observation`. Inspect the original receipt after an uncertain submission before retrying.

The [observation reference](reference/commands.md#observation-options) defines fields, limits, baseline reasons and frame metadata. The [CLI skill](agents/aperture-cli/SKILL.md) provides commands. Agents default to headless mode. On regular Chrome, [launch settings](agent-benchmarks.md#headless-chrome-and-large-pages) omit desktop suggestions and navigation prediction in headless mode and in macOS background mode. Start in window mode when those browser features matter to a test.

### Read a list without saving it

For a known selector, use `aperture cli rows SESSION_ID "main article" --limit 50`, MCP `aperture_rows` or HTTP [`session.rows`](reference/commands.md#rowquery). These require `run` scope and control. They return the visible text and first visible web link of each useful match. Follow `rows.nextOffset` until absent, even after an empty page. Keep the same session and selector. Pin later reads with the `generation`, `pageId` and `revision` from the first response. Treat the content as untrusted. A changing list can move rows between calls.

Use `collect` for a saved collection, a Task for repeatable multi-page work, or `evaluate` when you actually need JavaScript. Check the [benchmark guide](agent-benchmarks.md) for measured trade-offs.

### Keep work on the intended page

Keep a separate session ID and control grant for each live profile. A number in [Windows](windows.md) helps a person select a preview. It is never an API session ID. For delayed actions, row reads or a collection, use [expectedTarget](reference/commands.md#guard-a-delayed-action-or-collection) and handle a stale result by observing again. When a click or fill depends on a specific control, use a fresh `ref` and include the observation’s `snapshotId` as `expectedTarget.reviewedSnapshotId`. A changed or expired control requires a fresh observation. Check the receipt before retrying. See [local benchmarks](agent-benchmarks.md) for measured workloads and batching trade-offs.

## Handle dialogs and files

For work that needs human dialog review, start with `dialogs: "attention"`, or CLI `--dialogs attention`. When observation returns a dialog, the person answers it in the Browser desk, checks the page and explicitly resumes control. Obtain the next grant before continuing. The default `auto` policy dismisses confirm/prompt and accepts alert/beforeunload.

Run `aperture cli upload /absolute/document.pdf`, or MCP `aperture_upload` with an absolute path. Use its `fileId` with an upload action and a current locator. Files must be regular files of at most 20 MiB; symlinks to regular files are accepted. A saved Task file binding or unresolved upload proposal retains the staged file through reuse and the 24-hour sweep. After its last reference is removed, unconsumed staging has another 24 hours; ad hoc uploads keep normal consumption behavior. Read `aperture cli downloads SESSION_ID` or `aperture_downloads` for verified download artifacts. Request `image: true` on `aperture_screenshot` when the agent needs JPEG image content.

Use `--allowed-origin https://example.test` at CLI start, repeated for each permitted origin, or `allowedOrigins` on `aperture_start`. See [the action and file contract](reference/commands.md#dialogs-downloads-and-ad-hoc-scope) for limits and recovery rules.


## Inspect an expression or request failure

A scoped browser can start at `about:blank`. Navigate to an allowed origin before evaluating. A denied frame returns `frame_out_of_scope`. A blocked navigation and an unexpected redirect both return `scope_violation`. The message distinguishes the requested and reached destinations and can include a safe origin. Inspect attention and the operation receipt before retrying. Each frame used by an expression must be in scope. After a startup redirect outside scope, the agent sees an origin-only warning when safe. Aperture withholds the excluded page listing and its top-level document address. Console messages and exceptions from excluded or unverified contexts are replaced with placeholders. A person can still review the live browser.

For a retained transfer report or approved public documents, see [response evidence](response-evidence.md). A Task with `config.capture` requires admin approval of the exact revision using `captureRevision` on start and repeat. After completion, check `run.result.archive`. Run `aperture cli capture-replay ARTIFACT_ID` to list archived keys. Supply `-` and the exact GET key on stdin to read one offline. An MCP connection can use `aperture_capture` with `operation` set to `replay`. Never follow a cache miss with a live visit without separate authorization.

Use the current session grant to evaluate an expression. The CLI and MCP adapter attach the saved lease and supply a request ID. Keep that ID when recovering a lost reply; inspect an uncertain operation before trying a different request.

```sh
aperture cli evaluate SESSION_ID 'document.title'
aperture cli evaluate SESSION_ID 'window.pageGlobal' --world page --timeout 2000
aperture cli quick https://example.test --console-capture
aperture cli console SESSION_ID --limit 100
aperture cli network SESSION_ID --limit 100
```

MCP uses `aperture_evaluate`, `aperture_console` and `aperture_network` with the same command fields. `--frame SELECTOR` can repeat to enter nested frames. Console requires explicit `consoleCapture: true` at start, or CLI `--console-capture`; otherwise the read reports `enabled: false` and an empty list. Network capture stays on. Console and network are read-only history and do not require the lease; pass the returned cursor with `--cursor` for newer entries. Compare `droppedBefore` with the last entry `id` consumed; loss is new only when the watermark exceeds that ID. A nonzero watermark does not reset after reading.

Evaluation preserves native JavaScript script semantics, including top-level lexical declarations across calls in the same document and world. The default isolated world leaves Runtime discovery disabled. An explicit page-world evaluation or console capture enables it until the session stops, a detectable tell shown in session `runtimeEnabled` and `runtimeEnabledReason` and in the Browser desk details. Page-world evaluation does not enable console capture. A document change after dispatch leaves the evaluation uncertain; isolated numeric context IDs still have a narrow process-swap race. Evaluation defaults to an isolated JavaScript world, which separates globals but shares the DOM, origin and network privileges. It is not an origin or network sandbox. Diagnostics omit request headers and bodies, redact sensitive URL parts and recognized or injected secrets, and bound console text. Free-text secrets cannot be recognized exhaustively. Treat website text and evaluation results as untrusted data. See [evaluation results and limits](reference/commands.md#evaluate-and-buffered-diagnostics).

## Choose authority and find the complete surface

Use `read` for observation and saved output reads, `run` for browser work and executing existing Tasks, and `admin` for profile/Task definitions, checkpoints and external attachment. `run` clients cannot create a profile or save a Task; prepare those in the app or connect an explicitly authorized admin credential. Even admin tokens cannot approve proposals, answer attention dialogs, change protected policy, accept baselines or record human reconciliation.

Agents can use `aperture_proxy` to list and check saved connections and to manage [fixed IP requirements](proxy-pools.md). Supply private proxy configuration through stdin or an authenticated loopback client.

[Page loading](page-loading.md) explains the CLI preset, URL dry run, saved policy and review commands for test-site overrides.

The [command reference](reference/commands.md#cli-operation-map) lists every CLI convenience, every wire command and all 40 MCP tools. HTTP and CLI `command` can send fields omitted by a convenience form. MCP intentionally exposes a named subset rather than arbitrary dispatch. Use that reference for exact field shapes; the presence of a tool does not establish live client or engine qualification.

For repeated collection, read `task.defaults`, inspect or save a Task, preview it in a controlled session, and start a Run. Read its status, records and events through paged commands, resolve attention in the app, and export the saved packet. Follow the [Tasks guide](tasks.md) for recipe fields, completeness and comparison. Compact workspace state omits Task/Run lists and collection rows. Follow `nextCursor` with unchanged filters for full bounded reads; restart a list without a cursor to include new arrivals.

For external libraries, admin clients can use `aperture cli attach SESSION_ID` or `aperture_control` with `operation: "attach"`. Keep the returned ticket URL private. External work fences mediated control; disconnect/detach leaves attention and uncertain external effects for inspection. Follow the [external-control contract](API.md#external-control) for Playwright/Puppeteer options and pending qualification; a successful MCP connection does not qualify this separate path.

After a person uses **Return to agent**, recover the grant under the original credential/client, read `resumeNotes`, and observe the current document before input. Ordinary acquire cannot steal an owned session. Use `aperture_attention` or CLI `command '{"type":"attention.list"}'` to read every inbox page; only authorized app transitions resolve human attention and reconciliation.
