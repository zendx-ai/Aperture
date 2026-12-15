# ADR 0007: Control-plane hardenings, same-class hardware coherence, and behavioral simulation

Status: accepted
Date: 2026-12-15

## Context

Even when Chromium's TLS fingerprint (BoringSSL) and core Canvas/WebGL pixels match the declared version, automation and control-plane tells still betray browser sessions:
1. Launching with `--remote-debugging-port=0` or `--headless` enables Chromium's `AutomationControlled` runtime feature, exposing `navigator.webdriver = true`. Conversely, passing `--disable-blink-features=AutomationControlled` in headed mode triggers Chrome's unsupported-flag infobar, shrinking `innerHeight` and leaking visible automation banners.
2. Geometry measurement (`measureGeometry`), data extraction (`Extract`), post-resume `verifyIdentity` checks on pages/iframes, and Rod's JavaScript `history.back()`/`location.reload()` helpers executed in the main page world where page scripts could hook `Intl`, `JSON`, `History.prototype`, or `innerWidth` and cause false identity/launch failures.
3. Identity inspection previously misreported the Linux worker's Canvas configuration as seeded variation even though `docker/entrypoint.sh` sets `--disable-spoofing=canvas`.
4. Users asked for two opt-in mitigations beyond host defaults: a **Same-class hardware coherence** option (`hardwareMode: "same-class"`) and a **Human persona** behavioral option (`behaviorMode: "human"`).

This architectural boundary reflects joint engineering consultations with Claude Opus 5.5 (`claude-opus-5-5`, ultrathink) and GPT-6.3 Astra (`gpt-6.3-astra`, xhigh), preserving [ADR 0002](0002-native-canvas-rendering.md) and [ADR 0004](0004-cross-platform-engine-receipts.md)'s pinned Chromium 150 rendering artifacts without silent C++ binary drift.

## Decision

