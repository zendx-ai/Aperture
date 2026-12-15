# ADR 0006: Loopback relay for native proxy credentials

Status: accepted (amended 2026-12-15)
Date: 2026-10-10

## Context

Native sessions answer proxy authentication per page through CDP `Fetch.authRequired`. That path covers only pages Aperture has attached, races with its own event subscriber, and cannot authenticate SOCKS5 at all, because Chrome has no SOCKS5 credential support. Service workers, cross-site iframes and new popups can therefore send traffic before credentials are installed. The Linux worker runs Chrome inside a container, where a relay bound to host loopback is not a local endpoint.

## Decision

For native engines, each session with an authenticated proxy gets an in-process relay on `127.0.0.1` with a random port. Chrome uses that unauthenticated local endpoint. The relay forwards plain HTTP, CONNECT and SOCKS5 to the configured upstream with its credentials, resolves names upstream, refuses non-loopback clients, and fails closed when the upstream is unreachable or rejects credentials. It lives exactly as long as the session.

The Linux worker keeps per-target `Fetch.authRequired`, extended by browser-level auto-attach, answering only proxy challenges with bounded retries and failing closed when it cannot install before traffic. Authenticated SOCKS5 stays unsupported on the worker and is rejected at save and at launch. (Superseded by the 2026-12-15 amendment below.)

## Consequences

Every native browsing context uses the proxy credentials without CDP interception, and authenticated SOCKS5 works on native profiles. Other programs running on the same loopback host (including other local OS users on multi-user systems) could connect to the unauthenticated `127.0.0.1` relay port while the session runs; that relies on the local single-operator workstation threat model.

## Amendment: Container-local worker proxy relay (2026-12-15)

The Linux `fingerprint` worker image (`io.aperture.input.origin=x11-corner-v2-relay2`) now bundles the static `cmd/aperture-worker-relay` binary reusing `internal/proxyrelay`. When launching a proxied worker session:
1. The host stages proxy endpoint and credentials in a private `0600` file under the session's proxy staging directory (`sessionProxyDirectory`), bind-mounted at `/run/aperture-proxy` — and passes only a non-secret `APERTURE_PROXY_REQUIRED=1` indicator in container environment variables (never proxy URLs or credentials). The marshaled JSON buffer is cleared after writing, and the host removes the proxy staging directory when launch completes or fails (Go strings loaded transiently inside `aperture-worker-relay` remain subject to Go runtime memory lifetime).
2. `docker/entrypoint.sh` starts `aperture-worker-relay` inside the container's network namespace (and exits non-zero if `APERTURE_PROXY_REQUIRED=1` is set while `/run/aperture-proxy/proxy.json` is missing/unreadable or fails to unlink before dialing). The relay binds an ephemeral `127.0.0.1` HTTP/CONNECT listener, publishes its address via `/tmp/proxy-ready.url`, and Chromium launches with `--proxy-server=<relay_url>` (`--proxy-bypass-list=<-loopback>`).
3. CDP `Fetch.enable` / `Fetch.authRequired` proxy interception is removed completely from `internal/browser`, eliminating per-request CDP round-trips across pages, subresources, and workers.
4. `EngineKind.AcceptsProxy` now accepts `http`, `https`, and authenticated/unauthenticated `socks5` uniformly across `chromium`, `native-fingerprint`, and `fingerprint`. `entrypoint.sh` supervises both Chromium and `aperture-worker-relay` (`wait -n`), failing closed and terminating Chromium if the in-container relay dies unexpectedly.
