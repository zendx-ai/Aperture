#!/usr/bin/env bash
set -euo pipefail
mkdir -p "$HOME" /tmp/aperture-runtime
chmod 700 "$HOME" /tmp/aperture-runtime
export XDG_RUNTIME_DIR=/tmp/aperture-runtime
Xvfb :99 -screen 0 "${APERTURE_WIDTH:-1280}x${APERTURE_HEIGHT:-800}x24" -nolisten tcp -noreset >/tmp/xvfb.log 2>&1 &
xvfb_pid=$!
socat TCP-LISTEN:9222,bind=0.0.0.0,reuseaddr,fork TCP:127.0.0.1:9223 >/tmp/cdp-forward.log 2>&1 &
forward_pid=$!
trap 'kill "$xvfb_pid" "$forward_pid" 2>/dev/null || true' EXIT
# CDP mouse events do not move X11's native cursor. Park it outside the web
# viewport before Chromium opens, so window activation cannot inject a mid-page
# pointer move ahead of the runtime's first paced gesture.
cursor_ready=false
for ((attempt=0; attempt<20; attempt++)); do
  if timeout 1s xdotool mousemove 0 0 >/tmp/cursor-init.log 2>&1; then
    cursor_ready=true
    break
  fi
  sleep 0.05
done
if [[ "$cursor_ready" != true ]]; then
  echo 'The worker display did not become ready for pointer initialization.' >&2
  exit 1
fi
args=(
  --no-sandbox --no-first-run --no-default-browser-check
  --disable-background-networking --disable-component-update --disable-sync
  --user-data-dir=/profile --remote-debugging-address=127.0.0.1 --remote-debugging-port=9223
  "--fingerprint=${APERTURE_SEED:-1000}" --fingerprint-platform=linux --fingerprint-brand=Chrome
  --disable-spoofing=canvas
  --use-gl=angle --use-angle=swiftshader --enable-unsafe-swiftshader
  "--timezone=${APERTURE_TIMEZONE:-UTC}" "--lang=${APERTURE_LOCALE:-en-US}"
  "--accept-lang=${APERTURE_LOCALE:-en-US}"
  "--window-size=${APERTURE_WIDTH:-1280},${APERTURE_HEIGHT:-800}" --force-device-scale-factor=1
)
if [[ -n "${APERTURE_PROXY:-}" ]]; then
  args+=("--proxy-server=$APERTURE_PROXY" '--proxy-bypass-list=<-loopback>')
fi
/opt/chromium/chrome "${args[@]}" about:blank &
chrome_pid=$!
trap 'kill -TERM "$chrome_pid" 2>/dev/null || true; wait "$chrome_pid" 2>/dev/null || true' TERM INT
wait "$chrome_pid"
