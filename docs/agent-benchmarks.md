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
- By default both sides use installed native Chrome. `--chromium /absolute/path` selects a compatible installed executable. For a separate Native Canvas run, use `--native-export /absolute/export` in place of `--chromium`. The benchmark installs that source build into each disposable workspace and checks the engine family and capability.
- Every executable gets a fresh private data directory, an ephemeral loopback port, two owned headless sessions and an independent client. The harness clears inherited Aperture settings. It uses real HTTP bearer authentication, a separate lease for each session, allowed origins and `omitState: true`.
- Setup, browser startup, native engine admission, warmup and cleanup are outside the timed samples. One warmup precedes the measured rounds. Sequential rounds reverse the order of the compared binaries. Checks run inside each measurement.
- Standard output contains JSON with binary and fixture digests, engine versions, load, sample order, raw successful durations, phases, ranges and failures. A setup, warmup, measured or cleanup failure produces a nonzero exit. Cleanup targets only the benchmark sessions. A failed shutdown retains the private workspace for recovery.

## Workloads

The HTML fixture lives in the script. The form has four text fields, a **Preview** button and a **Confirm locally** button. Both clicks update only the local DOM. The rows fixture has 30,000 synthetic records with distinct text and links.

| Workload | Timed and verified work |
| --- | --- |
| Interactive observation | Observe four empty fields and two buttons with `interactiveOnly: true` and `maxElements: 20`. Preparation navigation is excluded. |
| Full form turn | Navigate, fill four fields, click twice and verify each field and the exact final confirmation. Eight HTTP requests. |
| Batched form turn | The same seven actions in one `session.batch` request including the final observation. Verify the completed action count and the same result. |
| Guided form turn | Inspect the initial page, verify the preview and check final values and confirmation. Ten calls including navigation and the six input actions. |
| Large DOM extraction | `session.extract` with selector `.row`, limit two and expected count 30,000. Page the saved records and verify both texts, links and source URLs. Initial load is excluded. This measures a bounded sample. |

## Local measurements on 2026-12-26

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

## Comparison with Ego Lite

A separate comparison ran the same guided form against a single local fixture in the installed Ego Lite 2.3.1 browser and both Aperture engines. It used a fresh task page in Ego Lite and owned headless sessions in Aperture. Each side navigated, observed, filled four values, previewed, checked the preview, confirmed and checked the final snapshot. All six execution orders ran three times after warmup. All 54 measured turns produced the expected values. API client startup, speech, planning time and external network latency were excluded.

| Browser path | Median | Range | Verified turns |
| --- | ---: | ---: | ---: |
| Aperture HTTP agent with regular Chrome 159.0.8154.113 | 219.9 ms | 181.2–314.9 ms | 18/18 |
| Ego Lite with its Node page API | 422.8 ms | 376.0–533.4 ms | 18/18 |
| Aperture HTTP agent with Native Canvas Privacy 150.0.7871.186 | 586.0 ms | 515.3–794.5 ms | 18/18 |

Regular Chrome was faster and the Native Canvas build was slower on this task. Native Canvas navigation alone took 256 ms at the median, compared with 53 ms on regular Chrome and 110 ms on Ego Lite. A separate diagnostic run attributed most of the Native Canvas navigation time to the browser navigation request and reading the committed frame tree. The two Chromium builds differ in version and build configuration. These numbers cannot isolate the cost of a privacy feature. The external comparison used each product’s usual interface and is separate from the two-binary benchmark above.

Use the [agent guide](agents-setup.md) to choose a transport. Batch steps only when it is safe to proceed without reading intermediate results. Recheck performance on representative, authorized sites and devices before setting a service target. Timing results do not qualify browser identity, microphone accuracy or production release readiness. The later preview and cold-start fixes are outside these measured binaries.
