# ADR 0002: Native Canvas text variation and host graphics

Superseded by [ADR 0022](0022-retire-native-fingerprint.md).

Status: accepted
Date: 2026-10-03

## Context

The pinned Linux fingerprint binary gives near-zero Canvas text measurements when its Canvas spoofing is enabled. A newer open binary fixes those measurements but fails pixel agreement between Canvas reads and blob exports. Docker Desktop on this Mac does not expose the host graphics device to the Linux worker. Returning a different GPU label does not reproduce that GPU's behavior.

The operator requested a repair. Existing Linux profile identities and browser data must not silently become macOS profiles. A maintained source build is a larger commitment than a browser launch flag, but it permits a narrow correction with visible source and runtime evidence.

## Decision

Add an explicitly selected native engine, shown as **Native Chromium · Canvas privacy**, alongside the existing ordinary native browser and Linux worker. Build it from the same Chromium 150.0.7871.186 version with pinned ungoogled/macOS patches and a small owned rendering patch.

The patch applies a deterministic, bounded subpixel offset while drawing Canvas text. The profile seed is forwarded to renderer processes, including frames and workers. Native TextMetrics remain unchanged. Reads, crops, encoders, image copies and WebGL use their normal implementations and see actual backing pixels.

The engine retains real host UA, CPU, fonts and GPU behavior. It does not include the candidate distribution's wider persona, TLS or in-browser-agent modifications. A source and whole-bundle integrity receipt accompanies installation. Build outputs and browser state remain in private ignored storage.

## Consequences

Canvas text variation is a deliberately limited surface. Distinct seeds can collide after raster quantization; non-text drawings and native GPU output do not gain arbitrary identity variation. Operating-system, font, driver or engine updates can affect rendering. The tested contract is behavior on specified builds and environments, not universal human equivalence or detector acceptance.

The existing Linux engine remains available for its existing profiles. The new native choice must identify its actual capabilities and fail clearly when its verified build is unavailable. Native source maintenance and toolchain updates become project responsibilities.

## Verification

Use ordinary Chrome as a control and owned rendering fixtures that externally decode exported PNGs. Verify measurement correctness, full/cropped/pixel read agreement, blob exports, frame/worker parity, profile restarts, representative seed variation and actual WebGL1/WebGL2 draw/readback behavior. Treat compilation, source review and runtime checks as separate evidence.

The native source build and installed-engine flows passed local acceptance on Intel macOS. The exact build, rendering matrix, application checks and remaining limits are recorded in [rendering validation](../rendering-validation.md).
