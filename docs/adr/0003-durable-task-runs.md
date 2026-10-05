# ADR 0003: Durable Tasks under Workspace authority

Status: accepted
Date: 2026-10-03

## Context

A saved profile preserves browser identity but does not describe a repeatable job. Raw actions leave clients responsible for partial results, recovery, exact input values and determining whether a collection finished. Live research found demand for less manual repair and clearer output evidence. Competitors already offer workflows and persistent sessions, so these features alone do not establish an advantage.

## Decision

Add versioned Tasks and durable Runs to the existing Workspace command boundary. The first recipe, `portal-collect@1`, has typed source, field, pagination, detail-page and limit configuration. It contains no arbitrary JavaScript, shell or general workflow interpreter. UI, CLI and MCP use the same commands and strict validation.

A Run snapshots its Task revision. Its private controller operates through Workspace policy and the Session lease. A persisted Run generation fences stale workers after pause, takeover, restart and cancellation. Page batches commit with their provenance; missing fields and key conflicts are retained as limitations. Exports and comparisons derive from saved results, not a fresh browser scrape.

Use stable request identifiers for mutations and bounded cursor queries for output. Binding values retain their exact text; record and file references identify the version they use. A lost response does not authorize repeating a third-party submission. Existing Proposal and Receipt rules remain the authority for consequential writes.

Human attention separates active work time from waiting time. Link pagination may resume from a saved URL; button and load-more pagination may restart visibly and deduplicate. Comparisons assert removal only when scopes are compatible and complete. Acceptance is explicit and acknowledges partial output when applicable.

## Consequences

The controller remains local and useful with the user's existing agents. A bounded recipe is easier to validate than a new general-purpose agent platform, while still supporting real configurable sources. Schedules, embedded models, remote runners and automatic CAPTCHA providers remain separate expansions. No Task implies permission to access a website or guarantees full-site coverage, account safety or detector acceptance.

The full contract and acceptance conditions live in the [production specification](../../.scratch/aperture-production/spec.md). Operator steps belong in the [Tasks guide](../tasks.md), and wire details belong in the [command reference](../reference/commands.md).
