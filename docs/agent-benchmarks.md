# Measure local browser-agent work

Start with a task the operator can verify. This benchmark checks captured fields, clicks, confirmation text, row contents and links. It runs entirely on loopback. A faster trial with incorrect results fails the benchmark.

## Reproduce a run

Use comparable Go builds on the same machine. The [benchmark script](../scripts/benchmark-browser.mjs) requires an absolute path to an Aperture CLI executable and the [project Node.js version](../README.md#prerequisites).

```sh
node scripts/benchmark-browser.mjs --baseline /absolute/old/aperture --smoke
node scripts/benchmark-browser.mjs --baseline /absolute/old/aperture --current /absolute/new/aperture --trials 15 > benchmark.json
```

- `--smoke` checks setup, one measured round and cleanup. Exclude smoke timings from performance comparisons.
- `--current` adds the second executable. `--trials` accepts 7–100 measured rounds per variant and defaults to seven.
- By default both sides use installed native Chrome. `--chromium /absolute/path` selects a compatible installed executable. For a separate `persona-chromium` run, use `--engine-export /absolute/export` in place of `--chromium`. The benchmark installs that source build into each disposable workspace and checks the engine family and capability.
- Every executable gets a fresh private data directory, an ephemeral loopback port, two owned headless sessions and an independent client. The optional external test adds a third session. The harness clears inherited Aperture settings. It uses real HTTP bearer authentication, a separate lease for each session, allowed origins and `omitState: true`.
- Setup, browser startup, native engine admission, warmup and cleanup are outside the timed samples. One warmup precedes the measured rounds. Sequential rounds reverse the order of the compared binaries. Checks run inside each measurement.
- Standard output contains JSON with binary and fixture digests, engine versions, load, sample order, raw successful durations, phases, ranges, medians, nearest-rank p95 and failures. A setup, warmup, measured or cleanup failure produces a nonzero exit. Cleanup targets only the benchmark sessions. A failed shutdown retains the private workspace for recovery.
- A complete two-binary run also includes `comparisons` for each workload. `currentFaster`, `baselineFaster` and `ties` count matching trials. `medianSavedMs` is the median of baseline time minus current time in each pair. Positive values favor the current build. Smoke checks and failed runs omit these comparisons.

### Compare agent reads and controls

```sh
node scripts/benchmark-browser.mjs --baseline /absolute/old/aperture --current /absolute/new/aperture --extended --trials 20 > shared.json
node scripts/benchmark-browser.mjs --baseline /absolute/new/aperture --live-rows --extended --external-reads --trials 20 > reads.json
```

- `--extended` adds two verified JavaScript reads and a 400-control refresh. Both binaries must support `session.evaluate`.
- `--live-rows` adds a ready-page read, a click followed by a fresh read, and a full navigation followed by a read. Both binaries must support [`session.rows`](reference/commands.md#rowquery). An unsupported command is a failure.
- `--external-reads` needs the locked `puppeteer-core` dependency. The benchmark attaches an exclusive client in a separate disposable session using the test service's own admin credential. The benchmark detaches and shuts down that service during cleanup. No connection tickets are included in the results.
- To compare the original Intel build with the [separate release configuration](../engine/BUILDING.md#configure-and-compile), supply both `--native-export /absolute/first` and `--current-native-export /absolute/second` alongside the two binaries. Use the same binary path twice to isolate the engine change. Check `engineBuild` in each variant. An omitted second export uses the first export for both.

Run smoke checks first. For measurements, let unrelated builds finish, alternate execution order, count failures, and check the spread across repeated runs. Keep each comparison on the same fixture. If the ranges overlap, inspect paired differences before claiming a speedup. Startup and Internet latency remain separate questions.

### Headless Chrome and large pages

For the `chromium` engine in headless mode, Aperture asks Chrome to turn off two desktop suggestion features (`ContextualCueing` and `GlicZeroStateSuggestions`) and per-link navigation prediction (`NavigationPredictor`). In macOS background mode, the same request applies only to regular Chrome. Chrome for Testing and custom executables keep their existing background settings.

On Chrome 159 the suggestions shared a second whole-page reader, and the predictor collected link metrics after layout. These features can add work to long pages even when no one is using a Chrome window. A site that benefits from predicted navigation may load differently. Chrome versions can also change which launch options they recognize.

Start regular Chrome in `window` mode to retain the usual settings for these features. Showing a running background window preserves its launch options. Background mode on other operating systems, `persona-chromium` and the Linux worker keep their own launch policies. The benchmark still requires the browser to load the complete document, run its scripts and return the expected visible results.

In the explicit macOS `background` mode, Aperture asks Chrome and `persona-chromium` to keep drawing covered windows with `--disable-backgrounding-occluded-windows`. A covered page can stay visible to page scripts and use more energy. Compare this mode separately from the headless default.

## Measure transfer and local resources

Use the [transfer benchmark](../scripts/benchmark-transfer.mjs) with a local Aperture binary. Its HTTP server and proxy accept only the synthetic loopback origin. The fixture contains an inventory page, a JSON response, an image, a script and audio. Each trial checks the rendered text and decoded data, reverses ordering between trials and verifies that a profile requiring a proxy refuses to launch without one.

```sh
app=/Applications/Aperture.app/Contents/MacOS/Aperture
node scripts/benchmark-transfer.mjs --binary "$app" --trials 3 --cache
node scripts/benchmark-resources.mjs --binary "$app" --reads 100
```

The transfer report separates uncompressed normal, negotiated normal and negotiated Minimal SSR page loads. With `--cache`, the script also reads the same public HTML and JSON twice as inert text and verifies that each second read uses zero proxy requests. The cache hit rate applies to those reads. Check the fixture body counts and Chromium transfer counts separately. Neither measures an external provider bill. The connection counters cover the fixture proxy only.

The [macOS resource study](../scripts/benchmark-resources.mjs) compares zero, one and three fresh headless sessions. Each phase checks the same local page, waits for settling, records idle samples and performs sequential workspace state reads. Server RSS excludes the Chromium processes. Native browser RSS and optional physical footprint have separate fields. The measurement includes browser helpers and excludes unrelated applications. Timing and CPU depend on host load.

For allocation measurements with 2,000 synthetic stored sessions and an active network diagnostics buffer, run the same benchmarks on both source revisions.

```sh
go test -p 1 -count=5 -run '^$' -bench '^Benchmark(DiagnosticTraffic|StateStoredSessions)$' -benchmem -benchtime=1s ./internal/browser ./internal/workspace
```

## Workloads

The HTML fixture lives in the script. The form has four text fields, a **Preview** button and a **Confirm locally** button. Both clicks update only the local DOM. The rows fixture has 30,000 synthetic records with distinct text and links.

| Workload | Timed and verified work |
| --- | --- |
| Interactive observation | Observe four empty fields and two buttons with `interactiveOnly: true` and `maxElements: 20`. Preparation navigation is excluded. |
| Full form turn | Navigate, fill four fields, click twice and verify each field and the exact final confirmation. Eight HTTP requests. |
| Batched form turn | The same seven actions in one `session.batch` request including the final observation. Verify the completed action count and the same result. |
| Guided form turn | Inspect the initial page, verify the preview and check final values and confirmation. Ten calls including navigation and the six input actions. |
| Large DOM extraction | `session.extract` with selector `.row`, limit two and expected count 30,000. Page the saved records and verify both texts, links and source URLs. Initial load is excluded. This measures a bounded sample. |

The [workload functions](../scripts/benchmark-reads.mjs) check every returned text and link, along with the full match count. The large document has 30,000 rows. A smaller interactive catalog replaces all 150 rows when the agent clicks **Next results**. Each call reads the live page.

| Optional workload | Timed and verified work |
| --- | --- |
| `replaceControls` | Prepare 400 controls outside the timer. Click the first by reference, observe the replacement list, check the selected value, and verify that all 400 names and references are fresh. |
| `evaluateBySelector`, `evaluateByClass` | Use isolated `session.evaluate` to read 100 text and link pairs. The first function uses a CSS selector. The second uses the browser's live class collection. Both include operation tracking and a private replay receipt. |
| `liveRows` | Read 100 visible items with a current lease and no collection write. Verify the next offset, provenance and clipping information. |
| `nextResults` | Start with a verified initial catalog outside the timer. Click **Next results** and check the first 100 replacement texts and links. |
| `navigateRows` | Navigate to the large document and check its first 100 visible items. Require a fresh request at the fixture server. Report navigation and read times separately. |
| `externalBySelector`, `externalByClass` | Run the same JavaScript functions through an attached Puppeteer page. These requests use exclusive external control. |

External control has its own authority and lifecycle. It does not carry the mediated command's per-call allowed-origin checks, operation receipt or replay guarantees. Use it only for a trusted client intentionally granted exclusive control. For ordinary agents, use `rows` for a live list, `collect` for saved research and `evaluate` for expressions that need JavaScript.

## Regular Chrome and Ego Lite on 2026-12-26

Both Aperture interfaces finished the guided form and the click-and-read task sooner in every paired round. Ego Lite had the lower median for a single read of an already loaded list. These results describe browser work on a local fixture. A remote site, model latency or a slow connection can dominate total time.

| Verified work | Rounds | Aperture HTTP | Aperture stdio MCP | Ego Lite Node |
| --- | ---: | ---: | ---: | ---: |
| Guided form | 30 | 218 / 335 | 215 / 253 | 407 / 527 |
| Click and read 100 changed records | 42 | 37.9 / 45.1 | 40.7 / 54.2 | 77.7 / 96.6 |
| Read 100 visible records on a ready page | 72 | 8.19 / 10.42 | 8.82 / 11.49 | 6.13 / 9.35 |

Values are median / nearest-rank p95 in milliseconds. All 432 measured samples passed. The MCP client kept a single stdio connection open. The HTTP client and MCP client each owned a separate private service and grant. Ego Lite used a page in a dedicated task space. Each run used two warmups and all six orders equally often. Both Aperture clients used the scoped row command for the two list tasks. The same fixture, engine versions, host and page checks as the earlier comparison below applied.

The tested development executable had SHA-256 prefix `cd2a5d2d7771df` and base revision `7e859d9`. The SHA-256 of its source manifest was `efa0a63f68a82741e2853b638d918ba07670c1eddd94850ee823fbe0cfb2bd14`, using the manifest method below. The executable rebuilt byte for byte.

### Earlier comparison by read method

This development comparison used the Aperture executable with SHA-256 prefix `c95c085a97fc2`, built from a working tree based on `7e859d9`. Rebuilding the measured inputs produced a byte-identical executable. The source manifest SHA-256 is `24994f7ac7333c1fb2b4915a8dd43014223283617312d8103d6848840f757a7c`. It covers 182 files from the 13 project packages listed by `go list -deps -json ./cmd/aperture`, including embedded resources, plus the module files in that count. Each line contains the file SHA-256, two spaces, the repository-relative path and a line feed. Lines are sorted by path. This measurement predates the single-window scheduling and later row-reader fixes.

On Intel macOS 15.7.5, Chrome 159.0.8154.113 ran headless under Aperture and Ego Lite 2.3.1 ran its Node page API in an owned tab. The controller used Node 26.15.1, Go 1.27.5 and `GOMAXPROCS=6`. The form and large-document digest prefix was `0d4a236d071ecb`. The catalog prefix was `68a3c4a5888701`.

These are paired local measurements through the client return, including checks. The four runs used two warmups, balanced execution orders and a fresh loopback fixture. All 848 measured samples passed. The regular benchmark above compares Aperture executables. The separate competitor run used the same HTML and values. It excluded client startup, speech, model decisions, and Internet latency. Each entry gives median and 95th percentile milliseconds. The last column counts rounds with lower Aperture latency.

| Task and Aperture interface | Aperture median / p95 | Ego Lite median / p95 | Faster rounds |
| --- | ---: | ---: | ---: |
| Guided form, HTTP | 198.3 / 257.2 | 399.0 / 461.5 | 32 of 32 |
| Click and check 100 new records, HTTP | 37.2 / 55.0 | 79.3 / 92.9 | 48 of 48 |
| Navigate to 30,000 rows and check 100 visible records, HTTP | 1,642 / 1,880 | 1,476 / 2,056 | 5 of 20 |
| Ready document, visible rows via `session.rows` | 8.27 / 13.14 | 5.64 / 8.59 | 4 of 72 |
| Ready document, CSS selector via `session.evaluate` | 16.25 / 31.18 | 7.17 / 13.94 | 2 of 72 |
| Ready document, class lookup via `session.evaluate` | 13.72 / 28.76 | 4.64 / 8.05 | 0 of 72 |
| Ready document, CSS selector via exclusive Puppeteer | 4.22 / 6.88 | 7.17 / 13.94 | 71 of 72 |
| Ready document, class lookup via exclusive Puppeteer | 2.17 / 3.79 | 4.64 / 8.05 | 71 of 72 |
| Ready document, visibility checks via exclusive Puppeteer | 3.12 / 4.49 | 5.64 / 8.59 | 72 of 72 |

Ego Lite used `goto`, `snapshot`, `fill` and `click` on the form. Its catalog used `click` followed by a class lookup. Both sides checked all 100 changed texts and links. The large document used the same 100 expected pairs for every method. The JavaScript comparisons used the same browser functions. The visible comparison required rendered rows and links with positive dimensions. Aperture’s scoped row command also filters protected controls and returns source and continuation data. Its JavaScript command stores a private replay receipt. The exclusive Puppeteer results apply only to an attached client.

Full navigation varied across runs. In a separate 18-round experiment with two Aperture configurations and Ego Lite, the optimized launch took 1,483 ms at the median, compared with 1,866 ms with link prediction enabled and 1,804 ms on Ego Lite. It beat each in 16 of 18 paired rounds. The two-product run in the table reversed that lead over Ego Lite. Use a fresh comparison for the browser build and page mix you intend to deploy.

## Earlier revision measurements on 2026-12-26

These results describe an intermediate development build, before the later startup, target verification and text clipping fixes. The baseline was `d3876581` (binary digest prefix `29b7655caa347`). The Windows and collection build had digest prefix `94a3c56e8e2b4`. Both used `go build -trimpath -ldflags '-s -w'` with Go 1.27.5 on Intel macOS 15.7.5. The shared host had 64 logical CPUs. The two Native Canvas binaries and the three-way comparison used `GOMAXPROCS=6`. Both regular Chrome binaries used the host default for the revision comparison. Other processes were active. The local form and row fixture digest prefix was `0d4a236d071ecb`.

Each cell gives median milliseconds with the minimum and maximum in parentheses. Each engine ran 15 rounds per binary. All 300 measured workload samples passed. No setup, warmup or cleanup failures occurred in these comparison runs.

| Workload | Chrome 159 baseline | Chrome 159 change | Native Canvas 150 baseline | Native Canvas 150 change |
| --- | ---: | ---: | ---: | ---: |
| Observe | 13.4 (10.5–22.5) | 14.2 (11.8–22.2) | 28.5 (23.7–40.6) | 28.8 (22.0–36.9) |
| Full form | 200.5 (175.8–289.6) | 197.9 (174.9–232.1) | 496.1 (448.3–607.7) | 488.2 (432.1–670.9) |
| Batched form | 167.8 (128.1–230.8) | 167.2 (131.6–211.0) | 450.0 (413.0–532.1) | 459.5 (389.9–625.4) |
| Guided form | 212.5 (182.5–305.7) | 222.9 (183.1–335.7) | 543.6 (511.0–684.0) | 572.8 (489.4–743.6) |
| Read and verify two of 30,000 rows | 183.1 (126.0–348.7) | 18.0 (13.0–29.1) | 1,153.5 (1,015.3–1,416.9) | 17.7 (13.3–25.6) |

The clearest gain is bounded extraction. A separate renderer probe on the same row fixture counted 30,000 bounding-box reads in the original script and four in the revised script, including link checks. Both returned two rows and two links. The revised loop stops after two usable records. CSS selector matching can still traverse the entire DOM. No conclusion about full-site throughput follows from a two-row sample. The form and observation ranges overlap between revisions.

## Earlier comparison with Ego Lite

A separate comparison ran the same guided form against a single local fixture in the installed Ego Lite 2.3.1 browser and both Aperture engines. It used a fresh task page in Ego Lite and owned headless sessions in Aperture. Each side navigated, observed, filled four values, previewed, checked the preview, confirmed and checked the final snapshot. All six execution orders ran three times after warmup. All 54 measured turns produced the expected values. API client startup, speech, planning time and external network latency were excluded.

| Browser path | Median | Range | Verified turns |
| --- | ---: | ---: | ---: |
| Aperture HTTP agent with regular Chrome 159.0.8154.113 | 219.9 ms | 181.2–314.9 ms | 18/18 |
| Ego Lite with its Node page API | 422.8 ms | 376.0–533.4 ms | 18/18 |
| Aperture HTTP agent with Native Canvas Privacy 150.0.7871.186 | 586.0 ms | 515.3–794.5 ms | 18/18 |

Regular Chrome was faster and the Native Canvas build was slower on this task. Native Canvas navigation alone took 256 ms at the median, compared with 53 ms on regular Chrome and 110 ms on Ego Lite. A separate diagnostic run attributed most of the Native Canvas navigation time to the browser navigation request and reading the committed frame tree. The two Chromium builds differ in version and build configuration. These numbers cannot isolate the cost of a privacy feature. The external comparison used each product’s usual interface and is separate from the two-binary benchmark above.

Use the [agent guide](agents-setup.md) to choose a transport. Batch steps only when it is safe to proceed without reading intermediate results. Recheck performance on representative, authorized sites and devices before setting a service target. Timing results do not qualify browser identity, microphone accuracy or production release readiness. The later preview and cold-start fixes are outside these measured binaries.
