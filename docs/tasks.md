# Collect repeatable results

A Task saves a source, profile, field schema and collection limits. A Run executes one revision and saves records as it goes. Closing the Tasks view does not cancel the Run. Your selected Task and Run remain selected when you return during the same interface session. Use the Run's Pause or Cancel action when you need to stop work.

## Try the complete flow

1. Open **Tasks → Set up practice task**. Aperture creates a separate persistent profile and opens an editable configuration for local sample pages.
2. Enter a Task name and choose **Save task**. The configured source has five synthetic products across three pages. Its IDs and prices deliberately include leading and trailing zeroes.
3. Choose **Run task**. Review the pages, records and limitations. If a session holds the profile, the run queues. Choose **Review session** to inspect that browser. Stop it when your work there is saved. The queued run starts when the profile and a slot are available.
4. Review the records and choose **Accept as baseline**. If a Run is partial, read its limitations and explicitly acknowledge them first.
5. Choose **Repeat original configuration**, then **Compare with baseline**. Identical records should be unchanged. Export JSON or CSV to inspect the saved values outside Aperture.

**Run history** marks the accepted baseline and partial runs. In **Compare with baseline**, check the field values, then expand **Inspect values** for the record key and before-and-after data. **Artifacts** can find an export by its filename or a run name still present in the workspace summary.

![A second catalog run with five unchanged products, including Chinese and emoji, matching the accepted baseline](assets/catalog-comparison.jpg)

This proves the local collection path only. It does not qualify a third-party website, account or detector.

## Configure your source

Create a persistent profile first. Sign in using its browser when the source requires an account, then stop that Session to free the Profile for a Run. Saved website state remains in the Profile. A new Run queues while another Session reserves the same Profile. Then create a Task:

| Setting | Meaning |
| --- | --- |
| Source URL | The page where each fresh Run begins. |
| Allowed origins | Every HTTP(S) origin the Run may navigate to. Origins include scheme, host and non-default port; they contain no path. |
| Ready when visible | A CSS selector that shows the intended page is ready. |
| Ask for login when visible | A selector identifying a login or access screen that needs human attention. |
| Row selector | The repeated container selector or persistent `{selector, frames?, shadow?}` locator for one record. Legacy string selectors still load and convert to `{selector}` when saved. |
| Fields | Named values read within each row as visible text, input value or an attribute (with optional `shadow: "open"` inside the row). A blank field selector reads the row itself. |
| Stable key | One or more fields that identify the same record across pages and repeat Runs. Missing keys and conflicting duplicates remain visible. |
| Verified empty state | A selector proving the search returned no records. Zero rows alone is not evidence of a complete empty result. |
| Pagination | One page, next link, next button or load more. A missing or broken control must not silently become full-site completeness. |
| Limits | Time, pages, records, detail pages and bytes. The interface obtains defaults and maximums from the controller. Reaching a bound is reported. |

**Pick element** opens a trusted screenshot overlay from a human-controlled Session for this Profile so the target page never receives clicks. Click an element on the image, or Tab to the preview and use the arrow keys to position the crosshair. Hold Shift for fine adjustments. Press Enter to view ranked CSS candidates (test attributes first, non-generated IDs, labels/attributes, structural paths, auto-generated IDs last), match counts, and repeating `Row container` suggestions with relative field proposals. Choosing a candidate only updates the editor draft until you save the Task; candidates with non-unique counts (`0` or multiple on a single-target field) require confirmation, and invalid multi-match iframe steps cannot be confirmed.

To try **Preview open page**, open the saved task's profile in **Browser**, prepare the source and return to the editor. You can switch views without closing the draft. Preview reads the open page, without navigating, applying filters or saving a Run. It shows the count and up to three examples. New settings or a different document require a fresh preview. An agent needs the Session’s current control grant.

![Two catalog rows in the task preview with original product IDs, names and prices](assets/task-sample.jpg)

Try a search for a nonexistent product on the practice site. A visible empty-state marker produces **The source reported no matches**. A missing or changed selector cannot establish that the catalog is empty.

A Run rechecks the bound values after all edits and again after moving the pointer to Apply. It checks that the press location still belongs to the intended control. A changed field or displaced target stops the click. These reads are sequential, so a page can still change after the checks.

Values stay strings, including decimal values, Unicode, punctuation and whitespace. Trimming is explicit. A decimal field does not convert `0007.50` into a floating-point number. Source URL, capture time, page identity and revision accompany each record.

Expand a record's **Page source** to inspect its URL. Choose **Open in profile** to revisit it in the collecting identity, or **Copy link** to retain the address. A stopped profile offers **Start** first. Busy, attention, Run-owned, or externally controlled sessions explain why opening is unavailable. The trusted desktop interface does not navigate into collected website content.

