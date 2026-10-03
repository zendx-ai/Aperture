#!/usr/bin/env bash
set -euo pipefail

test_dir=$(mktemp -d "${TMPDIR:-/tmp}/aperture-e2e.XXXXXXXX")
cleanup() {
  rm -rf -- "$test_dir"
}
trap cleanup EXIT

go build -o "$test_dir/aperture" ./cmd/aperture
"$test_dir/aperture" serve --data-dir "$test_dir/data" --port 4320
