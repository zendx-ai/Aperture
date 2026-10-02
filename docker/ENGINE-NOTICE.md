# Experimental fingerprint engine

This image downloads adryfish/fingerprint-chromium, based on ungoogled Chromium:
https://github.com/adryfish/fingerprint-chromium/releases/tag/150.0.7871.186

Binary: Linux x86_64 Chromium 150.0.7871.186.
Archive SHA-256: 48eff860053efd9ad498d51370f0a1f59f983df39c02a72ad2a8682cdead4055.
Preset: linux-software-canvas-off-v1.

The archive is checksum verified; it is not built from source in this image. Upstream
defers version-150 source publication until version 151. Public version-148 patches
were inspected separately; they are not claimed to reproduce the downloaded binary.
The accompanying BSD-3-Clause notice comes from that public tagged source. Chromium
and its components retain their own third-party notices, including chrome://credits.
Review the exact binary distribution and its notices before commercial redistribution.

Our local fixture probe found stable seed-dependent values but invalid near-zero canvas
text metrics with canvas spoofing enabled. This preset disables canvas spoofing.
It enables a fixed SwiftShader software graphics path, whose renderer is observable.
It does not impersonate the host GPU or establish universal fingerprint coherence.
Locale and timezone are also set through Chromium's supported CDP emulation settings.

The browser runs as an unprivileged user in a resource-bounded container. Chromium's
internal sandbox is disabled for this development worker; Docker isolation is not a
substitute for a production sandbox review. This Linux worker is not a native macOS
browser and no anti-bot effectiveness, account safety, or CAPTCHA-solving claim follows.

The base-image digest and browser archive are pinned. Ubuntu package installation uses
the distribution's current security repositories; the recipe is reproducible but does
not claim byte-identical dependency versions across future builds.
