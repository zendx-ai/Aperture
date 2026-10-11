# ADR 0005: Agent-first scope ahead of demand gates

Status: accepted
Date: 2026-10-10

## Context

The [2026-10-03 roadmap](../feature-roadmap-2026-10-03.md) narrowed the next work to one recurring portal job and gated most additions on observed customer demand. A [2026-10-09 audit](../../.scratch/product-audit-2026-10-09/synthesis.md) compared Aperture with 25 products and two new community ledgers. It found that proxied native profiles set no WebRTC policy, that identity overrides miss new tabs, iframes and workers, and that proxy handling, profile fleet tools and the agent surface fall below what peers document as baseline. The user asked for a feature-rich, easy product and delegated the remaining decisions to an agreement between Claude Opus 5.5 and Codex `gpt-6-astra`.

## Decision

Serve developers whose agents need real browser identities first, and multi-account operators second. Build four waves now instead of waiting for pilot demand: correctness and identity routing; the agent journey; proxies and fleet management; building tools and scale. Keep the host-identity engine and fix its coherence rather than buying or patching a persona engine. Defer the synchronizer, visual RPA builder, in-app model, cloud sync, teams, mobile, proxy shop, extension management and other platforms.

Commercial claims keep their gates: payment, repeat use, correctness and support cost. The same-portal cohort requirement is replaced by testing the identity-and-recovery journey across recurring jobs.

## Consequences

The product reaches baseline parity on identity integrity, proxies and agent tooling before any customer cohort exists, at the cost of building features whose demand is inferred from peers and public complaints rather than observed customers. Complaint counts are not market prevalence, and the absence of a documented peer equivalent is not proven superiority. Native profiles are described as isolated browser state with shared host-derived fingerprint surfaces. A licensed or patched persona engine needs controlled evidence that engine identity blocks valuable work. The agreed decision record lives in [`.scratch/aperture-expansion/decisions.md`](../../.scratch/aperture-expansion/decisions.md).
