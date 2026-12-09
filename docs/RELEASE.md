# Build and verify a release candidate

The current distribution target is **macOS 15+ on Intel**. Packaging produces an **unsigned developer candidate**. It becomes a releasable artifact only after every required gate passes. Apple Silicon, Windows and Linux desktop require their own native implementation and qualification evidence. The experimental fingerprint worker and optional FFmpeg remain separate installations; the application does not bundle their executables.

The host inspected on 2026-10-03 has **zero valid code-signing identities**. Developer ID signing, notarization, Gatekeeper and a clean-user installation cannot be reported as passed from this host's unsigned smoke. The [support matrix](SUPPORT.md) owns the supported-environment claims.

The retained [stable gate report](../release/stable/gates.json), generated on 2026-10-03, records `productionReady: false`. The current expanded tree has not been qualified by that report. Preserve its candidate identity and dated findings; generate new evidence for newly built bytes.

## Create a reviewable candidate

Run from the repository root in an interactive Intel macOS 15+ session. Install these prerequisites before the full candidate checks:

- The [development toolchain](../README.md#run-locally) and Xcode command-line tools.
- Python 3.14 or later for the [engine-tool fixture suite](../engine/BUILDING.md#check-the-exporter-tools).
- Regular Google Chrome for the native and headed browser checks.
- FFmpeg on `PATH`, or its executable path in `APERTURE_FFMPEG_PATH`. Recording is optional for ordinary use but required by the release recording gate.
- Playwright's UI browser, installed after `npm ci` with `npx playwright install chromium`.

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

[VERSION](../internal/buildinfo/VERSION) is the product version source. `package.json` mirrors it for tooling and is checked at packaging. Build commands inject the Git revision, dirty status and build time. An exact Git tag, when present, must match VERSION. Set `SOURCE_DATE_EPOCH` to control the recorded build time. The API health response and packaged `Aperture version` expose the same metadata. Signing is assessed separately by the release gate; build metadata cannot prove signing.

`release:audit` writes `release/gates.json`, prints JSON and exits nonzero if any gate fails or remains blocked. Each gate reports `PASS`, `FAIL` or `BLOCKED(external)`. Missing tools, skipped required browser tests, zero discovered Python tests, stale source, changed bytes and unexecuted checks cannot pass. Native browser, browser-security, recording, UI, Go race/vet/tests, engine-tool Python tests, documentation, types/lint and source plus exact-binary dependency vulnerability checks are included when `--checks` is supplied. Exact desktop smoke is included with `--smoke`.

Raw command logs stay under ignored `release/gate-logs` with private permissions. They may contain synthetic test output and local paths. Share the safe gate report and inventory; do not upload arbitrary private workspace files or raw logs as diagnostics.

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

The release command accepts `--qualification` with a JSON attestation from that verifier. Required fields are `schemaVersion: 1`, `candidateSHA256` (the final executable hash), `platform: "darwin/amd64"`, `verifiedAt` (RFC3339), `verifiedBy`, `osVersion`, and true values for `quarantinedInstall`, `freshUserStartup`, `upgradePreservesData` and `recoveryVerified`. Unknown fields, a different candidate/platform, a future date or an incomplete result fail the gate. An attestation is explicitly human evidence; it is not an automated test result.

## Update manually and retain a recovery path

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

The [production release ticket](../.scratch/aperture-production/issues/03-release-security-and-delivery.md) records the actual commands executed for this change. These command descriptions do not imply that an unrun gate passed.


## Toolchain security baseline

The initial local Go 1.26.5 scan reported eight affected standard-library advisories, including six reachable findings. The repository now selects Go 1.26.8 through `go.mod` and pins the same patch in CI; final validation must use that toolchain. Go's [official release history](https://go.dev/doc/devel/release#go1.26.6) records the fixes in 1.26.6 and subsequent 1.26.7/1.26.8 maintenance patches. The release gate parses actual JSON findings even when `govulncheck` exits zero, and scans the final executable as well as source. The updated scan's actual result belongs in the release report; installing a fixed version alone does not prove that the candidate was rebuilt with it.


## Reconstruct candidate source

Run `npm run release:verify` before using the retained source. Restore the verified paths and original modes into a new private working directory; the command refuses to replace an existing directory:

```sh
npm run release:audit -- --restore-source .data/rebuild-source
```

Keep the original snapshot unchanged. The reconstruction retains `aperture-source.json` as its input record. Its `source.json` lists every retained path, original mode and hash, and records the exact product version, base revision, dirty flag, build time, platform and Go version. Install dependencies from the retained lockfiles and use the recorded toolchain on the same supported platform. The [build implementation](../internal/release/build.go) supplies explicit linker metadata and disables implicit VCS stamping, so a different reconstruction directory cannot silently substitute its Git identity. The retained source identifies the build inputs; native toolchains, dependency downloads and signing/notarization remain separately verified inputs. A public distribution may operationally require a reviewed release tag, but the local candidate's source truth is its retained snapshot and exact hash.

## Requalify expanded browser and agent behavior

Candidate evidence must cover the implemented connection and browser journey: setup/doctor and credential rejection, durable grant ownership/recovery, attention and human return, exclusive external attach/disconnect, observation reference invalidation, evaluation dispatch uncertainty, dialogs, staged uploads and completed/interrupted downloads. Include browser/session process cleanup and restart with saved Tasks and Runs. [Architecture](ARCHITECTURE.md) identifies the modules; [Support](SUPPORT.md) distinguishes available checks from executed evidence.

A source-only check cannot qualify native notifications, external browser clients, display behavior or a downloaded artifact on another operating system. Record the actual engine, platform and candidate for each exercised path. Later expansion-wave proxy/fleet/portability and scale plans must not appear in candidate claims before implementation and matching evidence.
