#!/usr/bin/env bash
set -euo pipefail
mkdir -p "$HOME" /tmp/aperture-runtime
chmod 700 "$HOME" /tmp/aperture-runtime
export XDG_RUNTIME_DIR=/tmp/aperture-runtime
Xvfb :99 -screen 0 "${APERTURE_WIDTH:-1280}x${APERTURE_HEIGHT:-800}x24" -nolisten tcp -noreset >/tmp/xvfb.log 2>&1 &
xvfb_pid=$!
socat TCP-LISTEN:9222,bind=0.0.0.0,reuseaddr,fork TCP:127.0.0.1:9223 >/tmp/cdp-forward.log 2>&1 &
forward_pid=$!
relay_pid=""
cleanup_worker() {
  if [[ -n "${relay_pid:-}" ]]; then kill "$relay_pid" 2>/dev/null || true; fi
  kill "$xvfb_pid" "$forward_pid" 2>/dev/null || true
}
trap cleanup_worker EXIT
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
proxy_url=""
if [[ "${APERTURE_PROXY_REQUIRED:-0}" == "1" || -f /run/aperture-proxy/proxy.json ]]; then
  if [[ ! -r /run/aperture-proxy/proxy.json ]]; then
    echo 'Proxy configuration is required for this worker session but missing or unreadable.' >&2
    exit 1
  fi
  rm -f /tmp/proxy-ready.url
  /usr/local/bin/aperture-worker-relay -config /run/aperture-proxy/proxy.json -ready /tmp/proxy-ready.url >/tmp/relay.log 2>&1 &
  relay_pid=$!
  relay_ready=false
  for ((attempt=0; attempt<150; attempt++)); do
    if ! kill -0 "$relay_pid" 2>/dev/null; then
      break
    fi
    if [[ -s /tmp/proxy-ready.url ]]; then
      proxy_url=$(cat /tmp/proxy-ready.url)
      rm -f /tmp/proxy-ready.url
      if [[ -n "$proxy_url" ]]; then
        relay_ready=true
        break
      fi
    fi
    sleep 0.02
  done
  if [[ "$relay_ready" != true ]]; then
    echo 'The container-local proxy relay failed to become ready.' >&2
    cat /tmp/relay.log >&2 || true
    exit 1
  fi
fi
if [[ -n "$proxy_url" ]]; then
  args+=("--proxy-server=$proxy_url" '--proxy-bypass-list=<-loopback>')
elif [[ "${APERTURE_PROXY_REQUIRED:-0}" == "1" ]]; then
  echo 'Worker proxy configuration did not produce a relay listener.' >&2
  exit 1
fi
/opt/chromium/chrome "${args[@]}" about:blank &
chrome_pid=$!
shutting_down=0
handle_signal() {
  shutting_down=1
  kill -TERM "$chrome_pid" 2>/dev/null || true
  wait "$chrome_pid" 2>/dev/null || true
}
trap handle_signal TERM INT
if [[ -n "${relay_pid:-}" ]]; then
  set +e
  wait -n "$chrome_pid" "$relay_pid"
  status=$?
  set -e
  if [[ "$shutting_down" -eq 0 ]] && ! kill -0 "$relay_pid" 2>/dev/null; then
    echo 'The container-local proxy relay exited unexpectedly; shutting down browser.' >&2
    kill -TERM "$chrome_pid" 2>/dev/null || true
    wait "$chrome_pid" 2>/dev/null || true
    exit 1
  fi
  set +e
  wait "$chrome_pid" 2>/dev/null
  chrome_status=$?
  set -e
  if [[ "$status" -ne 0 && "$chrome_status" -eq 0 ]]; then
    exit "$status"
  fi
  exit "$chrome_status"
else
  wait "$chrome_pid"
fi
