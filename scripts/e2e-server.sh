#!/usr/bin/env bash
set -euo pipefail

test_dir=$(mktemp -d "${TMPDIR:-/tmp}/aperture-e2e.XXXXXXXX")
controller_pid=""
controller_status=""

wait_for_controller() {
  if wait "$controller_pid"; then
    controller_status=0
  else
    controller_status=$?
  fi
}

cleanup() {
  local script_status=$?
  trap - EXIT
  trap '' TERM INT
  if [[ -n "$controller_pid" && -z "$controller_status" ]]; then
    # Playwright may signal the whole process group; wait until the service's own
    # graceful cleanup has actually ended.
    kill -TERM "$controller_pid" 2>/dev/null || true
    wait_for_controller
  fi
  # The service exits nonzero unless every launch acknowledged cleanup and no
  # owned browser remains, so a clean exit is the only proof needed to delete.
  if [[ "$controller_status" == 0 ]]; then
    rm -rf -- "$test_dir"
  else
    printf 'E2E workspace retained for recovery: %s\n' "$test_dir" >&2
  fi
  return "$script_status"
}
trap cleanup EXIT
trap 'exit 143' TERM
trap 'exit 130' INT

go build -o "$test_dir/aperture" ./cmd/aperture
APERTURE_TEST_DISPLAY="${APERTURE_TEST_DISPLAY-headless}" "$test_dir/aperture" serve --data-dir "$test_dir/data" --port "${APERTURE_E2E_PORT:-4320}" > >(node -e 'require("node:readline").createInterface({ input: process.stdin }).on("line", line => console.log(line.replace(/#bootstrap=\S+/g, "#bootstrap=[redacted]")))') &
controller_pid=$!
wait_for_controller
exit "$controller_status"
