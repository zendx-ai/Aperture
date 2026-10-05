#!/usr/bin/env bash
# Credentials are referenced through Keychain. Never pass Apple passwords or API keys here.
set -euo pipefail
app="${1:-release/Aperture.app}"
if [[ "$(uname -s)" != Darwin ]]; then
  printf '%s\n' '{"gate":"signing","status":"BLOCKED(external)","detail":"A macOS release host is required."}'
  exit 1
fi
if [[ -z "${APERTURE_SIGN_IDENTITY:-}" || -z "${APERTURE_NOTARY_PROFILE:-}" ]]; then
  printf '%s\n' '{"gate":"signing","status":"BLOCKED(external)","detail":"Set APERTURE_SIGN_IDENTITY and APERTURE_NOTARY_PROFILE to existing authorized Keychain references."}'
  exit 1
fi
case "$APERTURE_SIGN_IDENTITY" in
  'Developer ID Application: '*) ;;
  *) printf '%s\n' 'A Developer ID Application identity is required.' >&2; exit 1 ;;
esac
# Verify the complete staged candidate before any signing mutation.
go run ./cmd/aperture-release --app "$app" --verify
codesign --force --options runtime --timestamp --sign "$APERTURE_SIGN_IDENTITY" "$app"
codesign --verify --deep --strict --verbose=2 "$app"
archive="${app%.app}.zip"
notary_report="${app%.app}.notarization.json"
/usr/bin/ditto -c -k --keepParent "$app" "$archive"
xcrun notarytool submit "$archive" --keychain-profile "$APERTURE_NOTARY_PROFILE" --wait --output-format json > "$notary_report"
if [[ "$(/usr/bin/plutil -extract status raw -o - "$notary_report")" != Accepted ]]; then
  printf '%s\n' 'Notarization did not return Accepted; candidate is not releasable.' >&2
  exit 1
fi
xcrun stapler staple "$app"
go run ./cmd/aperture-release --app "$app" --refresh-after-signing
/usr/bin/ditto -c -k --keepParent "$app" "$archive"
shasum -a 256 "$archive" > "${archive}.sha256"
printf '%s\n' 'Signed candidate prepared. Run release:audit with --checks --smoke and supply exact clean-install qualification evidence before distribution.'
