# Complete a local practice workflow

Use this guide to learn Aperture without an external account. The practice site contains five synthetic records and a local note form. You will collect and export records, review a write, verify its receipt and restore saved browser state.

First complete [installation and launch](../README.md#quick-start). The examples use the default `http://127.0.0.1:4318`. Screenshots use temporary local ports. Use the address printed by your running workspace. [Capture provenance](assets/README.md) records the version and environment.

For a running session, choose **Browser → Details → Check session health** for a current recommendation. **Page files → Whole page traffic** shows the response encodings and measured sizes. In **Settings → Local capacity**, expand **Running browsers** to see the latest totals across active sessions. The per-session readings remain available under **Session resources**.

Before collecting from a media-heavy site, open the arrow beside **Quick session** and choose **Save bandwidth**. To keep your rules, choose **Page loading → Save bandwidth** in the profile editor. The [illustrated guide](page-loading.md) covers image placeholders, exceptions, hiding elements and previewing changes to test pages.

## Find the workspace tools

Select **Pages & profiles** or press **⌘K** on Mac or **Ctrl+K** elsewhere. Type a page or saved profile name. Use the arrow keys and press **Enter**. Choose **Show more profiles** for additional matches. Opening a profile here selects it in Browser without starting a session. **Esc** closes search. The shortcut leaves text fields and open dialogs alone.

If several saved profiles have the same name, [compare the ID and group in search](assets/profile-switcher.jpg). The Browser heading, row menu and Move to Trash confirmation show the same label. The extra text stays out of the saved name.

On a narrow screen, open the page selector beside **Aperture** to switch views. On **Settings** and **Connections**, choose a **Jump to** button to reach a section without leaving the page. Unsaved changes to session defaults, capacity and proxy checks stay in memory while switching pages. Choose **Save changes** or **Discard** before reloading.

| View | Use it to |
| --- | --- |
| Browser | Manage identities, groups, bulk operations, browse tabs, inspect pages, collect visible records, and prepare writes. |
| [Windows](windows.md) | Watch sessions together, [plan voice workflows](voice-workflows.md) and review profile or collection commands. |
| Proxies | Save, organize, inspect, and update reusable upstream proxies and profile links. |
| Templates | Save allowlisted browser blueprints from profiles and instantiate up to 100 clean profiles. |
| Tasks | Save collection configurations, manage baselines, delete archived Tasks, and inspect durable Runs. Follow the [Tasks guide](tasks.md). |
| Attention | Resolve human steps, review proposals, and reconcile uncertain outcomes. |
| Collections | Read saved research, revisit sources in their profile, export records, and delete unneeded collections. |
| Activity | Inspect operations, review proposals, and verify outcomes. |
| Artifacts | Preview where supported, download files, and remove standalone session/profile artifacts. |
| Checkpoints | Inspect coverage, delete old checkpoints, and restore saved browser state into a new profile. |
| Trash | Restore trashed identities (clearing unattended writes) or clear blockers for permanent deletion. |
| Connections | Connect existing agents and manage their access. Follow [client setup](agents-setup.md). |
| Settings | Set defaults, capacity, speech, window refresh, website input rules and notifications. Inspect engine availability. |

## Website accounts

Save a label when you know which account belongs in a profile. You can do this before signing in, while the browser is running or after closing it. No accounts are required.

1. In **Browser**, select a saved profile. For a Quick session, save it as a profile first.
2. Open **Details → Website accounts → Add website account**. You can also right-click the profile and choose **Website accounts**.
3. Type any platform name, then enter the username, email or both. Choose **Save website account**. Repeat for other accounts, including a second account on the same platform.
4. To find the profile later, type a platform, username or email into the profile search, or press **⌘K** on Mac or **Ctrl+K** elsewhere. Choose the intended profile from the results. This selects the profile without starting a session.

![A search for a sample email finds two saved profiles. Website accounts shows the selected profile's Google and City Journal labels.](assets/website-accounts.jpg)

**Edit** changes the saved label. **Remove** asks for confirmation and leaves the website account and its sign-in state alone. Changes do not follow a duplicated profile, a template, an exported archive or a checkpoint restored to a new profile. Trash hides labels until the original profile is restored. Permanent deletion removes its labels.

Use only account identifiers. Keep passwords, verification codes and session data out of these fields. Labels are stored locally with workspace encryption. Aperture neither detects logins nor verifies that the label is current. Check the account shown by the website before acting. [Agent lookup](agents-setup.md#find-a-profile-by-website-account) uses an exact match.

Connections belong to the whole profile. If a [fixed exit IP](proxy-pools.md) is required, the panel shows it. **Last verified at launch** shows an earlier check for this profile and its assigned proxy when available. An IP pool may assign another exit later. Aperture never changes your connection to make a label match.

## Work across windows

Choose **Windows → Open practice pair** with two free slots. Type `Window 2, scroll down` and check that only the second tile moves. To save content without typing, choose **Collect**, select the windows and review the content type. Choose the microphone to speak, or hold **Space** outside a control. Choose **Settings → Windows and voice** to select a language, speech provider and preview refresh rate. For setup, command examples and privacy, follow the [Windows guide](windows.md).

![Aperture Windows with four independent profiles, a highlighted destination and live previews](assets/workspace-windows.jpg)

## Manage saved identities

In **Browser**, choose **New profile** or **Create your first profile**. Enter the name, start page and tags in **Profile details**. To organize your first profile, choose **Group → New group…**. Selecting **Create group** saves the group immediately. Your profile stays a draft until you save it. Choose the browser engine, expand **Engine capabilities** for supported features, then select the default input pacing. Expand **Identity & display** for locale, timezone, viewport, and the engine's seed. Regular Chromium retains the host's rendering identity. `persona-chromium` gives each profile one coherent identity inside the engine. The Linux worker has separate capabilities and qualifications. Read the engine's availability and qualification before saving.

Selecting a row opens one profile. Checkboxes choose the targets of a bulk action. Searching or filtering leaves your open profile in place, even when it is hidden. Check the name in the viewer and above **Profile actions**. The bulk panel names a single hidden target and counts multiple hidden targets. Choose **Deselect hidden** to exclude those rows or **Clear filters** to reveal the full list. Sorting and column preferences stay intact.

![Desk 1000 is open. The warning names Desk 0001 as a hidden target and offers Deselect hidden.](assets/profile-filters.jpg)

For a profile that requires one address, use [a fixed exit IP](proxy-pools.md). Edit the stopped profile, open **Proxy connection**, choose its saved proxy and enable **Require a fixed exit IP**. Enter the assigned address under **Expected exit IP**. Each launch and reopen checks it. The provider controls subsequent routing.

In **Proxies**, create or bulk-paste reusable HTTP, HTTPS, or SOCKS5 proxies (`proxy.paste` detects possible duplicates without revealing credentials), run **Check proxy** (one observed request through the shared relay transport to your configured echo endpoint in **Settings → Proxy check endpoint**), trigger **Rotate IP** when no session uses the proxy, and **Accept country** on a checked revision to allow strict mode. Credentials and rotation URLs are encrypted on save and never displayed afterward. Editing an endpoint or credentials bumps the proxy revision and clears prior exit checks and country acceptances; changing endpoints requires explicit replacement or cleared credentials (`clearCredentials`). Active sessions refuse connection edits (`proxy_in_use`), and deleting a referenced proxy lists blocking profiles, templates, or active Runs. Native Chromium engines authenticate HTTP, HTTPS, and SOCKS5 proxies locally through Aperture's per-session loopback relay, and the Linux worker uses the container-local `aperture-worker-relay` over HTTP, HTTPS, and SOCKS5 without CDP Fetch interception ([ADR 0006](adr/0006-native-proxy-credential-relay.md)). Under **Identity & display**, you can select **Hardware profile** (`Native host hardware` vs `Same-class coherence`), apply suggested timezone/locale candidates from a check without overwriting manual edits, enable **Strict proxy country verification** (disabling later is human-only), and configure **Geolocation policy** (proxied profiles deny geolocation by default before any page script runs unless explicit manual coordinates are configured). Under **Behavioral simulation**, pair `Natural` pacing with `Human persona` for seeded motor kinematics and session-scoped fatigue, recovery and distraction timing. A saved proxy setting or persona option does not guarantee undetectability or observed exit routing across subsequent requests.

Use **Notes & operation policy** for notes and **Allow unattended declared writes**. Enabling this permits agents to dispatch declared operations without separate human review. It does not confirm a website's outcome.

If a change-IP request reports an uncertain outcome, check the current route before deciding on any new request. Repeating the same request ID will not send another provider call. Replay shows the check from that request. Older receipts may lack a saved check, even when a current route is available.

Search the profile list, organize profiles into **Groups** (`group.create`, `group.update`, `group.delete`), filter by group, tag, in-use state, or engine, toggle extra metadata columns (`group`, `tags`, `proxy`, `lastUsedAt`), or sort by name/recent activity; view filters persist in browser local storage. Select multiple active profiles to run tracked **Bulk actions** (`profile.bulk` / `bulk.get`: add/remove tags, assign a group, assign a single proxy or round-robin proxies, start up to workspace capacity, stop running sessions, or move inactive profiles to Trash) with per-item outcomes and retry for failures.

Under **Templates** (or via **Save as template** in the profile editor), save allowlisted reusable browser configurations (excluding proxy secrets, strict country acceptances, seeds, notes, and cookies) and instantiate `1..100` numbered profiles (`template.instantiate`) with unattended writes off by default.

Stop a profile before editing, duplicating, moving to Trash, checkpointing, exporting/importing cookies, or exporting a portable archive. **Duplicate profile** copies settings into a fresh identity with a new seed and unattended writes disabled. It does not copy website state. Use a checkpoint for the supported saved browser files. **Move to Trash** (`profile.trash`, also aliased by `profile.delete`) hides an inactive identity from active views and tasks without deleting browser files. In **Trash**, **Restore** (`profile.restore`) recovers the profile and atomically clears `allowUnattendedWrites`, while **Delete permanently** (`profile.purge`) verifies no blocking sessions, nonterminal Runs, accepted baseline Runs, Tasks, collections, checkpoints, or artifacts remain (with direct links to delete or unaccept dependent records) before permanently removing browser state.

Under **Details → Cookies & portable archive** (on a stopped profile), export cookies in **JSON** (keeping `partitionKey`, `sameSite`, `priority`, and security flags) or **Netscape** format (reporting attribute loss counts), or import cookies in **merge** or rollback-protected **replace** mode via temporary headless maintenance sessions (`cookie.export`, `cookie.import`, or in bulk via `profile.bulk`). Export a password-protected portable ZIP archive (`POST /api/archives/{profileId}`, STREAM-encrypted with PBKDF2-SHA256 600,000 iterations and 64 KiB AES-256-GCM chunks); proxy credentials are excluded unless **Include proxy credentials** is checked by a local human operator. Use **Import profiles** (`Upload` button in the Profiles header) to restore portable encrypted archives (`POST /api/archives`) into fresh identities or import CSV batches (`profile.importCsv`) with live row preview and explicit duplicate-proxy policies (`error`, `reuse` without silently reusing saved credentials, or `create`).

### Portable engine compatibility

A stateful regular Chrome archive needs a supported browser family, system keychain mode and source version. Aperture checks compatibility before exporting and includes those fields inside the encrypted payload. The importer chooses an installed regular Chrome and rejects a downgrade. It never launches a path from an archive. If an older archive has Chrome state without supported compatibility metadata, review the source profile and export it again with the current version. Without access to that source profile, Aperture cannot restore the unsupported archive. The rejected import leaves no new profile. Keep the original until the new copy opens and the expected state is present. Some sign-ins still depend on the source machine or the website.

During a portable import, a temporary browser used for cookies counts against the session limit. If Aperture cannot confirm that it stopped, the profile stays unpublished and the files stay reserved. Restart the workspace to retry cleanup.

### Review identity and capacity

Under **Details → What sites see**, inspect browser/engine identity, User-Agent, client hints, languages, `Accept-Language`, timezone, screen & geometry with identity coverage/gaps, WebGL vendor/renderer, Canvas seed mode, `navigator.webdriver`, configured WebRTC policy, proxy exit route check timing, the labelled **Stealth surface** self-check and read-only local extension inventory (explicitly labeled as local software metadata rather than directly website-visible traits). Stopped profiles label configured values as `configured, not observed`; active sessions refresh live traits through an isolated context respecting origin scope and refusing externally controlled (`session.attach`) sessions.

Expand **Stealth surface** in that panel to see labelled `pass`, `warn`, `fail` and `info` checks for automation tells, cross-signal agreement and host limits. These are local observations in the active page, not a detection score or a guarantee about a website. See [profile privacy boundaries](privacy-boundaries.md#reading-the-stealth-surface-audit) for how to read the labels and what a website can still observe.

In **Settings → Local capacity**, set **Maximum sessions** and the agent **Idle timeout**. Maximum sessions defaults to 0 (unlimited); enter a positive whole number to impose a manual limit. Idle timeout 0 disables idle expiry. Human control and attention remain open until stopped. Inspect session memory, traffic, requests, failures, and action counts in **Details**. These measurements do not establish task correctness.

In **Settings → Retention**, keep scheduled daily pruning disabled by default or configure positive `1..3650` day windows for settled operations (`90` days default), terminal Runs (`180` days), and artifacts (`90` days) with **Save retention** (`retention.update`). Click **Preview prune** (`retention.preview`) to inspect eligible counts, oldest/newest timestamps, cutoff time, and kept/protected categories before confirming **Prune now** (`retention.prune`). Pruning runs a durable restart-resumable operation that enforces artifact retention precedence over Run deletion, never deletes unresolved/uncertain items, accepted baselines, Task/Run record bindings, collection/checkpoint evidence, or attention-linked records, and preserves nonsecret replay-prevention tombstones (`replay_expired` on identical retry, `request_conflict` on modified payloads).

## Browse and inspect a page

Take control before using the browser address, Back, Forward, Reload, and tab controls. Native engines provide **Show window** (`session.show`) or **Reopen in a window** (`session.reopen`) for direct desktop viewing. Worker (`fingerprint`) sessions under human control automatically attach the live interactive screencast viewer (`GET /api/sessions/:id/screencast`), mapping pointer clicks, drag selection, wheel scrolling, modifier keys, and IME composition directly to the displayed page viewport while preserving concurrent recording. For ordinary preview snapshots, click the preview to send pointer input and use its focused-element text field, key buttons, and scroll controls.

In **Inspect**, choose **Observe**, then select an element reference or enter a CSS selector in **Browser action**. The form offers Click, Fill field, Type text, Press key, and Upload file. Fill replaces text; Type inserts at the current selection. References belong to an observation's document revision. Observe again after a page change or stale-reference error. Upload targets the page's file input and accepts a local file up to 20 MiB. Setting the file input does not confirm website submission.

Agents also have frame and open-shadow locators, filtered or differential observation, wait, hover, select, exact bindings, evaluation, and bounded console/network histories through the [command reference](reference/commands.md). These are not all inspector controls. Evaluation can have page effects and end uncertain. Page-world evaluation enables detectable Runtime discovery until Stop. Opt-in console capture also enables it. Read diagnostic loss and redaction indicators before relying on a history.

## Read saved pages offline

In **Tasks**, use **Response evidence mode → Document bodies** for a public source you have permission to retain. Save and choose **Run and archive evidence**. After the Run completes, check the body count and choose **Open offline**. You can also find the file under **Artifacts → Response evidence**.

Search the saved documents, paste an exact archived document URL or follow a saved link. Back and Forward stay offline. Escape returns to the Run. A plain text link has no verified destination in this archive. See [response evidence](response-evidence.md) for permissions, exclusions and retention.

## Answer dialogs and retain files

When a browser dialog appears in the desk, inspect its message. Enter **Prompt response** for a prompt, then choose **Accept** or **Dismiss**. Answering closes the dialog but does not resume a Run or restore agent control. Check the page and resume separately. Under mediated control, the default automatic policy accepts alert and beforeunload, dismisses confirm and prompt, and records the decision. The attention policy asks a person. Human-controlled window dialogs remain native; headless dialogs appear in the desk.

Choose **Capture** to save a screenshot to **Artifacts**. Choose **Record** when the engine advertises support, then **Stop recording** to retain its WebM. Recording requires an external FFmpeg executable. Inspect skipped-frame information when present. Artifacts supports playback and download; download the file if playback is unavailable. Recordings can contain website content and remain private workspace data.

Website downloads use managed private storage and explicit status. Agents read status with `session.downloads`; completed files become Artifacts. Failed or cancelled downloads are not completed files. Read the [command reference](reference/commands.md) for size, concurrency, retention, and engine limits. Generated exports and website downloads are different artifacts.

## 1. Start a saved profile

### Right-click menus and profile deletion

In **Browser**, right-click a profile name or select its **⋯** button. The menu names the profile you clicked, even when another profile is selected. Choose **Edit profile**, **Website accounts**, **Duplicate profile**, **Save checkpoint** or **Copy profile ID**. A running profile offers **View session**. If you have control, choose **Stop session** before editing or removing a saved profile.

![A saved profile’s menu showing Start session, Edit profile, Website accounts, Duplicate profile, Save checkpoint, Copy profile ID and Move to Trash](assets/profile-menu.jpg)

**To remove a saved profile**, choose **Move to Trash**, check the name in the confirmation and confirm. **Details → Profile actions** offers the same option. If the browser is still stopping, wait for cleanup. A temporary Quick session is discarded on stop unless you save it first.

After moving one profile, choose **Restore** in the notice to bring it back. The notice stays visible while you hover over it or focus its controls. Restoring leaves unattended writes off.

**To recover it later or finish deletion**, open **Trash** in the sidebar. Right-click the profile and choose **Restore** to return it to Browser. Choose **Delete permanently** only if you intend to erase the stored profile. Aperture checks dependencies before showing the final confirmation. If a checkpoint, artifact or other record blocks deletion, open the linked section and review it. Choose **Check again** or reopen the deletion review after resolving the blocker. **Keep in Trash** cancels the review. Confirm only when you intend to erase the browser files.

![The Trash menu with Restore and Delete permanently in separate groups](assets/trash-menu.jpg)

Across the workspace, right-click a window, task, connection or result for its available actions. Right-click an empty area for page commands and **Pages and profiles**. Text fields offer editing actions. Right-clicking inside the live website stays with that website. To use a keyboard, focus the item, press **Shift+F10** or the menu key, use the arrows, then press **Enter**. **Esc** dismisses the menu.

### Browse with a saved profile

Choose **Practice workspace** in the sidebar or the question mark beside the page selector on a narrow screen. Aperture creates a persistent practice Profile and starts a native Chromium Session at `/lab`.

Check the selected profile, engine label and **You have control** status before acting. The desktop window is the trusted interface; the live preview shows a separate browser process. A saved profile retains website state after its session stops. Saved profiles are always persistent and have no mode selector. **Quick session** discards its browser data when you choose **Stop** and cleanup succeeds. While it runs, choose **Save as profile**, enter a name and choose **Save profile** to retain that identity and its browser data after Stop.

Commands disable controls for the affected identity while they run. You can edit another inactive profile and close the profile editor during a save; closing does not cancel the request. After 30 seconds, the pending control shows **Still working** and continues waiting for the command. Reads and polls may time out. If a command response is lost, its outcome is unknown. For commands with a request ID, retry the same action to check it; for other commands, check Activity before retrying. A definite success or error ends that intent, so another attempt dispatches with a new request ID.

If a session fails, its saved failure reason appears on the profile and in the browser desk. Deleting the selected profile or stopping an unsaved Quick session selects the next retained profile, or shows the normal empty workspace.

To see what loaded, select the live tab, then open **Details → Page files**. Sort by **Transfer** to find costly requests or by **Body** to find large decoded resources. Page files covers the current page load. **Session resources** includes other pages and tabs. After you stop a browser, **Last session resources** shows the retained measurements. See [how to block a file on one website](page-loading.md#block-a-file-on-one-website).

![A saved practice profile running in native Chromium, with human control and identity details](assets/practice-session.jpg)

If the engine is unavailable, follow [browser setup troubleshooting](TROUBLESHOOTING.md). Keep the native engine selected for this first walkthrough; the fingerprint worker has separate setup and validation requirements.

The Browser desk offers **Show window** for a native window or background session. It activates the window and rechecks its content size. A headless session offers **Reopen in a window** instead. Review the confirmation: open pages and unsaved form input may be lost. Reopen keeps the same profile, including an unsaved Quick session, and gives you control of a new session. Finish a controlling Run and resolve cleanup before reopening.

**To pause the live preview**, use the pause icon beside **Capture**, or right-click the viewer’s footer and choose **Pause preview**. Aperture stops requesting preview images and hides the manual input controls. The browser, active task and any recording keep running. Choose **Resume preview** to see a fresh image and interact again. For several windows, use [Pause previews](windows.md#choose-a-destination) on the Windows page.

![A running browser with the viewer menu open above the footer, including Pause preview and Capture screenshot](assets/viewer-menu.jpg)

Agents default to headless. Regular Chrome skips [desktop suggestions and link prediction](agent-benchmarks.md#headless-chrome-and-large-pages) in headless mode and in macOS background mode. Start in **Window** mode to keep those features. **Show window** preserves launch settings. Chrome can come forward when a page opens a popup or alert, or when a new tab opens. The Linux worker's window lives inside Xvfb and is available through the workspace preview, without a native Show action.

Choose **Background window** on macOS to work in a native window behind other apps. Aperture keeps covered windows rendering so clicks can reach each new page. The page may still report itself as visible, and it can use more power. Covering a window does not pause an agent. Take control or stop the session to interrupt its work.

The Identity inspector lists display, context coverage and any identity gaps, plus requested and observed viewport, screen size and DPR. An unverified viewport includes its reason. A service-worker gap appears only when a service worker's configuration or verification fails. Workspace polling refreshes context gaps and measured geometry. Aperture preserves maximized, fullscreen and manually resized windows and reports their geometry as unverified with reason `user_window_state`. The [command reference](reference/commands.md#display-identity-and-geometry) explains these limits.

Activity and Collections refresh their loaded pages when their summaries change, using at most 500 rows per request. Settled outcomes and changed records update across every loaded page. Unchanged collection summaries do not trigger repeated record reads. Recording artifacts show the number of skipped frames when captures failed.

## 2. Transfer control deliberately

Choose **Release to agents**. The session becomes **Available to agents**. An agent may now acquire a Lease. Choose **Take control** to return control to yourself.

A takeover revokes the old agent grant and cancels mediated input. The agent must acquire a fresh grant after you release control again. Observations and collections remain readable without an input grant. [Control diagrams](diagrams/control-and-recovery.md#controller-and-lease-lifetime) explain the transitions.

The **Pacing** menu offers Fast, Natural and Use website rules. The help button explains the current setting. A temporary choice resets when control changes. See [Input pacing](NATURAL_INPUT.md) for saved website rules and precedence.

## 3. Collect and export the five records

Open the **Collect** inspector tab. Choose **Articles** for the five practice records. **Auto** skips nested matches, **List rows** reads marked rows and list items, and **Links** collects visible anchors. For a specific pattern, expand **Custom selector** and enter CSS. Choose an existing collection only to append from the same profile. A changed tab or document resets the destination. Set **Collection name** to `Reading list`, enter `Weekly review` as the research note and set **Expected count** to `5`. Choose **Collect records**.

Expect **5 saved records**. The count matches your estimate. **Limited coverage** in Collections means each capture reads visible matches on the current page. It does not follow pagination or establish that every record on a site was found. The API reports this scope as `partial`.

![Collect inspector with Articles selected, five saved records and the Open collection action](assets/practice-inspector.jpg)

Choose **Open collection → Export → CSV**. The menu closes after a confirmed save. The notice names the file in **Artifacts** and tells you whether the browser was asked to download it. Choose **View Artifacts** to retrieve the saved copy, even after stopping the browser. JSON and Markdown are also available.

Collections loads 100 records at a time. Choose **Load more** to continue. Search matches collection names and the initial query. Each record keeps its own first-capture query. **View task runs** opens Tasks, where repeatable jobs keep their results.

**Source page** identifies the page you collected from. **Item link** identifies a record’s destination. If both point to the same address, there is one set of controls. Choose **Open in profile** to open a new tab in the collecting profile. A stopped profile offers **Start** first, then checks control again. If the original profile is in Trash or unavailable, you can still use **Copy link**. Aperture never opens the operating system’s default browser automatically.

![Saved CSV receipt and limited coverage for five practice records, with separate source and item links](assets/practice-collection.jpg)

## 4. Fill a synthetic note

Return to **Browser** and select the practice profile. In **Inspect**, choose **Observe** to see the current page text and actionable elements.

The practice page's note form can be operated through the preview. For repeatable instructions, use the inspector's **Browser action** form. Select **Fill field**, supply the CSS selector and Text below, then choose **Run action** for each row. Wait for the action to finish before the next row.

| CSS selector | Text |
| --- | --- |
| `#post-title` | `Practice receipt 2` |
| `#post-content` | `Synthetic documentation practice.` |

For **Outcome scenario** (`#fault-mode`), select **Commit, then lose the response** directly in the preview (the Inspector's quick action form supports Click, Fill, Type, Press, and Upload; API/CLI/MCP agents use the `select` action with `values: ["uncertain"]`). Use a fresh unique title when repeating the exercise so old content cannot satisfy your new confirmation condition.

These selectors belong to the local fixture. On another website, inspect its actual controls. Observations become stale when the page or document changes; observe again before reusing a reference.

## 5. Prepare and review the write

Open **Write** and complete these fields:

| Field | Value |
| --- | --- |
| Operation title | `Verify the saved practice receipt` |
| Click target | `#publish` |
| Element appears | Leave empty |
| Confirmation text | `Practice receipt 2` |
| Address contains | `/lab/posts` |

Choose **Prepare operation**. Expect **Pending**. Preparation records the intended action and verification condition; it does not publish the note under the default policy.

Open **Activity**, inspect **Action & verification**, then choose **Approve** on this proposal. Keep the page and draft unchanged between preparation and approval. The local fixture saves the note and simulates a lost response. Expect **Uncertain**: the browser is still on `/lab`, while the saved verification condition requires the receipts page.

Activity keeps live operation updates visible while you choose **Load more** to read older history. The recorded-operation count includes rows beyond the workspace summary.

Approval binds the reviewed page and draft. Rejection dispatches nothing. A low-level click on Publish can bypass the proposal flow, so use the declared operation for this exercise.

## 6. Verify without publishing again

Open the proposal's profile. In **Browser address**, navigate to `http://127.0.0.1:4318/lab/posts`, using your workspace's port. This is the practice site's saved-receipts response. Confirm that it contains the unique title and note you just entered.

Return to **Activity** and choose **Verify outcome** on **Verify the saved practice receipt**. Expect **Confirmed** and an explanation that the requested page condition was observed. Verification reads the saved condition; it does not click Publish again.

![The practice proposal is confirmed after its saved receipt was observed](assets/practice-confirmed.jpg)

If confirmation is still absent, the proposal stays uncertain. Inspect the address and exact condition before deciding what to do. A closed page can be replaced with **Open new browser tab**; a stopped session can be replaced by starting the same saved profile. A condition tied to temporary page text may no longer be recoverable after that text is lost. Choose a durable, specific receipt condition when preparing real work.

The [interactive explanation](explainers/write-outcomes.html) lets you compare immediate confirmation, missing confirmation and a changed draft. A matching page condition is evidence of that condition; it is not an exactly-once guarantee from the website.

## 7. Save and restore browser state

Return to `/lab`. In **Inspect → Browser action**, choose **Click**, set CSS selector to `#save-session`, and choose **Run action**. This activates **Remember this session**. Observe again and expand **Page text**; the fixture should say that the profile remembers your saved session.

Choose **Stop** and wait until the session is stopped. In **Details**, choose **Save checkpoint**. Open **Checkpoints**, inspect the saved coverage and exclusions, then choose **Restore as new profile**. Set **New profile name** to `Practice restored` and choose **Restore checkpoint**.

![A stopped practice profile has a checkpoint with explicit coverage and restore controls](assets/practice-checkpoint.jpg)

Start the restored profile and open `/lab`. Observe its page text: the remembered-session message should still appear. The original profile remains available. The checkpoint covers the files and configuration named in its manifest; it does not preserve live JavaScript execution or guarantee portable website authentication.

## Continue with an agent

Use **Connections → MCP configuration** for the running workspace's executable and private data path. The copied configuration uses the default admin connection. Use **Connections → Agent access** to create a named token with Read or Run scope when an agent needs less access; configure that credential as described in the API guide. Follow the [API guide](API.md) and [command reference](reference/commands.md) for HTTP, CLI and MCP examples. Keep tokens, browser files and recordings private.

Use [Troubleshooting](TROUBLESHOOTING.md) when a step fails, and the [support matrix](SUPPORT.md) before extending this local exercise to another engine, operating system or external platform.

## Resolve Attention

Open **Attention** in the navigation, or choose **Needs attention** in Activity. Its badge counts unresolved sessions, waiting Runs, pending proposals and uncertain outcomes across the workspace. Linked operation/proposal uncertainty appears once. A waiting Run replaces its session item. Uncertain evaluations form one group per session with its exact operation count. For a pending dialog, choose **Answer dialog** to open it in the desk. Reconcile an evaluation group after inspecting its listed operations; new operations arriving later remain unresolved. Choose **Load more attention** to read beyond the newest 100 items.

1. For a waiting Run or its session item, finish its human step in **Open browser**, enter a **Run recovery note**, and choose **Resume run**. This resumes that Run with the displayed attention ID and epoch. If the obstacle changed, review it again and write a new note.
2. For an interrupted agent session, enter an **Agent recovery note** and choose **Return to agent**. The original agent recovers its new lease before sending input. **Take control** lets you complete the human step first. An ordinary human session offers **Resume**.
3. For a pending proposal, choose **Review** and inspect its action and verification before approving or rejecting it.
4. For an uncertain outcome, choose **Verify** when available. Otherwise inspect the saved result, enter a **Reconciliation reason**, choose the **Observed outcome**, and select **Reconcile**.

A manual decision appears under **Reconciled by a person** and removes that evidence revision from Attention. Choosing **Unresolved** also records a decision and removes the item. The original evidence still states what the machine established, including uncertainty and partial Run results. A decision does not authorize replaying a write. If evidence changes, refresh Attention and review its new revision.

A session with incomplete cleanup offers **Retry Stop**. Docker may briefly list an exited worker while removing it. Aperture waits for confirmation before releasing the profile. If the worker remains or Docker cannot confirm its state, check Docker and retry Stop. An ownership mismatch requires inspection before retrying. A cleanly stopped session leaves Attention.

To receive notifications, open the packaged macOS Aperture app, then choose **Settings → Attention notifications → Turn on notifications**. Settings shows whether permission is allowed. If macOS previously denied it, enable Aperture in system notification settings and choose **Refresh permission**. Evaluation groups never notify. An item can notify again after leaving and re-entering attention. Polling runs only with permission allowed and Aperture unfocused; several arrivals produce one notification. Click it to focus Aperture on the inbox item. Command-line development builds and the served interface show notifications unavailable.

## External control

Use external control when your program needs Playwright or Puppeteer against an existing browser identity.

1. Start the saved profile and obtain its session ID.
2. Release human control if a person holds the session. Use an admin connection to run `aperture cli attach SESSION --request-id ID`.
3. Keep the returned ticket and URLs private. Connect within 60 seconds using the [documented client options](API.md#external-control).
4. Work in the existing browser context. Aperture's mediated commands pause while the reservation or connection is active.
5. Choose **Detach** in the Browser desk, run `aperture cli detach SESSION`, or disconnect the client.
6. Inspect the resulting attention state before resuming. Runs remain paused, and uncertain effects need separate verification or reconciliation.

The Browser desk displays the external owner, connection state and any prior attention reason. Human Stop and takeover remain available. Takeover ends external control into attention so you can inspect before resuming input; it does not immediately grant human input. Detach restores the prior reason alongside `external_control_ended`. An unused ticket expires into attention after 60 seconds. Every admitted connection leaves an uncertain **External control** history operation when it ends. Its separate Attention item remains after resume; reconcile it only after inspecting the external work.

The [external-client qualification guide](../tests/external/README.md) covers Playwright 1.63.0 and Puppeteer Core 25.13.0. See [validation](VALIDATION.md) for the scope tested on each candidate. CDP has reduced fidelity compared with Playwright's own protocol. Raw external work does not carry Aperture's mediated scope or outcome guarantees. Download settings, browser termination, extra contexts and profile identity overrides are refused. Register your own dialog handler. Downloads remain Aperture artifacts available through `session.downloads`; the external client receives no download file or download events under this contract. The written tests exercise a download on `/lab`. Existing recording continues, and buffered diagnostics and saved artifacts remain readable.

## Check current support

These instructions describe implemented controls and command behavior. The [support matrix](SUPPORT.md) and dated acceptance records own execution evidence. Visible-window behavior (including native Show window preservation and manual live screencast interaction), packaged notifications, and the external Playwright/Puppeteer client matrix retain their recorded qualification gates. The built-in capability-based challenge solver handles recognized visible click, slider and passive verification surfaces locally and exposes `Session.challenge`; external CAPTCHA providers remain backlog-only, and manual attention and resume remain available. Image-grid solving can opt into a BYOK multimodal LLM with private key environment/file configuration; the configured endpoint receives viewport screenshots only for recognized challenge tasks.
