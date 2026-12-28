# Build and verify a release candidate

The desktop downloads are **unsigned developer previews** for Windows x64 and Intel macOS 15+. The [support matrix](SUPPORT.md) records platform evidence. Production distribution requires separate qualification. The optional Linux worker, Native Canvas engine, speech models and FFmpeg are separate installations.

## Automatic GitHub releases

The [release workflow](../.github/workflows/release.yml) produces one published GitHub prerelease per product version. The earlier `v0.1.0` release has a Windows CLI. Choose `v0.2.0` or later for a Windows desktop ZIP.

1. Set the new version in [VERSION](../internal/buildinfo/VERSION), [package.json](../package.json), and the top-level and root package entries in [package-lock.json](../package-lock.json). Review the [release notes template](../scripts/release-notes.md).
2. Rehearse with **Actions → Build and publish release binaries → Run workflow** on the proposed branch. Select **Rehearse the Windows packages** for a shorter Windows check. Manual runs never publish, including runs against a tag.
3. Merge the version change to `main`. Each push to `main` checks the version. If its full tag is absent, the workflow builds the release. Once tagged, ordinary pushes run frontend checks without replacing published packages. Pushing a matching tag such as `v0.2.0`, `v0.2` or `v0` for a commit already on `main` can start it too. Every trigger resolves to the full product tag, such as `v0.2.0`. Keep old tags fixed.
4. Check the [published release](https://github.com/zendx-ai/Aperture/releases). A complete release includes two unsigned desktop ZIPs, five CLI downloads, an Intel Mac manifest and `SHA256SUMS.txt`. Verify the SHA-256 of the specific file you downloaded before extracting it.

The build jobs have read access. The pipeline checks the frontend, packages the same web interface across the CLI targets, verifies the Mac inventory and exercises the Windows packages on a native runner. It checks archive membership, CLI revisions, agent skills and desktop file hashes before publication. The publisher verifies the commit under the tag and the digest of each uploaded file. Publishing uses the repository workflow token. No personal token, code signing key or updater service is required for these previews.

If a job fails, inspect the first failed step. A network or runner interruption may warrant a rerun of the same commit. If the build failed before creating the tag, merging your fix to `main` retries the same version automatically. A different commit needs a new version once a tag exists. A completed release is left unchanged. The workflow stops if a tag points elsewhere or a draft or partial upload already occupies it. Inspect the draft and verify its commit before taking any manual recovery action.

## Windows desktop

The Windows job runs on `windows-2025`. It builds the [WinForms shell](../desktop/windows/Aperture.csproj) against .NET Framework 4.8 and the pinned Microsoft WebView2 SDK. The [packager](../scripts/windows-package.py) embeds the Windows CLI and its web assets from the same workflow run under `runtime/`, alongside the shell, loader, licenses and notices. The [native smoke](../scripts/windows-smoke.py) extracts both ZIPs into an isolated folder and starts the GUI from a different working directory. The actual WebView2 guard and the Chrome practice journey must pass. Windows code signing, clean desktop installations and other Windows architectures require their own evidence.

For a local rebuild, use a Windows x64 development machine with a current .NET SDK, the .NET Framework 4.8 targeting pack, Python 3.11+, Chrome and the [WebView2 Evergreen Runtime](https://developer.microsoft.com/microsoft-edge/webview2/). Download the matching Windows CLI archive to `cli/`. From a clean checkout of the corresponding tag, run the following commands in PowerShell.

```powershell
$version = (Get-Content internal/buildinfo/VERSION -Raw).Trim()
$commit = git rev-parse HEAD
$cli = "cli/aperture-$version-windows-amd64.zip"
python scripts/windows-package.py $version $commit $cli release
python scripts/windows-smoke.py $version "release/Aperture-$version-Windows-x64-unsigned.zip" $cli
```

See [ADR 0012](adr/0012-windows-desktop.md) for the process and storage boundaries.

## Intel Mac distribution

The release host reported **zero valid code-signing identities** when checked again on 26 December 2026. Developer ID signing, notarization, Gatekeeper and a clean-user installation cannot be reported as passed from this host's unsigned smoke. The [support matrix](SUPPORT.md) owns the supported-environment claims.

The local historical report at `release/stable/gates.json`, generated on 2026-10-03, records `productionReady: false`. The current expanded tree has not been qualified by that report. Preserve its candidate identity and dated findings; generate new evidence for newly built bytes.

## Engineering acceptance

Aperture targets **zero known privacy leaks, zero cross-profile contamination, zero silent configuration failures and comprehensive regression coverage**. Any confirmed unresolved defect in these categories blocks release. Record the affected versions, a controlled reproduction, a regression test and evidence of repair. Code review still has to account for known issues outside the suites.

| Gate | Required evidence |
| --- | --- |
| `private_data` | Credential files, authorization, revocation, private diagnostics and error redaction with synthetic connection credentials. |
| `profile_isolation` | Same-origin HTTP-only cookies, local storage and IndexedDB in duplicated, simultaneous and disposable profiles. Explicit archive import and recovery are checked separately from ordinary profile separation. |
| `windows_and_collection` and `ui_unit` | Stale targets, bounded extraction, live row pagination and takeover, reference eviction, voice request privacy, shipped skill examples, command parsing and client recovery |
| `portable_chrome` | Fresh regular Chrome profile round trips with synthetic local storage, with and without a synthetic cookie |
| `configuration_integrity` | Ambiguous requests fail before work starts. Valid edits retain omitted values. Explicit clearing affects only the selected profiles. |
| `ui` and `external_clients` | The UI suite serves the exact candidate’s packaged frontend through the matching source controller. It checks bootstrap, access, profile editing and disposable sessions. Both pinned clients and the desk takeover run against the candidate executable in a new private workspace. Required cases must pass on their first attempt. |

The named Go groups run independently of the uncached Go and race suites. The [acceptance lists](../internal/release/checks.go) and [UI evidence checks](../internal/release/playwright.go) identify the cases. Maintain these lists alongside the tests. A skip, missing case or inconsistent result cannot establish required coverage. The optional installed Canvas UI case may skip only when no export was supplied. Qualify any optional engine separately before advertising support for it. These controls concern application behavior. See the [privacy boundaries](privacy-boundaries.md) for the limits of site identification and correlation claims.

## Create a reviewable candidate

Run from the repository root in an interactive Intel macOS 15+ session. Install these prerequisites before the full candidate checks:

- The [development toolchain](../README.md#quick-start) and Xcode command-line tools.
- Python 3.14 or later for the [engine-tool fixture suite](../engine/BUILDING.md#check-the-exporter-tools).
- Regular Google Chrome for the native and headed browser checks.
- FFmpeg with JPEG input, libvpx VP8 and WebM support on `PATH`, or its executable path in `APERTURE_FFMPEG_PATH`. Recording is optional for ordinary use but required by the release recording gate.
- Playwright's UI browser, installed after `npm ci` with `npx playwright install chromium`.

For a local Native Canvas qualification, set `APERTURE_TEST_NATIVE_CANVAS_EXPORT` to the exact [verified export](../engine/BUILDING.md#package-and-verify) under test. Set `APERTURE_TEST_NATIVE_CANVAS_V1_EXPORT` to the original Intel export to check compatibility as well. Distinct paths run the input and workspace lifecycle cases separately. The UI installs the first variable’s export. A missing engine or a skipped case supplies no runtime evidence for that build.

For audio qualification, set `APERTURE_WHISPER_CLI` and `APERTURE_VOICE_MODEL` to known local files. Set `APERTURE_TEST_VOICE_WAV` and `APERTURE_TEST_VOICE_ZH_WAV` to absolute paths for synthetic English and Mandarin WAV recordings of “Window two, scroll down” and “第二个窗口，向下滚动”. Include leading silence for device startup and more than a second of trailing silence. Every supplied language must pass in the Playwright evidence. Without a recording that language remains unqualified. Keep recordings out of Git and release archives.

Build and check the candidate:

```sh
npm ci
npm run package:desktop
npm run release:verify
npm run test:desktop
npm run release:audit -- --checks --smoke
```

`package:desktop` builds the UI and stages the application in a temporary sibling directory before replacing a recognized prior Aperture bundle. It refuses to overwrite an unrelated application. It rejects a source tree that changes while it builds. `test:desktop` tests the existing bundle; it never rebuilds it. A failure while promoting the bundle, private source snapshot or manifest restores their prior staged generation.

The package includes the Go executable, UI assets, explicit worker build inputs, build metadata, and dependency versions/source links/license texts. The worker executable, private state, tokens, downloaded engines and FFmpeg are excluded. The adjacent `Aperture.manifest.json` inventories every regular file with SHA-256, byte size and executable permissions. Verification rejects changed, missing, added or nonregular files. Keep that manifest with its candidate. The adjacent `Aperture.source` directory privately retains the allowlisted source/verification inputs, including maintained engine Python/GN files and engine-tool test vectors, plus `source.json`, per-file hashes/original modes, base revision, dirty status and aggregate source hash. Its directories use mode `0700` and files `0600`. Private state, reference repositories, dependencies, raw recordings and generated research are excluded. Source-snapshot verification replaces a universal clean-Git requirement: unrelated work never has to be committed to identify the exact candidate. Keep the snapshot private and immutable; do not add it to a public release ZIP.

[VERSION](../internal/buildinfo/VERSION) is the product version source. `package.json` mirrors it for tooling and is checked at packaging. Build commands inject the Git revision, dirty status and build time. An exact Git tag must match VERSION or its major or minor series. Set `SOURCE_DATE_EPOCH` to control the recorded build time. The API health response and packaged `Aperture version` expose the same metadata. Signing is assessed separately by the release gate; build metadata cannot prove signing.

`release:audit` writes `release/gates.json`, prints JSON and exits nonzero if any gate fails or remains blocked. Each gate reports `PASS`, `FAIL` or `BLOCKED(external)`. Missing tools, skipped required browser tests, zero discovered Python tests, stale source, changed bytes and unexecuted checks cannot pass. Native browser, browser-security, recording, UI, Go race/vet/tests, engine-tool Python tests, documentation, types/lint and source plus exact-binary dependency vulnerability checks are included when `--checks` is supplied. Exact desktop smoke is included with `--smoke`.

Run the full check in a logged-in macOS session with a non-Chrome application in front. It opens temporary native windows, checks focus and performs an explicit foreground handoff. Leave the operating system home directory intact. The external-client fixture assigns the application an isolated data directory and operating system port. The [external test guide](../tests/external/README.md) covers the standalone test. The broad browser packages run serially to limit contention and can take over an hour with the race detector.

Raw command logs stay under ignored `release/gate-logs` with private permissions. A pre-existing log directory must be a real directory with mode `0700`. Logs are replaced with mode `0600`. They may contain synthetic test output and local paths. Share the safe gate report and inventory; do not upload arbitrary private workspace files or raw logs as diagnostics.

## Sign and notarize the exact candidate

Install an authorized **Developer ID Application** identity in the macOS Keychain. Configure an existing `notarytool` Keychain profile using Apple's secure credential flow. Set `APERTURE_SIGN_IDENTITY` to that identity's full Keychain name and `APERTURE_NOTARY_PROFILE` to the profile name. These environment variables reference credentials; they contain neither a password nor a private key.

```sh
npm run release:sign -- release/Aperture.app
npm run release:audit -- --checks --smoke
```

The signing script first verifies the unsigned inventory. It applies hardened runtime and a secure timestamp, verifies the code signature, submits a ZIP with the Keychain profile, requires notarization status `Accepted`, staples the ticket, and checks Gatekeeper. It grants no blanket JIT or library-validation entitlements. It then refreshes the external inventory after the signature mutation and creates the stapled ZIP plus SHA-256 checksum. Missing credential references exit with a machine-readable blocked status; they never cause ad-hoc signing to count as Developer ID signing.

All smoke and qualification evidence must identify the final signed candidate. Rebuilding, editing bundle contents or signing again changes its identity and requires new evidence. A successful signing command alone is insufficient.

## Qualify installation, upgrade and recovery

On a separate clean macOS Intel user/machine, obtain the exact final ZIP through the intended download path so quarantine is retained. Verify the checksum, assess it with Gatekeeper, install it, and test startup, manual upgrade with saved profile/task data, and recovery from the documented backup. Record the actual outcome; do not infer it from source tests or a development machine.

The release command accepts `--qualification` with a JSON attestation from that verifier. Required fields are `schemaVersion: 1`, `candidateSHA256` (the final executable hash), `platform: "darwin/amd64"`, `verifiedAt` (RFC3339), `verifiedBy`, `osVersion`, and true values for `quarantinedInstall`, `freshUserStartup`, `upgradePreservesData` and `recoveryVerified`. Use a single record of at most 32 KiB with exact, unique field names and a numeric macOS release such as `15.7.5`. A different candidate or platform, an unsupported OS version, a future verification date, a blank verifier or an incomplete result fails the gate. An attestation is explicitly human evidence; it is not an automated test result.

## Update manually and retain a recovery path

**Schema 6** adds the ordered proxy index and prevents an earlier controller from opening profiles whose IP requirement it cannot enforce. Before upgrading, allow room for the SQLite backup and keep a full copy of the stopped workspace. The automatic `.pre-v6` file contains the previous database only. It excludes profile files, keys and later changes. Never lower `user_version` to run an old application.

1. Verify the new ZIP checksum, Developer ID signature, stapled notarization and passing release report before stopping the current app.
2. Stop active browser work and quit Aperture. Retain the previous app bundle and a complete private workspace backup, including the original workspace key and browser profile directories. Protect the backup as private data.
3. Replace the application and start it against the existing workspace. Verify saved profiles, task history and required login state before resuming work.
4. If startup fails, preserve the failed workspace for diagnosis. Restore the previous application together with its matching pre-upgrade workspace backup. A newer schema may refuse to open in an older app; do not repeatedly launch old versions against migrated state.

There is no automatic updater or background replacement service in this release. A checksum supplies integrity only when obtained from a trusted release source; Developer ID and Gatekeeper remain independent checks. Browser authentication may be device-bound, so a filesystem backup alone does not promise portable website login.

## Release evidence and implementation paths

| Evidence | Finding | Enforcement path |
| --- | --- | --- |
| `go test ./internal/api` | Read scope cannot mutate settings; old/revoked tokens fail; unsafe credential files fail; diagnostics omit content | HTTP authorization → token registry → Workspace credential revocation |
| `go test ./internal/release` | Candidate byte or inventory changes fail; shipped runtime dependencies have license texts | Staged package → inventory → strict gate report |
| `npm run test:desktop` | Exact-candidate WebKit navigation, packaged CLI/MCP and native host lifecycle are exercised when the command passes | Packaged executable → native delegate policy → local API |
| `security find-identity -v -p codesigning` | This host reported zero valid identities on 2026-10-03 | Developer ID → notarization → stapling → Gatekeeper → clean-machine qualification |

The local-only production release ticket records the actual commands executed for this change. These command descriptions do not imply that an unrun gate passed.


## Toolchain security baseline

The repository selects Go 1.27.5 in `go.mod` and CI. Check the toolchain reported by the final executable. The release gate parses JSON findings even when `govulncheck` exits zero, and scans the final executable as well as source. Record both results for the exact candidate.


## Reconstruct candidate source

Run `npm run release:verify` before using the retained source. Restore the verified paths and original modes into a new private working directory; the command refuses to replace an existing directory:

```sh
npm run release:audit -- --restore-source .data/rebuild-source
```

Keep the original snapshot unchanged. The reconstruction retains `aperture-source.json` as its input record. Its `source.json` lists every retained path, original mode and hash, and records the exact product version, base revision, dirty flag, build time, platform and Go version. Install dependencies from the retained lockfiles and use the recorded toolchain on the same supported platform. The [build implementation](../internal/release/build.go) supplies explicit linker metadata and disables implicit VCS stamping, so a different reconstruction directory cannot silently substitute its Git identity. The retained source identifies the build inputs; native toolchains, dependency downloads and signing/notarization remain separately verified inputs. A public distribution may operationally require a reviewed release tag, but the local candidate's source truth is its retained snapshot and exact hash.

## Requalify expanded browser and agent behavior

Candidate evidence must cover the implemented connection and browser journey: setup/doctor and credential rejection, durable grant ownership/recovery, attention and human return, exclusive external attach/disconnect, observation reference invalidation, evaluation dispatch uncertainty, dialogs, staged uploads and completed/interrupted downloads. Include browser/session process cleanup and restart with saved Tasks and Runs. [Architecture](ARCHITECTURE.md) identifies the modules; [Support](SUPPORT.md) distinguishes available checks from executed evidence.

A source-only check cannot qualify native notifications, external browser clients, display behavior or a downloaded artifact on another operating system. Record the actual engine, platform and candidate for each exercised path. Later expansion-wave proxy/fleet/portability and scale plans must not appear in candidate claims before implementation and matching evidence.