## Use parameters, exact bindings and detail pages

Choose **Advanced JSON / import** to edit the full typed configuration. Export configuration saves a reusable JSON file. Importing JSON does not execute code; saving validates every field in the Workspace. The button labelled **Discard JSON changes** returns to the previous visual configuration.

- `parameters` maps names to exact strings.
- `source.queryBindings` maps URL query keys to parameter names.
- `source.expectedPathPrefix` explicitly permits a known source redirect path. By default the Run checks the requested path, so a same-origin login redirect cannot silently become the source.
- `source.ready` can check a site-specific account marker through its selector and `textIncludes`; `source.authAttention` identifies an authentication obstacle. Visible account text is evidence, not identity proof. A Task without an account marker has not established which website account is signed in.
- `source.bindings` assigns parameters, literal text or versioned saved values to selectors before collection. `source.applyFilter` identifies the filter control and optional readiness condition.
- `collection.detail` follows a configured link for one level of additional fields. Detail failures remain limitations in the result.
- `collection.next.ready` can declare readiness after a button or load-more action.
- `formats` selects JSON, CSV and/or Markdown exports.

For example, these fragments bind the same exact search string to a URL query and an input. Include only the mechanism your source uses:

```json
{
  "parameters": { "search": "台灯 19.90" },
  "source": {
    "url": "https://example.com/search",
    "queryBindings": { "q": "search" },
    "bindings": [
      { "selector": "input[name=q]", "value": { "kind": "parameter", "name": "search" } }
    ],
    "applyFilter": { "selector": "button[type=submit]" }
  }
}
```

