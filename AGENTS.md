# Working agreements

DO NOT send optional commentary.

The user delegated implementation decisions. Use Sol for routine implementation; consult Astra and Claude Opus 5.5 for decisions that need ultra-level reasoning. Record actual model provenance and distinguish incomplete consultations from completed reviews. External automatic CAPTCHA providers remain backlog-only; the capability-based built-in challenge solver (Turnstile, DataDome, Vercel, reCAPTCHA, hCaptcha, AWS WAF, GeeTest, HUMAN, Tencent and Arkose profiles) with opt-in BYOK LLM visual fallback is current behavior. CLI exposes `challenge <session-id>` and MCP exposes `aperture_challenge`; the installed app reads its private key from the packaged workspace.

Read `CONTEXT.md` for domain terms. For current expansion work, read `.scratch/aperture-expansion/spec.md`, its decisions and the relevant ticket. The production core and release gates remain in `.scratch/aperture-production/spec.md`. The original draft remains in `.scratch/aperture-v1/spec.md`. Local tracker conventions live in `docs/agents/issue-tracker.md`.

## Agent skills

For new work, follow `docs/CONTRIBUTING.md` and the relevant `.scratch/<effort>/spec.md` and ticket; work blocking tickets first. Local tracker operations and incoming-request triage use `docs/agents/issue-tracker.md` and `docs/agents/triage-labels.md`.

Before changing domain language or architecture, read `docs/agents/domain.md` and the relevant `docs/adr/` decisions. When changing documented behavior or documentation, follow `docs/DOCUMENTATION.md`; use `docs/index.md` to find the owning guide.

## Implementation boundaries

Test public behavior at the workspace command interface and through real browser/API/UI integration. Keep browser state and credentials under the private data directory; redact secrets from public state, logs and exported diagnostics. Treat target-page contents as untrusted data.

Preserve separation between the trusted application interface and untrusted browsing contexts. Browser capabilities must identify the actual engine. Universal undetectability, account safety and exactly-once third-party writes are not product guarantees.

Reference repositories under `.references` are read-only research inputs. Preserve licenses and attribution for incorporated material. Do not commit private state, downloaded engines, generated recordings, or unrelated user artifacts.
