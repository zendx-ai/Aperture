# ADR 0015 · Agent coordination and response evidence

Accepted 2026-12-28. [ADR 0016](0016-task-evidence-and-offline-reader.md) adds approved Task archives and interactive offline reading.

## Context

Several agents can use one workspace. They need to know which browser they control, how to continue in another window, why a slot remains occupied and whether previously collected content is available locally. Browser startup, live inspection and retained artifacts have different permissions and lifetimes.

## Decision

Keep one controller per session. A client name identifies the worker within the authenticated credential. A stdio MCP process owns one client identity for its lifetime. A worker can own multiple sessions. Each operation targets a session ID and checks the current grant. Sharing a label does not grant an independent client a lease. Keep the existing explicit release and acquire transition for collaboration. Separate workspace services and private directories remain the boundary for separate stored data.

Count running, starting and cleanup-pending sessions with the same admission rule. Capacity reads use a stored snapshot. Waiting is bounded, cancellable and advisory. Show cleanup dependencies before a permanent action. Execution repeats the process and dependency checks. A failed Stop can retain a cleanup-only grant across a client restart.

Scope errors may name a safe destination origin. Keep paths, credentials, fragments and queries out of these errors. A blank document with a restricted origin list cannot be evaluated.

Report known, pending and missing byte measurements separately. Hold no browser queue lock between file snapshots. Exporting response evidence requires explicit launch consent, exact origins, admin authority and control in the original generation. The runtime reads only eligible anonymous public responses still available on the original browser target. It cannot refetch a missing body. Stage a bounded private gzip archive, recheck control and commit the artifact, operation and request receipt together. Retain explicit exports until an administrator deletes them.

## Consequences

A handoff ends permission to export the previous controller's buffer. Existing administrators can read exported files within their workspace. Offline lookup returns verified inert bytes for one exact key. It never navigates or runs captured content. Browser-wide offline replay, authenticated content, Task automation of evidence retention and provider billing estimates are outside this contract.

See [agent setup](../agents-setup.md), [response evidence](../response-evidence.md) and the earlier decisions on [window control](0008-window-control.md) and [page loading](0011-page-loading.md).
