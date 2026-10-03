# Review fixes — 3 October 2026

> Historical review of the earlier Electron/TypeScript draft. The current Wails 3/Go port is validated separately in [VALIDATION.md](VALIDATION.md); this record is not an approval of the new implementation. No new Claude consultation was performed for the migration.

Baseline: `c0714af`. This patch fixes the four reproduced findings from the independent Standards/Spec review and implements the justified command-contract deepening.

## Claude cross-verification and agreement

The user's explicit request authorized Claude consultation for this review, overriding the earlier instruction to stop consulting it. One continuing Claude Code session was used: `6c0f0b0c-27ae-4e87-94f9-e58297c2017b`, requested model `claude-opus-5-5`, effort `xhigh`. Response metadata reported that same model; no fallback was observed. Tools and additional connectors were disabled; review input consisted of project source, synthetic reproductions and the final diff. No private browser workspace data was supplied.

Claude independently agreed the four findings merit fixes. Follow-up discussion resolved concrete disagreements about resource bounds, historical provenance and compact agent output. Its acknowledgement was: “Agreed: no design objections remain, and I'll review the final diff and check results here when you send them.” Raw review material remains in a private temporary directory rather than the repository.

Final diff-review disposition: **APPROVED** by Claude Opus 5.5 in the same session. It also approved deriving input types directly from the schemas. The review identified three follow-ups before approval: blocking new-profile submission for an unavailable configured engine, matching verification against both the private and public URL, and proving strict rejection of misspelled request IDs through the real MCP action/proposal tools. All three were corrected and verified.

## Agreed implementation

| Finding | Change |
| --- | --- |
| URL authority credentials exposed in session/observation/collection output | Shared URL projection removes userinfo at runtime sources and returned workspace data, including legacy rows. Diagnostic redaction happens before truncation. Actual private navigation and draft identity remain intact. |
| Independent input schemas disagree, including idle timeout zero | One strict shared command module supplies schemas and input types to Workspace, HTTP, CLI and MCP. UI uses lightweight shared constraints. Unknown fields fail before mutation; zero explicitly disables idle expiry. |
| History caps hide active and unresolved work | Current/cleanup sessions and unresolved proposals/operations are retained outside terminal-history budgets. Compact output retains every unresolved proposal and running/waiting operation, and explicitly discloses its newest-15 uncertainty budget. |
| Appended records inherit the wrong query | Each record carries its actual first-capture query. Duplicates retain original query/time. Legacy records without proven query context use `null`; mixed/unknown contexts cannot retain an aggregate expected count. |

The contract audit also found that new UI profiles ignored configured engine/pacing defaults. They now honor those settings. An unavailable configured engine is explained rather than silently replaced. The user's existing timezone/viewport choices remain unchanged.

## Decisions that protect compatibility and truth

- URL projection preserves clean URL spelling, path/query/fragment and encoded/repeated query parameters. A diagnostic scanner consumes the outer URL before removing its authority credentials, so nested URLs in query values are not rewritten accidentally.
- Private draft identity includes the raw runtime URL plus the full draft digest, with page/revision/address race checks. Public redaction cannot weaken approval binding.
- Public projection copies data. Historical private addresses and artifact bytes are not bulk rewritten. Regenerated text exports sanitize historical structured URLs; previously created export files may need regeneration. Screenshots, recordings, arbitrary page prose and research-note text are not automatic redaction targets.
- Historical record IDs and rows survive sanitation, even where safe URLs now compare equal. Only new incoming duplicates are suppressed. A duplicate found under another query retains its original capture metadata.
- Timestamp equality does not prove a legacy collection had one capture. Legacy missing query values remain unknown. The collection label is explicitly its original query, not a replacement for record-level provenance.
- A supplied expected count that cannot apply to mixed/unknown query context is explained in `terminationReason`, not silently discarded or attributed to unrelated records.
- Action text remains capped at 16,000 characters and viewport at 3840×2160. Extraction is capped at the real runtime limit of 500 records. Verification accepts 0–30,000 ms and the runtime honors that range. Other limits follow the chosen common contract; request IDs support 200 characters.
- Core authorization and lifecycle checks stay in Workspace. Existing request-hash normalization is retained. Core error families and HTTP `INVALID_COMMAND` remain, with safe field paths in `details`.
- Shared history predicates have two actual consumers: full workspace state and compact CLI/MCP output. Full state preserves every unresolved operation. Compact output includes `uncertainOperations.total` and `.shown` and directs the caller to Activity or `GET /api/state` when anything is omitted.

## Architecture scope

The shared command-contract module is implemented now. Input types derive from those schemas without changing caller interfaces; runtime schema code is kept out of the UI through type-only imports and lightweight constants. The former server-only validation module was removed.

Full Session lifecycle consolidation and a new Native/Docker adapter split are deferred. They would touch cleanup sequencing without addressing the verified defects. The existing Workspace and BrowserRuntime interfaces and their behavioral tests remain the primary test surfaces. Revisit those larger changes when a concrete lifecycle or engine variation requires them.

## Verification

Regression tests were first run against the old behavior and failed for the reproduced defects. Checks use temporary SQLite workspaces, synthetic local pages, real Chromium, real CLI/MCP processes and the local fingerprint worker. No external-account actions or paid providers are involved.

Final integrated results:

- **98 tests passed across 10 files**, with `APERTURE_TEST_FINGERPRINT=1`; no skipped engine coverage.
- All **five UI journeys** were verified: three in the integrated run and the two settings/default-engine cases after the final fresh build.
- Full native Chromium and fingerprint Chromium browser workflows passed, including persistence, collections, approved/uncertain writes and checkpoint recovery.
- The rebuilt packaged desktop app passed real window/browser startup, durable profile/reload, PNG/WebM creation/retrieval and its generated MCP connection.
- TypeScript, production build and whitespace checks passed. The package excludes private workspaces, research checkouts and test outputs.

Claude reviewed source and diffs; Codex and its subagents ran the tests. Its final approval was conditional on recording the final full-suite and desktop results, which are reported above. No subsequent production-code change was made after that approval.
