# ADR 0006: Loopback relay for native proxy credentials

Status: accepted
Date: 2026-10-10

## Context

Native sessions answer proxy authentication per page through CDP `Fetch.authRequired`. That path covers only pages Aperture has attached, races with its own event subscriber, and cannot authenticate SOCKS5 at all, because Chrome has no SOCKS5 credential support. Service workers, cross-site iframes and new popups can therefore send traffic before credentials are installed. The Linux worker runs Chrome inside a container, where a relay bound to host loopback is not a local endpoint.

## Decision

For native engines, each session with an authenticated proxy gets an in-process relay on `127.0.0.1` with a random port. Chrome uses that unauthenticated local endpoint. The relay forwards plain HTTP, CONNECT and SOCKS5 to the configured upstream with its credentials, resolves names upstream, refuses non-loopback clients, and fails closed when the upstream is unreachable or rejects credentials. It lives exactly as long as the session.

The Linux worker keeps per-target `Fetch.authRequired`, extended by browser-level auto-attach, answering only proxy challenges with bounded retries and failing closed when it cannot install before traffic. Authenticated SOCKS5 stays unsupported on the worker and is rejected at save and at launch.

## Consequences

Every native browsing context uses the proxy credentials without CDP interception, and authenticated SOCKS5 works on native profiles. Other programs running on the same loopback host (including other local OS users on multi-user systems) could connect to the unauthenticated `127.0.0.1` relay port while the session runs; that relies on the local single-operator workstation threat model. Worker credential coverage depends on the auto-attach probes passing for each claimed target type. A worker-local relay would need a second binary in the container image and is not built.