1. **Control-plane and launch hardenings (always on):**
   - Headless native launches (`DisplayHeadless`) retain `--remote-debugging-port=0` with `--disable-blink-features=AutomationControlled` (no headed infobar exists), while headed native launches (`window`, `background`) reserve a non-zero ephemeral loopback port before launch (failing if reservation errors and retrying up to three times on pre-launch listener collisions with `l.PID() <= 1`) without `--disable-blink-features`, clearing `navigator.webdriver` without infobar distortion.
   - `measureGeometry` runs in `aperture-observation` with dialog interruption (`dialog_open`); `Extract` runs in `aperture-observation` with scope/origin checks, `currentDocument`, revision verification, and dialog interruption; `verifyIdentity` (`page` and `iframe` targets) validates timezone, locale, and configured same-class `hardwareConcurrency` inside `aperture-observation` via `Page.getFrameTree` + `Page.createIsolatedWorld` (no main-world fallback), while dedicated/shared workers attempt pre-resume verification with a 500 ms budget falling back to post-resume verification (preserving Chrome's shared service-worker resume order).
   - `back`, `forward`, and `reload` dispatch directly through CDP (`Page.getNavigationHistory`, pre-dispatch `allowsURL` scope check, `Page.navigateToHistoryEntry`, `Page.reload{loaderId}`) with dialog interruption, awaiting session-scoped top-frame or owned-frame commits matched against the requested history entry ID (and BFCache restores), distinguishing pending or unrelated same-document navigations.
   - `Profile` Canvas status uses one shared truth-in-identity descriptor reporting `Disabled on Linux worker (--disable-spoofing=canvas)` for `fingerprint`, `Seeded text variation (<seed>)` for `native-fingerprint`, and `Host default` for `chromium`.

2. **Opt-in Same-Class Hardware Coherence (`hardwareMode: "native" | "same-class"`, default `"native"`):**
   - Supported on native engines (`chromium`, `native-fingerprint`; rejected on `fingerprint` whose Linux worker container uses a fixed preset): Chromium receives `Emulation.setHardwareConcurrencyOverride` set deterministically from common desktop core buckets bounded to `[minArchCores, runtime.NumCPU()]` (with a macOS Apple Silicon floor of 8 and standard 4-core floor when available, preventing SharedArrayBuffer/worker saturation or Apple-GPU contradictions), and headless launches choose a seeded OS-matched desktop display bucket (`Source: "same-class"` — HiDPI/menu bar on `darwin`, taskbar buckets on `windows`, desktop buckets on `linux`) large enough for the requested viewport. Worker override failures and live CPU mismatches surface explicitly as identity coverage gaps and `IdentityReport.hardwareCoherence` warnings rather than reporting `Aligned`.
   - Hardware remains strictly same-class: cross-OS/cross-GPU spoofing, audio noise, and fabricated WebGL shader/precision strings are explicitly rejected because GPU raster timing, shader precision, compute latency, and system font metrics contradict lied labels.

3. **Opt-in Human Behavioral Simulation (`behaviorMode: "standard" | "human"`, default `"standard"`):**
   - When `"human"` is paired with `interaction: "natural"`, input uses a seeded per-profile **MotorPersona** (`motorPersona`): viewport-edge cursor initialization (never starting/scrolling from `(0,0)`), true element Fitts width, asymmetric minimum-jerk curves (`t^gamma`), bounded long-range overshoot + corrective sub-movement, 8–12 Hz decaying micro-tremor, click-hold micro-drift, engine-platform-aware trackpad momentum vs discrete vertical `~100px` wheel notches (capped at 16 notches), alternate-hand 2-key rollover, IME composition (`Input.imeSetComposition` with pre-commit focus/document revalidation and commit via `Input.insertText`) for non-ASCII clusters, and deadline-/field-safety-gated adjacent QWERTY typos (plain text inputs/textareas only with collapsed selection; verifying character acceptance before Backspace and exact restoration afterward across both `type` and `fill`). Default `standard` natural pacing and `instant` paths remain unchanged.

## Consequences

- Cross-layer detection vectors rooted in main-world script hooks, `navigator.webdriver = true`, `Fetch.enable` latency (addressed by the amended [ADR 0006](0006-native-proxy-credential-relay.md) worker relay), headless host monitor fingerprinting, and symmetric `(0,0)` pointer kinematics are substantially reduced while keeping `"native"` / `"standard"` / `"instant"` defaults backward-compatible.
- Known physical and server-side limits remain explicit in Diagnostics (`IdentityReport.hardwareCoherence`) and product contracts:
  - GPU silicon model (for example rare GPUs on desktop Mac hardware), WebGL shader math/fill-rate timing, audio graph timing, and installed system fonts remain shared across profiles on the same host (and Linux worker remains observable as Xvfb/SwiftShader).
  - CDP `Input.dispatchMouseEvent` waits on renderer acknowledgment (`getCoalescedEvents().length == 1`, zero pressure/contact geometry).
  - End-to-end TCP/TLS/WebRTC RTT physics against proxy hop latency, proxy exit OS/TCP signatures, and server-side account graphs (IP/ASN, payment/identity reuse, synchronized task timing across accounts) cannot be solved by browser-side spoofing; universal undetectability and account safety remain non-guarantees.

## Review provenance (2026-12-15)

- Design consultations before implementation: Claude Opus 5.5 (`claude-opus-5-5`, ultrathink) and GPT-6.3 Astra (`gpt-6.3-astra`, xhigh; two earlier Astra consultation runs closed mid-stream on provider events before the completed `xhigh` consultation).
- Post-implementation independent read-only ultra reviews: GPT-6.3 Astra (`gpt-6.3-astra`, `ultra`) and Claude Opus 5.5 (`claude-opus-5-5`, `ultrathink`), followed by targeted fixes verified across unit, relay, Docker worker, and live headless Chromium suites.
