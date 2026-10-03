#!/usr/bin/env bash
set -euo pipefail

mkdir -p build
go build -o build/aperture ./cmd/aperture
if [[ "$(uname -s)" == Darwin ]]; then
  MACOSX_DEPLOYMENT_TARGET=15.0 go build -tags production \
    -ldflags '-s -w -extldflags=-mmacosx-version-min=15.0' \
    -o build/aperture-desktop ./cmd/aperture-desktop
else
  go build -o build/aperture-desktop ./cmd/aperture-desktop
fi
