#!/usr/bin/env bash
set -euo pipefail

server_pid=
cleanup() {
  if [[ -n "$server_pid" ]]; then
    kill "$server_pid" 2>/dev/null || true
    wait "$server_pid" 2>/dev/null || true
  fi
}
trap cleanup EXIT

# A stable executable keeps the MCP command shown in Connections valid after
# this script exits.
go build -o build/aperture ./cmd/aperture
# The Vite origin needs the same launch secret as the service it proxies.
export APERTURE_UI_SECRET="${APERTURE_UI_SECRET:-$(od -An -tx1 -N32 /dev/urandom | tr -d ' \n')}"
./build/aperture serve --asset-dir dist &
server_pid=$!
printf 'Open the development UI: http://127.0.0.1:4317/#bootstrap=%s\n' "$APERTURE_UI_SECRET"
npm exec -- vp dev --host 127.0.0.1
