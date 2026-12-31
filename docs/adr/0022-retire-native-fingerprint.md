# ADR 0022 · Retire the `native-fingerprint` engine

Accepted 31 December 2026. Supersedes [ADR 0002](0002-native-canvas-rendering.md) and the `native-fingerprint` parts of [ADR 0004](0004-cross-platform-engine-receipts.md). [ADR 0020](0020-chromium-persona-engine-architecture.md) continues to define `persona-chromium`.

## Context

Aperture shipped two source-built Chromium 150 engines. `native-fingerprint` varied Canvas text only. `persona-chromium` includes the identical Canvas patch and adds the wider identity series. Both were experimental and built for Intel macOS. Each needed its own receipt format, installer, exporter, tests and documentation.

## Decision

Remove `native-fingerprint` and keep `persona-chromium` as the only source-built engine. The bundle verifier and store, now named for engines in general, keep their checks for changed files, escaping links, missing platform files, concurrent installs and pinned builds.

Never open an old profile in another engine automatically. It stays visible, reports that its engine is unavailable, and can be moved to Trash or deleted.

A build pin in the profile now identifies a `persona-chromium` profile whose first launch was interrupted, so it can be opened again without a manual review.

## Consequences

Checkpoints and encrypted archives of old profiles keep their data but cannot be opened. Earlier validation records and benchmarks still name the retired engine as dated evidence. An engine-specific rendering bug no longer has a second source-built engine to compare against; regular Chrome remains available for that.
