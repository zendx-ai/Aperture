# Contribute a verified change

Start with the [working agreements](../AGENTS.md), [glossary](../CONTEXT.md) and relevant [architecture decisions](adr/). Inspect the working tree before editing. Preserve unrelated changes and identify the scope you will review and commit.

## Follow the Ask Matt route

The project uses the Ask Matt skill flow with a [local Markdown tracker](agents/issue-tracker.md). The tracker and delegated decisions are already configured. Use the installed skills when available; the following describes the repository's durable process.

1. **Shape the work.** Use `grill-with-docs` for unsettled choices. Investigate facts in the source. Reuse choices the user has already made or delegated. Resolve domain words in the glossary and record consequential trade-offs as ADRs.
2. **Choose a runnable detour only when needed.** Use `prototype` for a question that needs working code to answer. Its findings feed the real spec; a prototype is not release evidence.
3. **Choose the implementation scope.** A small, settled change can use `implement` directly. A larger effort uses `to-spec`, then `to-tickets`. Each ticket delivers observable behavior and names its genuine blocking tickets.
4. **Implement the unblocked ticket.** Work through a public interface. For executable behavior, use one red→green slice at a time at the agreed seam. Documentation edits use source verification, command checks and rendered inspection; prose does not need snapshot tests.
5. **Verify acceptance.** Run checks that cover the change, then the normal suite once for executable changes. Record the exact commands, environment, scope and failures. Update the owning docs and ticket.
6. **Review both axes.** Run independent Standards and Spec reviews of a pinned, non-empty diff. Standards checks working agreements and maintainability; Spec checks requested behavior, omissions and scope. Address material findings and repeat the affected checks. If either review fails to complete, report the review as incomplete.
7. **Commit the reviewed scope.** Stage only the work for this change, inspect the staged diff, and commit locally. Preserve other work. Remote publication follows the user's instructions separately.

Incoming external requests enter through `triage`; already prepared tickets do not. Hard regressions enter through `diagnosing-bugs` with a failing reproduction. A large unresolved product direction uses `wayfinder`, then collapses its linked decisions through `to-spec` before implementation.

## Keep context at useful boundaries

Continue while the next phase needs the current reasoning and fits the context. Use a focused subagent for independent work such as review. Each implementation ticket must carry enough context for a fresh session. Use a handoff when changing harness, directory or collaborator; clear only disposable context. Compact at a phase boundary when continuation is no longer practical.

## Verify through the public boundaries

The established seams are Workspace commands and real HTTP/CLI/MCP/browser/UI flows. Tests may inject browser-boundary failures, but should preserve the real temporary store and exercise public behavior. Keep credentials and browser state in a private data directory. Use the synthetic practice site for examples and screenshots.

The executable commands live in [package.json](../package.json). Common checks are:

```sh
npm run docs:check
npm run typecheck
npm run check
npm run test:ui
npm test
npm run build
npm run test:e2e
```

`npm test` uses the release suite's 60-minute timeout per Go package. The browser package launches many real browser instances and can exceed the Go default on a busy desktop. Individual operation deadlines still apply.

If another workspace uses the test port 4320, set `APERTURE_E2E_PORT` to a free loopback port for `npm run test:e2e`. Each run creates a separate private workspace.

Run `npm run docs:test` when changing the interactive explanation. Runtime changes may also need `npm run test:browser`, `npm run test:fingerprint`, `npm run test:recording`, `npm run test:desktop` and Go race/vet checks. Use the [support matrix](SUPPORT.md) for prerequisites and scope. Optional checks that were not executed remain labelled as unverified for that change.

## Finish the paper trail

The spec states the requested behavior and scope. The ticket states what passed. ADRs explain durable choices. [Validation](VALIDATION.md) preserves dated integration evidence. [Documentation maintenance](DOCUMENTATION.md) defines where reader-facing instructions belong. Keep these roles distinct so a future change has one authoritative place to update.
