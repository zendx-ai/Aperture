# ADR 0016 · Task evidence and offline reading

Accepted 2026-12-28. Extends [ADR 0015](0015-agent-workspaces-and-evidence.md) for authorized public responses. The original collection semantics in [ADR 0003](0003-durable-task-runs.md) and the [native relay](0006-native-proxy-credential-relay.md) still apply.

## Context

A public research task may need the original responses after the browser has closed. The source may span multiple page navigations. A Run can be interrupted by an operator, authorization expiry or a workspace restart. An archive must never extend the original permission to record responses.

## Decision

- A read of a profile’s effective browser settings may inspect a live document through the built-in observation script. It cannot apply settings or request a live window refresh. Configuration changes require a separate action.
- A Task can opt into a bounded capture policy. The service snapshots that policy with the Task configuration. A start or repeat that would retain evidence needs administrator authority and an explicit `captureRevision`. Resolve that approval under the Run lock against the current Task on start or the historical Run on repeat. Exclude the storage policy from collection comparison criteria.
- Request a bounded durable Chromium buffer only when saving bodies. Configure it after target resume. Older engines may lose bodies on navigation. Surface reduced coverage in the archive, and never repeat an upstream request to fill a gap.
- Separate proxy authentication from website credentials. Only a verified native relay path can retain an otherwise eligible anonymous public body with proxy credentials configured. Check the connection peer, authentication evidence and redaction state again before export. A new unknown authentication value invalidates earlier proof. Neither the archive nor diagnostics need proxy headers.
- Only the original controller of an uninterrupted Run may publish evidence. Stage the private artifact outside the Run and control locks. Recheck the Run epoch, approval lifetime, Session grant and quotas at publication. Commit the terminal Run, artifact metadata, audit operation and events together. The terminal Run is the retry receipt. A completed collection retains its result if the archive times out or the Session changes hands. Persist the collection stop reason with the final page so recovery and resume can finish without reopening the source. Hold eligible detail responses in a bounded worker-local buffer before closing each temporary tab. Revalidate each response on export and discard the buffer on every worker exit. Recovery discards uncommitted files and does not grant fresh capture permission.
- A manual export belongs to a Session. An automatic export belongs to its Run and carries the capture Session ID for integrity and budget checks. Both require administrator access to download or replay. The Run archive follows its owner through retention and deletion.
- Replay is a per-navigation operation in the interactive offline reader. Verify the whole archive, match one exact GET key and return bounded inert text and verified link targets. An approved same-origin link only resolves inside that archive and variant. Replay can neither execute original markup nor issue live requests. The ordinary browser, its profile, site storage, proxy and network stack stay out of this path.

## Consequences

The reader cannot reproduce scripted interactions or the original layout. A missing document stays missing, even if the ordinary browser could reach it. Capture is unsuitable for authenticated website content. A public cache directive cannot guarantee that the publisher omitted personal data. Operators remain responsible for source permission, retention and sharing. See [Response evidence](../response-evidence.md) for limits and recovery.
