#!/usr/bin/env bash
set -euo pipefail

build_dir=$(mktemp -d "${TMPDIR:-/tmp}/aperture-dev.XXXXXXXX")
server_pid=
cleanup() {
  if [[ -n "$server_pid" ]]; then
    kill "$server_pid" 2>/dev/null || true
    wait "$server_pid" 2>/dev/null || true
  fi
  rm -rf -- "$build_dir"
}
trap cleanup EXIT

go build -o "$build_dir/aperture" ./cmd/aperture
"$build_dir/aperture" serve --asset-dir dist &
server_pid=$!
npm exec -- vp dev --host 127.0.0.1
