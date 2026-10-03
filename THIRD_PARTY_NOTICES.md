# Third-party components and reference material

Aperture builds its desktop host and controller with Go and Wails 3. The Go module files record Wails, Rod, the official Go MCP SDK, modernc SQLite and their transitive dependencies. The frontend uses React, Lucide, TypeScript and Vite+; `package-lock.json` records the build/test dependency versions. Each component retains its upstream license and notices. The packaged app contains the compiled Go host, React assets and fingerprint worker build inputs; it does not contain Electron, Node.js or the frontend build toolchain.

Optional local recording invokes a separately installed FFmpeg executable, from `APERTURE_FFMPEG_PATH` or the system `PATH`. FFmpeg is not bundled in the Wails app. Users who distribute an installer with FFmpeg later must assess the exact binary's codec configuration, source and license obligations first.

The native browser setup downloads an official Chrome for Testing release into the private workspace, outside the app bundle. The experimental Docker image downloads a separately versioned fingerprint Chromium binary. [ENGINE-NOTICE.md](docker/ENGINE-NOTICE.md) records the worker's exact release, SHA-256, source/binary distinction, selected preset, known defects and sandbox limitations. [FINGERPRINT-LICENSE.txt](docker/FINGERPRINT-LICENSE.txt) preserves the inspected upstream source notice. Chromium component notices remain available at `chrome://credits`.

Nine reference projects were cloned under ignored `.references/` for research. Their pinned revisions and findings are in [the source audit](.scratch/fingerprint-browser-product/research/reference-source-audit.md). They are not copied into the product or included in the app package. The existing Agent Cast project is unchanged.

This local draft has not been publicly distributed, signed or sold. Exact engine/encoder source obligations and notices are a release requirement in the commercial blueprint.
