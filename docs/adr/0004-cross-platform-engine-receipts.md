# ADR 0004: Platform artifacts preserve identity and qualification bounds

Status: accepted
Date: 2026-10-04

## Context

The owned native Canvas engine has a strict schema-v1 receipt and verified Intel macOS build/rendering evidence. Its source and patch pins, complete app manifest, saved profile pins and actual host graphics form one bounded contract. Extending the engine to other OS/architecture targets by loosening this contract would risk selecting the wrong binary or implying that the Intel rendering results qualify another host.

The available machine is an Intel Mac. Chromium supports an arm64 Mac cross-build; Linux can be exercised in a local amd64 guest. Windows Chromium cross-builds require a separately prepared Microsoft toolchain that is unavailable. Neither compilation nor a Wails controller cross-build supplies target browser runtime, native GPU or installation evidence. Additional hardware is outside the current instruction. [Platform research](../../.scratch/universal-engine/research/platform-builds.md) records the first-party constraints.

## Decision

- Retain schema-v1 Intel receipts, published pins/input identity and installed artifact bytes unchanged. Keep their existing platform/digest/layout checks strict. Add schema-v2 platform-artifact verification beside the v1 path for new platform candidates.
- Bind each new artifact's exact OS/architecture, layout, source/patch/platform-input identity and complete manifest. Verify the actual binary architecture and current host before installation or launch. Build-host candidate inspection/export remains possible without granting local launch eligibility.
- V2 adds a recipe-byte hash and an immutable build identity derived from the ordered receipt core fields. Store new platform defaults separately as `current.<platform>` while preserving Intel v1's `current` and existing plain-hex profile pins. This avoids changing legacy identity to accommodate new layouts.
- Preserve immutable installed builds and profile-specific engine pins under private storage. Wrong-host, missing or invalid pins fail explicitly and preserve state; selecting another build or regular Chrome requires an explicit recovery/change. Never silently migrate a profile identity or keychain mode.
- Treat integrity/provenance, compilation, runtime/rendering and distribution qualification as separate facts. Keep dated candidate-specific qualification reports outside immutable receipt bytes. A verified artifact remains experimental until the relevant runtime/release checks actually pass.
- Treat a self-consistent v2 receipt as local integrity plus declared recipe identity. Its hashes alone do not authenticate who built the bytes. Review complete input and GN-argument pins before installation; require a separately trusted manifest digest or signature for distribution provenance. Recognized Linux/Windows layouts cannot become installed reviewed engines until they have pinned recipes.
- Prefer maintained regular Chrome for new profiles. The owned Canvas engine is explicitly selected and exposes the actual engine/platform/graphics capabilities. Locale, timezone and seed configuration do not fabricate another OS/GPU.
- Use the Intel Mac for separate Mac arm64 cross-build/static checks and local Linux guest work. Report missing Windows SDK and native platform hardware as explicit gates. A future universal Mac app must merge complete same-version apps with upstream tooling and retain separate native acceptance for both slices.

## Consequences

Receipt evolution does not invalidate existing installed Intel builds or let new candidates inherit their runtime acceptance. Platform recipe/exporter maintenance grows, but exact artifact identity and failed-install preservation remain one shared contract. Native Apple Silicon/Linux/Windows, clean installation, signing/notarization and redistribution acceptance require their own evidence when prerequisites become available.

This extends [ADR 0002](0002-native-canvas-rendering.md) without expanding its Canvas patch or detector claims, and preserves [ADR 0001](0001-wails-go-runtime.md)'s separation between desktop controller and target engines. Universal undetectability, account safety and exactly-once third-party writes remain outside product guarantees. Automatic CAPTCHA providers remain backlog-only.

The [effort specification](../../.scratch/universal-engine/spec.md) owns acceptance, dependencies and actual consultation/model provenance. Completed tools-disabled architecture advice is not a completed source/code review or runtime check.
