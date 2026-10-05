# Aperture

<!-- impeccable:product-schema 1 -->

## Platform

web

## Stack

The user chose Wails 3 for the desktop shell and Go for the controller, storage, browser runtime, HTTP API, CLI and MCP. The trusted interface uses React 19, TypeScript 7 and Vite+. Real Chromium runs separately from the desktop webview. A native compatibility runtime and a locally isolated fingerprint Chromium worker have explicitly different capabilities. [ADR 0001](docs/adr/0001-wails-go-runtime.md) records the migration decision.

## Users

Developers and small technical automation teams using their existing AI agents for recurring browser research and account operations. One senior developer supervises advanced coding agents; the first paid scope is focused.

## Product Purpose

A practical Chromium fingerprint browser that keeps identities coherent, lets people and agents coordinate real browser work, preserves useful results, and explains what happened when work is interrupted.

## Positioning

Hypothesis to validate: a complete local operating experience reduces repeated setup, diagnosis and recovery effort compared with assembling existing tools. Research found no unique moat in profiles, MCP, humanization, recording, ownership or recovery alone. No commercial superiority or universal detector acceptance has been demonstrated.

## Operating Context

The web interface runs in Wails on desktop or through the local service. Research/search/collection is primary; posting and other user-directed operations also matter. The first commercial experiment is a recurring authorized portal collection/comparison/export job. Reddit, REDnote, BOSS直聘 and Taobao remain scoped workflow-research candidates. A controlled local practice site supplies repeatable verification without posting to real accounts. Existing agents connect through API, CLI and MCP. Human login and challenge handoff remain normal states.

## Capabilities and Constraints

The first draft must run real browsers and persist real data; mocked sessions, invented performance scores and fake completion are unacceptable. Distinguish native host identity from seed-based engine identity. Fast control and natural input pacing are independently configurable. Saved profiles and disposable sessions have explicit storage behavior. A restored browser profile cannot guarantee a website will retain authentication. Automatic CAPTCHA handling is backlog-only; preserve a provider interface and manual handoff.

## Brand Commitments

Aperture is the working product name selected under the user's delegated recommendations. The requested quality reference is the responsive, legible desktop experience of coding-agent applications. Use concise, factual language and make actual state easy to see.

## Evidence on Hand

The local Wayfinder research covers 29 candidate feature categories, 20 detailed competitors, community evidence and technical limits. Reference source checkouts live in `.references`; exact revisions and provenance are recorded in the research. No paying users, product-market fit, live platform pass rates or testimonials exist.

## Product Principles

- Show which identity and controller will act.
- Preserve acknowledged work and explain uncertainty.
- Make useful work simple; expose advanced controls progressively.
- Measure resource use and task correctness together.
- Keep user state local and export semantics explicit.

## Accessibility & Inclusion

Keyboard-accessible controls, readable focus states, reduced-motion support, and correct Chinese/Unicode text handling. The desktop workspace also remains usable at narrow browser widths.
