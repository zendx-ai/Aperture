# Third-party components and reference material

Aperture builds its desktop host and controller with Go and Wails 3. The Go module files record Wails, Rod, the official Go MCP SDK, modernc SQLite and their transitive dependencies. The frontend uses React, Lucide, TypeScript and Vite+; `package-lock.json` records the build/test dependency versions. Each component retains its upstream license and notices. The packaged app contains the compiled Go host, React assets and fingerprint worker build inputs; it does not contain Electron, Node.js or the frontend build toolchain.

Optional local recording invokes a separately installed FFmpeg executable, from `APERTURE_FFMPEG_PATH` or the system `PATH`. FFmpeg is not bundled in the Wails app. Users who distribute an installer with FFmpeg later must assess the exact binary's codec configuration, source and license obligations first.

The native browser setup downloads an official Chrome for Testing release into the private workspace, outside the app bundle. The experimental Docker image downloads a separately versioned fingerprint Chromium binary. [ENGINE-NOTICE.md](docker/ENGINE-NOTICE.md) records the worker's exact release, SHA-256, source/binary distinction, selected preset, known defects and sandbox limitations. [FINGERPRINT-LICENSE.txt](docker/FINGERPRINT-LICENSE.txt) preserves the inspected upstream source notice. Chromium component notices remain available at `chrome://credits`.

Reference projects were cloned under ignored `.references/` for research. The initial pinned revisions and findings are in [the source audit](.scratch/fingerprint-browser-product/research/reference-source-audit.md). The later Clearcote candidate was evaluated and excluded from the native engine. Reference checkouts are not included in the app package. The existing Agent Cast project is unchanged.

The separate source-built native Canvas engine uses pinned Chromium, ungoogled Chromium and macOS platform patches, plus the owned Canvas text patch. [Native engine notices](engine/NOTICE.md) identify the exact inputs and retain their license texts. Keep Chromium's generated dependency credits with any distributed engine bundle. Its local build receipt and full-bundle manifest record provenance and integrity; ad-hoc signing is not notarized distribution.

This local draft has not been publicly distributed, signed or sold. Exact engine/encoder source obligations and notices are a release requirement in the commercial blueprint.

## Go networking and text packages

Website rules use `golang.org/x/net` for IDNA normalization and public-suffix data, with `golang.org/x/text` Unicode and CLDR likely-subtag support (`golang.org/x/text/language`). `go.mod` and `go.sum` pin their versions. Their shared upstream license is reproduced below.

## Timezone region table (`internal/tzdata/zone1970.tab`)

`internal/tzdata/zone1970.tab` is vendored from IANA Time Zone Database (`tzdb` 2025b via macOS system Python `pytz/zoneinfo/zone1970.tab`), which is explicitly placed in the public domain by its upstream maintainers.

```text
Copyright 2009 The Go Authors.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are
met:

   * Redistributions of source code must retain the above copyright
notice, this list of conditions and the following disclaimer.
   * Redistributions in binary form must reproduce the above
copyright notice, this list of conditions and the following disclaimer
in the documentation and/or other materials provided with the
distribution.
   * Neither the name of Google LLC nor the names of its
contributors may be used to endorse or promote products derived from
this software without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS
"AS IS" AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT
LIMITED TO, THE IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR
A PARTICULAR PURPOSE ARE DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT
OWNER OR CONTRIBUTORS BE LIABLE FOR ANY DIRECT, INDIRECT, INCIDENTAL,
SPECIAL, EXEMPLARY, OR CONSEQUENTIAL DAMAGES (INCLUDING, BUT NOT
LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR SERVICES; LOSS OF USE,
DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER CAUSED AND ON ANY
THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT
(INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
```

## Packaged dependency inventory

The packager enumerates modules linked into the desktop application with `go list -deps`, the Go standard-library license, and production frontend packages from `package-lock.json`. It copies their available root license/copying/notice texts into `Contents/Resources/notices` and records versions and source locations in `dependencies.json`. A dependency without a license text blocks packaging. The external release manifest hashes those files with the application. This inventory supports review; it does not qualify an optional separately installed engine or substitute for its distribution terms. See [release verification](docs/RELEASE.md).
