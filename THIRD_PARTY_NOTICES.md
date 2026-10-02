# Third-party components and reference material

Aperture uses npm dependencies with their bundled licenses. The lockfile records the installed versions. Electron, Chromium, React, Fastify, Playwright/Patchright, the MCP SDK, Zod and Lucide retain their upstream copyrights and terms. Packaged dependencies include their license files; Electron includes its Chromium notices.

The optional encoder is provided by `ffmpeg-static` 5.3.0. Its package license is GNU GPL version 3; its downloaded FFmpeg binary and corresponding source/build terms must be assessed for the exact distribution before shipping a commercial installer. The draft invokes it as a separate process for optional recording. See `node_modules/ffmpeg-static/LICENSE` and the package's upstream release/build references. Do not interpret a local working package as completed redistribution review.

The experimental Docker image downloads a separately versioned fingerprint Chromium binary. [ENGINE-NOTICE.md](docker/ENGINE-NOTICE.md) records the exact release, SHA-256, source/binary distinction, selected preset, known defects and sandbox limitations. [FINGERPRINT-LICENSE.txt](docker/FINGERPRINT-LICENSE.txt) preserves the inspected upstream source notice. Chromium component notices remain available at `chrome://credits`.

Nine reference projects were cloned under ignored `.references/` for research. Their pinned revisions and findings are in [the source audit](.scratch/fingerprint-browser-product/research/reference-source-audit.md). They are not copied into the product or included in the app package. The existing Agent Cast project is unchanged.

This local draft has not been publicly distributed, signed or sold. Exact engine/encoder source obligations and notices are a release requirement in the commercial blueprint.
