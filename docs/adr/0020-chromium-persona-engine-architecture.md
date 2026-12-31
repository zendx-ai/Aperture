# ADR 0020: Chromium-only multi-engine persona architecture

Status: accepted
Date: 2026-12-30

## Context

Aperture combines a local agent-first browser control plane (scoped HTTP/CLI/MCP, lease fencing, Proposals/Receipts, durable Tasks/Runs, Observation v2, Page Loading/Overrides, Public Read Cache, `proxyrelay`, built-in challenge solver with BYOK multimodal fallback, `stealthAudit`, `human` motor persona and `naturalRhythm`, Windows/Voice, live previews/WebM recording, Checkpoints, portable archives, and exclusive external CDP attachment) with three frozen Chromium engine options: `chromium`, `fingerprint`, and `native-fingerprint`.

To close the remaining fingerprint-spoofing and multi-account gaps against dedicated stealth Chromium builds and commercial antidetect browsers without losing any existing Aperture feature or introducing a second browser automation protocol, Aperture needs a unified Chromium-family engine registry, a single-writer identity ownership boundary, a private engine-neutral persona system, and fail-closed persistence across all engines.

## Decision

1. **Chromium-only (100% CDP, no Gecko/Firefox).**
   - Every Aperture engine speaks Chrome DevTools Protocol (CDP), preserving full reuse of the coordinator, Observation v2, Page Loading/Overrides, Public Read Cache ([ADR 0019](0019-public-read-cache.md)), live `Page.startScreencast`, `proxyrelay`, challenge solver, raw `ExtraInfo` headers, and exclusive external Playwright/Puppeteer CDP attachment.
   - No Gecko/Firefox runtime or Juggler/WebDriver BiDi protocol client is planned.

