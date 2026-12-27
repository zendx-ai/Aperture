# 0011. Apply loading rules inside managed browser sessions

Accepted 27 December 2026.

## Context

An operator collecting text needs a way to avoid expensive media transfers, preserve important assets and suppress visual clutter. Developers also want to try a different response on a test site. These operations have different effects on network traffic and different authority requirements.

## Decision

Keep the portable loading policy on the Profile. Take a snapshot at launch and include it in the existing execution identity used by queued Runs. The controller configures each eligible page and frame before resuming it. Normal profiles install no request interceptor. Apply explicit GET rules in order, followed by the image and media defaults. Limit interception to affected resource types. The dry run calls the same decision function without performing network I/O. A validated list of simple selectors installs a separate stylesheet.

Reuse the authenticated proxy relay from [ADR 0006](0006-native-proxy-credential-relay.md). Loading rules never handle authentication challenges or change proxy settings. No new root certificate, external listener or generic traffic interception interface is needed. An external CDP client may not install a competing interceptor on a managed profile.

For editing responses, require one configured test origin and a positive, non-cacheable offer on each qualifying response. Enforce the current controller and admin authority for agent operations. The runtime reads small public HTML documents or same-origin scripts, holds the source and proposed content in session memory, and returns inert previews to the requesting client. It applies only the exact reviewed snapshot to a matching original. The server never opens a path requested by a client. A control handoff drops the catalog and edits. Existing site policies remain in effect.

A request must be admitted before its response can enter the catalog. A handoff revokes both pending requests and active edits. The final check and transport write share the catalog lock with revocation, and the reply is awaited after releasing that lock. The workspace checks ownership again after a state refresh. Comparison requires matching loading settings so that omitted resources do not cause a report of removed records.


A website constraint uses the origin of the committed top-level document. A file pattern describes the requested asset separately. An embedded frame inherits the website for this decision. Without a known matching website, the scoped rule cannot apply.

The Page files snapshot reuses the bounded session network history. It groups records by top-level document loader and checks the tab and loader again before returning. The report distinguishes measured transfer, decoded payload and declared length. Only representable HTTP GET assets offer a literal website-specific rule. The CLI merges the chosen rule into the profile under a revision guard.
## Consequences

The feature targets web-page GET requests exposed to the browser controller. It does not provide a firewall, service-worker isolation, universal media suppression or exact estimates of unrequested content. See [the operating guide](../page-loading.md) for limits and recovery.

A placeholder keeps the image element and any explicit dimensions. It cannot recover the original aspect ratio without data. A selector changes presentation without preventing a transfer. A response edit must retrieve the original to compare it. Altering the page can change what collection returns. Operators must check output quality and compare with normal loading before using a new policy for production work.
