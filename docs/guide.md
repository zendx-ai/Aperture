# Complete a local practice workflow

Use this guide to learn Aperture without an external account. The practice site contains five synthetic records and a local note form. You will collect and export records, review a write, verify its receipt and restore saved browser state.

First complete [installation and launch](../README.md#run-locally). The examples use the default `http://127.0.0.1:4318`. Screenshots were captured in an isolated workspace on port 4328; use the address of your own running workspace. [Capture provenance](assets/README.md) records the version and environment.

## 1. Start a saved profile

Choose **Practice workspace** in the sidebar. Aperture creates a persistent practice Profile and starts a native Chromium Session at `/lab`.

Check the selected profile, engine label and **You have control** status before acting. The desktop window is the trusted interface; the live preview shows a separate browser process. A saved profile retains website state after its session stops. Saved profiles are always persistent and have no mode selector. **Quick session** discards its browser data when you choose **Stop** and cleanup succeeds. While it runs, choose **Save as profile**, enter a name and choose **Save profile** to retain that identity and its browser data after Stop.

Commands disable controls for the affected identity while they run. You can edit another inactive profile and close the profile editor during a save; closing does not cancel the request. After 30 seconds, the pending control shows **Still working** and continues waiting for the command. Reads and polls may time out. If a command response is lost, its outcome is unknown. For commands with a request ID, retry the same action to check it; for other commands, check Activity before retrying. A definite success or error ends that intent, so another attempt dispatches with a new request ID.

If a session fails, its saved failure reason appears on the profile and in the browser desk. Deleting the selected profile or stopping an unsaved Quick session selects the next retained profile, or shows the normal empty workspace.

![A saved practice profile running in native Chromium, with human control and identity details](assets/practice-session.jpg)

If the engine is unavailable, follow [browser setup troubleshooting](TROUBLESHOOTING.md). Keep the native engine selected for this first walkthrough; the fingerprint worker has separate setup and validation requirements.

The Browser desk offers **Show window** for a native window or background session. It activates the window and rechecks its content size. A headless session offers **Reopen in a window** instead. Review the confirmation: open pages and unsaved form input may be lost. Reopen keeps the same profile, including an unsaved Quick session, and gives you control of a new session. Finish a controlling Run and resolve cleanup before reopening.

Agents default to headless. Native background is an explicit option that leaves Aperture-created windows behind your work; page-created popups may bring Chrome forward. The Linux worker's window lives inside Xvfb and is available through the workspace preview, without a native Show action.

The Identity inspector lists display, context coverage and any identity gaps, plus requested and observed viewport, screen size and DPR. An unverified viewport includes its reason. A service-worker gap appears only when a service worker's configuration or verification fails. Workspace polling refreshes context gaps and measured geometry. Aperture preserves maximized, fullscreen and manually resized windows and reports their geometry as unverified with reason `user_window_state`. The [command reference](reference/commands.md#display-identity-and-geometry) explains these limits.

Activity and Collections refresh their loaded pages when their summaries change, using at most 500 rows per request. Settled outcomes and changed records update across every loaded page. Unchanged collection summaries do not trigger repeated record reads. Recording artifacts show the number of skipped frames when captures failed.

## 2. Transfer control deliberately

Choose **Release control**. The session becomes **Available to agents**. An agent may now acquire a Lease. Choose **Take control** to return control to yourself.

A takeover revokes the old agent grant and cancels mediated input. The agent must acquire a fresh grant after you release control again. Observations and collections remain readable without an input grant. [Control diagrams](diagrams/control-and-recovery.md#controller-and-lease-lifetime) explain the transitions.

The current session also offers **Input pacing**: Fast, Natural or Use website rules. A temporary choice belongs to the current control grant and resets when control changes. Follow [Input pacing](NATURAL_INPUT.md) for saved website rules and precedence. Older saved profiles, including those in these captures, can retain Natural even though a fresh workspace now starts with Fast.

## 3. Collect and export the five records

Open the **Collect** inspector tab. Keep the CSS selector as `article`. Set **Collection name** to `Practice research` and **Query or research note** to `Local documentation walkthrough`. Choose **Collect records**.

Expect **5 saved records** and a **Partial** boundary. This means the collector captured visible matching content; it did not traverse pagination or prove complete website coverage. The query and source remain beside each saved record.

Open **Collections**, select the collection and choose **Export → JSON**. The export downloads and also appears in **Artifacts**. CSV and Markdown are available from the same menu. Stopping the browser does not delete the collection or its saved exports. Collections loads 100 records at a time. Choose **Load more** to continue; the count states how many of the saved records are shown. Newly captured records update the count and become available through Load more. Search matches collection names and their initial query; each loaded record still shows its first-capture query.

![Five saved practice records with their source, query and partial-coverage explanation](assets/practice-collection.jpg)

## 4. Fill a synthetic note

Return to **Browser** and select the practice profile. In **Inspect**, choose **Observe** to see the current page text and actionable elements.

The practice page's note form can be operated through the preview. For repeatable instructions, use the inspector's **Browser action** form. Select **Fill field**, supply the CSS selector and Text below, then choose **Run action** for each row. Wait for the action to finish before the next row.

| CSS selector | Text |
| --- | --- |
| `#post-title` | `Practice receipt 2` |
| `#post-content` | `Synthetic documentation practice.` |
| `#fault-mode` | `uncertain` |

For a select control, Fill uses the option value. Here `uncertain` selects **Commit, then lose the response**. Use a fresh unique title when repeating the exercise so old content cannot satisfy your new confirmation condition.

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
