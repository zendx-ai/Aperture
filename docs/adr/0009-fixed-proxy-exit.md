# ADR 0009 · Require a fixed exit IP before browsing

Accepted 27 December 2026.

## Context

A saved connection can represent a gateway serving several addresses. An exit country cannot distinguish two IPs in that country. A profile used with a destination allowlist needs a way to declare the particular address that the operator approved. Checking an address once when saving a connection cannot detect later changes.

A profile can change proxies and multiple profiles can share a proxy. An older Aperture controller would read the existing profile document, ignore a new optional setting and start the browser. A compatible database format alone is insufficient for that downgrade.

## Decision

Store an optional canonical `expectedProxyIp` on the profile. Keep credentials on the reusable proxy, subject to [ADR 0006](0006-native-proxy-credential-relay.md). An authorized administrator can change or remove the requirement explicitly when the profile is inactive. A read or run credential cannot. The separate strict country control retains its human acceptance and removal rules.

Reserve the profile, perform one fresh upstream echo request and recheck the assignment, revision, policy and echo settings under the lifecycle lock. Reuse that observation for all required launch checks. A failed check or different address prevents dispatch to the browser. Publish the check outcome even on a rejected launch. The requesting client can compare the exact addresses in a structured mismatch response. Keep raw route values out of the stored error message.

Include the requirement in the queued Run identity. Preserve it across duplication and valid restores. Templates contain no connection assignment. Ordinary profile changes cannot silently clear the setting. Launch checks apply to browsing sessions and reopen. Private maintenance sessions do not load a start page.

Use workspace schema 6 as the minimum reader version. The existing backup and migration mechanism installs a partial SQLite index on proxy creation time and ID. The migration adds no profile defaults and rewrites no proxy documents. The index makes it possible to read a short page in stable order even when many entries share a timestamp. Read the total and requested page from one snapshot. The list query omits the secret column.

## Consequences

A new browsing launch with this requirement needs the echo service. It can take up to the check deadline or fail earlier on cancellation. Reopen stops the previous session before checking the replacement. A successful check describes one controller request. It cannot guarantee future provider routing. A changed address after launch does not automatically stop a session.

An old binary refuses a schema 6 workspace. Keep the previous application and a matching complete backup for rollback. Restoring an older backup cannot recover changes made after the upgrade. The proxy index adds storage and write cost. No provider-specific API keys or account-management calls are needed.