This is a configuration fragment, not a complete Task or a supported-site claim. Keep passwords and session secrets in the private browser profile, not in task parameters. Record bindings include the record's content digest; file bindings include the staged file's digest and size. Readback verifies the field value, not that a website accepted a submission. Consequential writes still use the [Proposal workflow](reference/commands.md#request-ids-and-uncertain-outcomes).

## Keep response evidence

Use **Response evidence mode** in the Task editor if you have permission to retain public responses. It defaults to **Off**. Advanced JSON rejects duplicate object keys, including inside the capture policy. Preview never archives response bodies. Choose **Metadata only**, **Document bodies** or **All eligible public response bodies**, then save. **Run and archive evidence** approves that revision. **Repeat and archive evidence** approves the historical Run configuration.

The Run shows whether an archive was saved, skipped or failed. **Open offline** lets you read saved documents without loading the website. Expand **Response evidence details** for the artifact ID and missing-body counts. A saved report can contain zero bodies. The record count, completeness, acceptance and comparison still refer to the collection.

After a pause, takeover, cancellation or restart, resuming does not resume capture. The Run retains its committed records. A handoff after collection ends can skip the archive without asking you to visit the source again. If you pause while saving evidence, Resume finalizes the committed records without another navigation or export. The archive stays skipped. The next authorized attempt needs a new Run. Deleting a Run also deletes its automatic archive. See [evidence, approval and retention](response-evidence.md#save-evidence-with-a-task).

## Recover a Run

When a Run waits for attention, open its browser and choose **Take control** to resolve the stated obstacle. In the Browser attention banner, add a **Run recovery note** (required) and choose **Resume run** within its response window. The banner resumes the owning Run with its current epoch and attention ID. You can also resume from the Run details with a recovery note. The Attention navigation badge counts unresolved sessions, waiting Runs, proposals, and uncertain outcomes. A waiting Run and its session count once. Use the inbox to reach the owning Run or session. Aperture releases a Run-owned browser after its 10-minute hold expires; resuming then starts a replacement browser and re-establishes the configured source before work continues. Active processing time and human waiting time are shown separately. Expired authorization requires a fresh Run.

Pause and cancellation fence older work. Saved rows remain available. After a controller restart, inspect an interrupted Run before resuming. Link pagination can retain a next URL. Button and load-more workflows may restart from the source and deduplicate; the interface states this rather than promising restoration of arbitrary page memory.

Changing a Task creates a new revision. Existing Runs keep their original configuration. **Run task** uses the current saved revision; **Repeat original configuration** uses the selected Run's snapshot. If another client changes the Task, reload it before editing or starting again.

## Run transition fields

`status` records the Run lifecycle. `progress.stage` records the current execution phase while running and matches the settled pause or terminal status. `starting` and `waiting-for-profile` describe worker startup and a queued retry.

| Transition | Saved fields |
| --- | --- |
| Pause or cancel requested | `pausing` or `cancelling` and the matching stage. `finishedAt` is cleared and output is partial. The request is saved before browser work drains. |
| Pause or human attention settled | `paused` or `waiting-human`, the matching stage and a new `suspendedAt`. `finishedAt` is cleared. Existing attention history remains; a new request receives a new attention ID and deadline. |
| Terminal outcome | `completed`, `cancelled`, `failed` or `uncertain`, with the matching stage and `finishedAt`. `suspendedAt` and `clocks.activeStartedAt` are cleared. Output is partial unless clean `source_exhausted` evidence satisfies the completeness checks. |
| Explicit resume | A new epoch, `queued` status and stage, with stop reason, error, finish and suspension fields cleared. Saved-output completeness and rows are retained. A resolved attention retains its human note and identity. |

Transitions outside the owning worker increment `epoch` once to reject stale callbacks. Worker outcomes and drain finishers retain the current epoch. Active time is charged before an epoch changes, then `clocks.activeStartedAt` is cleared when execution stops. A restart retains the existing bounded reservation for an interrupted browser step.

`clocks.humanWaitMs` charges an unresolved attention interval once when the interval ends, through the earlier of the end time and its deadline. Negative intervals charge zero. Reads project an open interval without persisting it. Expiry produces `failed` with `authority_expired` or `attention_expired`; it does not create a human resolution. `cleanupPending` reports unfinished browser cleanup independently of a terminal Run outcome.

## Manage a saved Task

Use **Edit** to create a new saved revision. **Archive** prevents new starts without removing saved Runs or changing active snapshots. **Restore task** makes it available again. Archiving does not cancel work; use the Run's Pause or Cancel control. Task archiving is separate from profile Trash.

The editor offers **Input pacing**: Use website and profile rules, Fast, or Paced. Paced uses Natural input. The Run captures this configuration. Follow [Input pacing](NATURAL_INPUT.md) for temporary choices and persistent rules.

## Interpret results

Check **Custom page loading** in the Run details when a site depends on scripts or media. Changing [page loading rules](page-loading.md) can change which records appear. Aperture refuses a baseline comparison when the two Runs used different policies. Repeat with the same settings or review and accept a new baseline. A queued Run that encounters a changed profile stops for review.

`complete-within-scope` refers to the configured collection and its observable stopping condition. It does not mean every record on a website. Partial, unknown, missing, conflicting and truncated data remain explicit. CSV escapes spreadsheet formula prefixes; JSON is the best format for preserving exact values and full evidence.

Comparison uses stable keys and compatible scope. A record absent from a partial or changed search is **not observed**, not removed. Accepting partial results records your review; it does not erase their limitations. A later edit to selectors or parameters can make a baseline incompatible.

Both Runs must be complete within compatible captured scope before the comparison reports a removal. That means absence from the later captured result, not proof that the website deleted the record. A changing list can move records between pages without the browser detecting every omission. Preserve that limitation when interpreting or sharing comparisons.

Run details separate **Records**, **Activity**, and **Compare with baseline**. Inspect limitations and captured configuration alongside progress. **Export saved progress** exports acknowledged rows before completion. It does not wait for new rows or establish completeness. Saved exports remain available with the Run and in Artifacts.

Outputs are paged. Continue using the returned cursor to read more; do not interpret one page as the full result. Data remains in the private workspace until explicitly managed. There is no hidden “keep only the last N Runs” deletion policy.

## Use your agent

For a Task with capture, first review the saved policy with `aperture cli task TASK_ID`. An administrator can use `aperture cli run TASK_ID --capture-revision N` or `aperture cli repeat RUN_ID --capture-revision N`. Use the Task revision for start and the original Run’s revision for repeat. The equivalent HTTP and MCP field is `captureRevision`. Omit it for ordinary Tasks.

The CLI and MCP share the same controller. See [command reference](reference/commands.md) for exact shapes and [Connections](API.md) for scoped tokens.

```sh
npm run cli -- task-defaults
npm run cli -- tasks
npm run cli -- run TASK_ID
npm run cli -- run-status RUN_ID
npm run cli -- records RUN_ID
npm run cli -- events RUN_ID
npm run cli -- run-export RUN_ID json
```

Replace IDs with values returned by the service. Adapters generate request IDs for Task/Run mutations when absent. If a response is lost, the error includes the ID: use the raw `command` interface with the identical command and that ID. The UI retains a mutation's ID for an identical retry while its outcome is unknown, including a lost response, timeout or **Still working** reply. After a definite success or error, the next attempt uses a fresh ID. No client should blindly repeat an uncertain website write.
