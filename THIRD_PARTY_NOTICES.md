# Third-party components and reference material

Aperture uses Go for its controller and Wails 3 for the Intel Mac desktop. The Windows desktop uses .NET Framework 4.8 and the [Microsoft WebView2 SDK](https://www.nuget.org/packages/Microsoft.Web.WebView2/1.0.4443.33). Its ZIP includes the SDK license, notices and the [Lucide icon license](desktop/windows/Lucide-LICENSE.txt). The Evergreen Runtime is installed separately.

The Go module files record Wails, Rod, the official Go MCP SDK, modernc SQLite and their transitive dependencies. The frontend uses React, Lucide, TypeScript and Vite+; `package-lock.json` records the build/test dependency versions. Each component retains its upstream license and notices. The packaged app contains the compiled Go host, React assets and fingerprint worker build inputs; it does not contain Electron, Node.js or the frontend build toolchain.

The Windows view uses an original parser and session controls. Voice interaction and cancellation patterns were studied in [Freefall](https://github.com/walidboulanouar/freefall/tree/a85dec96ac00fbbd59b36a1f308a3b57c9a1c16a) (MIT). The [later reference](https://github.com/walidboulanouar/freefall/tree/a77b9499a4286cd9ce2b0c9aadf0e7e2f35309ff) informed the named language set and per-window plans. An optional Python adapter imports a separately installed Freefall text provider. No Freefall source or assets are included.

The optional planning launcher builds [llama.cpp](https://github.com/ggml-org/llama.cpp/tree/a7309679fed956cbe27856a5e013835b8c658db5) (MIT) and retains its license alongside the local executable. Its [Qwen3 4B Instruct GGUF model](https://huggingface.co/unsloth/Qwen3-4B-Instruct-2507-GGUF/tree/a06e946bb6b655725eafa393f4a9745d460374c9) is licensed under Apache 2.0. Neither the planner nor its weights ship inside the desktop app or CLI archives.

Optional local speech invokes [whisper.cpp](https://github.com/ggml-org/whisper.cpp/tree/c331e9ca30b539cb5104150cabd654b6d6cd011c) and a separately installed [multilingual Whisper base model](https://huggingface.co/ggerganov/whisper.cpp/tree/5359861c739e955e79d9a303bcbc70fb988958b1). The source installer retains the executable’s license alongside the installed files. See the [Whisper project](https://github.com/openai/whisper) for model terms. The optional assistant setup adds the pinned Large v3 Turbo Q5 speech model from the same repository. The executable and weights stay outside the app and release archives.

Optional local recording invokes a separately installed FFmpeg executable, from `APERTURE_FFMPEG_PATH` or the system `PATH`. FFmpeg is not bundled in the Wails app. Users who distribute an installer with FFmpeg later must assess the exact binary's codec configuration, source and license obligations first.

The native browser setup downloads an official Chrome for Testing release into the private workspace, outside the app bundle. The experimental Docker image downloads a separately versioned fingerprint Chromium binary. [ENGINE-NOTICE.md](docker/ENGINE-NOTICE.md) records the worker's exact release, SHA-256, source/binary distinction, selected preset, known defects and sandbox limitations. [FINGERPRINT-LICENSE.txt](docker/FINGERPRINT-LICENSE.txt) preserves the inspected upstream source notice. Chromium component notices remain available at `chrome://credits`.

Reference projects were cloned under ignored `.references/` for research. The initial pinned revisions and findings were recorded in local-only research notes (not published in this repository). Reference checkouts are not included in the app package. The existing Agent Cast project is unchanged.

The optional source-built `persona-chromium` engine recipe admits selected BSD 3-Clause patches from [Clearcote Labs' Clearcote browser](https://github.com/clearcote/clearcote-browser) (recorded individually with SHA-256 digests and include/modify/exclude rationales in [engine/persona-chromium/ADMISSION.json](engine/persona-chromium/ADMISSION.json)), preserving [engine/licenses/CLEARCOTE-LICENSE](engine/licenses/CLEARCOTE-LICENSE), plus Aperture's owned BSD 3-Clause patches for canvas text invariance, CDP input coalescing, and loopback port-scan guarding. Clearcote's in-browser agent and duplicate humanized-input patches (`130-humanized-input.patch`, `200-agent-and-humanized-input.patch`) are excluded. Proprietary CloakBrowser binaries are explicitly excluded because their license prohibits redistribution, reverse engineering, and API/MCP embedding without a separate commercial agreement.

The separate source-built `persona-chromium` engine uses pinned Chromium, ungoogled Chromium and macOS platform patches, the admitted Clearcote patches and Aperture's own patches. [Native engine notices](engine/NOTICE.md) identify the exact inputs and retain their license texts. Keep Chromium's generated dependency credits with any distributed engine bundle. Its local build receipt and full-bundle manifest record provenance and integrity; ad-hoc signing is not notarized distribution.

A source publication does not establish signed desktop distribution. Check the candidate’s [release evidence](docs/RELEASE.md) before distributing a binary.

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
