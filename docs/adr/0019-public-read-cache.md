# ADR 0019 · Bounded reuse of public reads

Accepted 30 December 2026. Extends [page loading](0011-page-loading.md) and [response evidence](0015-agent-workspaces-and-evidence.md).

## Context

Repeated reads of small public documents can cost more than the result warrants. A browser profile contains website credentials and can observe a different representation for the same address. A response supplied by a service worker, a private endpoint or an intervening site must never become a reusable public response.

## Decision

Keep normal navigation, session fetches, page overrides and offline evidence independent. A controller opts in per anonymous GET. The active HTTP origin, current document, loading rules and control generation remain authoritative. The runtime performs the request in the managed browser using a separate execution context, omitted credentials, no referrer, no browser-cache lookup and no redirects. It returns inert text to the authorized caller.

Correlate the request and response with Chromium's raw network metadata for the same document. Reduce headers to eligibility evidence before retaining a result. Reject ambiguous, missing, cached, credential-bearing, redirected and worker-served evidence. The JavaScript response header view cannot prove that the server omitted Set-Cookie. Check redaction again before reuse.

Keep entries only in the current workspace runtime. Use a digest over the exact controller and credential identity, engine, locale, timezone, route and canonical resource address with the request bound. Restrict an unverified proxied route to its current session. Admit only complete responses with explicit public freshness. Apply bounded freshness, revalidation and stale-on-error rules. Invalidate the origin at dispatch and completion of an in-page POST. This covers incomplete replies and prevents earlier pending reads from repopulating the cache. The [operator guide](../page-loading.md#public-read-cache) lists the precise limits.

For proxied traffic, let the engine negotiate response encoding. Never add a local root certificate, rewrite HTTPS responses or send an extra probe to a site. Report observed encoding and incomplete measurements separately. The public report contains aggregate counts only.

## Consequences

Unavailable proof costs a possible hit. A read can still return an uncached result. A successful public response is eligible for controller-scoped reuse until expiry or invalidation. Independent actors can change the origin before expiry. Sites remain responsible for truthful public-cache directives. Stored content disappears on service exit. Existing response archives keep their own explicit approval, retention and offline-only contracts.