2. **Freeze existing `EngineKind` values and add two new Chromium-family kinds.**
   - Frozen: `chromium` (regular native Chrome), `fingerprint` (legacy Linux Docker worker, Canvas spoofing disabled), `native-fingerprint` (Intel macOS source-built Canvas text variation, [ADR 0002](0002-native-canvas-rendering.md)).
   - New: `persona-chromium` (owned C++ stealth Chromium admitting audited BSD-3-Clause Clearcote patches + Aperture's draw-time Canvas invariant + owned `Input.dispatchMouseMoveBatch` coalescing patch) and `android-device` (real physical Android Chrome over ADB + CDP).
   - Engine rules, display modes, keychain modes, proxy schemes, checkpoint layouts, capability layers (`declared`, `available`, `qualified`, `effective`), and `FieldOwner` mappings live in a single table (`internal/domain/engine_registry.go`). `EngineStatus.Capabilities` stays wire-compatible alongside the typed `CapabilityMatrix`.

3. **Enforce single-writer identity ownership (`FieldOwner`).**
   - Every identity field (`ua`, `client_hints`, `platform`, `timezone`, `locale`, `geolocation`, `hardware_concurrency`, `screen_metrics`, `webrtc`) is owned by either `controller` or `engine`.
   - On `chromium`, `native-fingerprint`, and `fingerprint`, the controller retains ownership (preserving existing behavior).
   - On `persona-chromium`, the C++ engine owns every identity field except `locale`, which the controller sets because Chromium ignores `--lang` on macOS; `coordinator_transport.go` and `targetSession.send` fail closed with `ENGINE_FIELD_OWNERSHIP_CONFLICT` if any caller attempts a conflicting `Emulation.*` or `Network.setUserAgentOverride` override. When the controller owns zero identity fields and neither `PageLoading` nor capture rules require pausing, targets do not pause at startup and report `coverage: "engine-native"`.
   - On `android-device`, the real mobile Chrome owns `ua`, `client_hints`, `platform`, `hardware_concurrency`, and `screen_metrics`.

4. **Private engine-neutral Persona system (`internal/persona/`).**
   - Private `PersonaDocument` files live under `<dataDir>/personas/<id>/<rev>.json` (directories `0700`, files `0600`) with canonical SHA-256 digests; public workspace state exposes only compact `PersonaSummary` values and reuse counts.
   - `PersonaPolicy` selects explicit `Class` (`host-native | host-same-class | cross-os | mobile-emulated | mobile-device`), `NoiseScope` (`off | profile | site` — `profile` is default for logged-in accounts because per-site farbling exposes cross-site hash mutation to shared anti-fraud iframes; `site` is opt-in for logged-out research), and `GPUPolicy` (`host | persona-string | bridge`).
   - `persona lint` blocks impossible combinations (e.g., claimed browser major != engine binary major, Widevine claimed on unbundled Chromium, mobile donor on desktop qualified tier, unconfigured bridge URL).
   - `CompileChromium` emits deterministic launch switches and gzip+base64 `--fingerprint-profile` payloads, fabricating `--webrtc-ip` only from a verified static exit IP (never on rotating or unverified proxies). Workspace `Settings.GPUBridge` is the canonical GPU bridge endpoint and encrypted-token owner; `PersonaPolicy.BridgeURL` acts only as a fallback URL when workspace settings omit one, and `browser.BuildGPUBridgeSwitches` is the sole emitter of `--canvas-bridge-*` flags.
   - Changing `Persona` digest/class/noise/gpu or `Seed` on a profile with existing browser state requires explicit confirmation, takes an automatic safety checkpoint, and bumps `UpdatedAt`.
   - Portable archives fail closed on unknown engine kinds (removing the silent fallback to `chromium`) and bundle the profile's private persona document when present.
   - Run execution digest v3 binds `Persona` and `DeviceID` while keeping v1 and v2 verification unchanged.

5. **Native media blocking without unnecessary `Fetch.enable` latency.**
   - On `persona-chromium`, when `PageLoading` only blocks images without placeholders, custom URL rules, or response overrides, image blocking uses Chromium's native content-setting preferences instead of CDP `Fetch.enable`. Active request interception is reported truthfully by `stealthAudit`.

6. **Licensing and attribution boundaries.**
   - Aperture's Go/React workspace remains under `LicenseRef-MITNC-1.0`.
   - Chromium, admitted Clearcote patches, and Aperture-owned C++ engine patches remain under `BSD-3-Clause` with preserved copyright notices under `engine/licenses/`.
   - CloakBrowser binaries and flags are excluded (`BINARY-LICENSE.md` restricts redistribution, reverse engineering, and API/MCP embedding).

## Consequences

- Existing `chromium`, `fingerprint`, and `native-fingerprint` profiles keep their exact persisted identifiers, `v1` `.aperture-engine.json` policies, and Run digest `v1`/`v2` compatibility without silent migration.
- All existing Aperture features (built-in challenge solver + BYOK vision, `stealthAudit`, `human` motor persona, `naturalRhythm`, leases/takeover, Proposals/Receipts, Tasks/Runs, Observation v2, Page Loading/Overrides, Public Read Cache, `proxyrelay`, Windows/Voice, Screencast/WebM, Checkpoints, Archives, Warm Cloning, External CDP) stay active and structurally compatible with `persona-chromium` and `android-device`.
- `persona-chromium` and `android-device` report `available: false` honestly until their respective compiled engine binaries or authorized ADB devices are installed/connected.
- Universal undetectability, account safety, and exactly-once third-party writes remain non-guarantees.

## Implementation status

| Wave | Scope | Status |
| --- | --- | --- |
| Wave 1 | Unified 5-engine Chromium-only registry, `FieldOwner` send guard, fail-closed archives + persona round-trip, Run digest v3, native image blocking, `internal/persona/`, Capture Kit, Stealth Audit v2, API/CLI/MCP/UI wiring | Completed and verified |
| Wave 2 | `persona-chromium` schema-v3 receipts/installer/pinning, `Input.dispatchMouseMoveBatch` coalescing + fallback, `engine/persona-chromium/` (`ADMISSION.json` 41 entries, owned zero-fuzz patches `230`, `240` & `250`, `export-persona.py`), Tier-1 `engine/tests/coherence.mjs` gate | Completed and verified (target-OS binary builds remain host-compiled) |
| Wave 3 | Managed extensions (`extension.*`, SHA-256 verification, WAR warnings, Run digest v3, read-only `aperture_list_extensions`), semantic staggered synchronizer (`sync.*`), `storageState` cookies/CHIPS/`localStorage` + `warmup.recipe`, RRULE scheduled runs (`schedule.*`) | Implemented |
| Wave 4 | `android-device` ADB+CDP backend (`device.*`, exclusive 1:1 device binding, no `pm clear`), opt-in self-hosted GPU bridge (`--canvas-bridge-url`, encrypted token, `fallback=block`) | Implemented (requires physical ADB device / bridge server for live runtime) |

## Consultation provenance

- **GPT-6.3 Astra** (`codex` / `gpt-6.3-astra`, `reasoningEffort: ultra`): Completed read-only architecture consultation covering runtime boundary seams, persistence/archive/digest/ownership hazards, [ADR 0004](0004-cross-platform-engine-receipts.md) receipt extensions, Android device lifecycle, and licensing boundaries. Declined anti-detection/fingerprint-spoofing/challenge-bypass design.
- **Claude Opus 5.5** (`antigravity` / `claude-opus-5-5`, `thought_level: high`): Completed full read-only design consultation covering unified engine registry, private persona store/lint/compiler, `FieldOwner` send guard, per-profile vs per-site noise invariants, GPU/bridge policies, Chromium patch admission rules, CDP input coalescing, and licensing/maintenance budgets.
- Direct source verification confirmed all referenced repository paths, line numbers, and Clearcote patch contracts against commit `b7648a0` and the working tree.
