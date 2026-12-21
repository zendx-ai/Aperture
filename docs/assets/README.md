# Documentation Image Provenance

These images come from two sources: sanitized captures of the running Aperture interface (light mineral and cobalt theme, 12 views) taken on **2026-12-21** against a fresh isolated workspace with synthetic data, and vector-rendered README/social branding graphics built from the tokens in [`internal/theme/tokens.css`](../../internal/theme/tokens.css). No bearer tokens, cookies, personal accounts, local filesystem paths, or unrelated pages appear in them.

| Image | Source | What it shows |
| --- | --- | --- |
| [practice-session.jpg](practice-session.jpg) | Real UI capture | Browser desk with two saved profiles, live native Chromium session on `/lab`, human control, input pacing, and Identity/viewport diagnostics. |
| [practice-collection.jpg](practice-collection.jpg) | Real UI capture | Collections view with five synthetic records (including Unicode/Chinese), `Partial` coverage notice, source URLs, and **Open in profile**. |
| [practice-confirmed.jpg](practice-confirmed.jpg) | Real UI capture | Activity view showing a declared write proposal marked **Confirmed** after observing its receipt page, alongside operation history. |
| [practice-checkpoint.jpg](practice-checkpoint.jpg) | Real UI capture | Checkpoints view for a stopped profile with explicit coverage, exclusions, SHA-256 integrity prefix, and **Restore as new profile**. |
| [workspace-tasks.jpg](workspace-tasks.jpg) | Real UI capture | Tasks view with the **New collection task** editor and **Set up practice task** entry point. |
| [workspace-settings.jpg](workspace-settings.jpg) | Real UI capture | Settings view showing session defaults, **Enable all enhanced defaults**, hardware/behavior modes, proxy timezone/locale matching, and local capacity. |
| [readme-hero-light.png](readme-hero-light.png) | Brand render | Light-theme README hero banner (2560 × 720, `@2x`). |
| [readme-hero-dark.png](readme-hero-dark.png) | Brand render | Dark-theme README hero banner (2560 × 720, `@2x`). |
| [social-preview.png](social-preview.png) | Brand render | GitHub repository social preview card (1280 × 640). |

## Capture Environment

- **Build:** `build/aperture` and `dist/` built from `main` (pre-tag `0.1.0`) serving a temporary isolated data directory on port `52429` (`--port 0`).
- **Browser engine:** Native Chromium reporting `Chrome/159.0.8154.113` on Intel macOS (`headless`, requested viewport `1365 × 900`, observed `Verified within 2 CSS px`).
- **Capture viewport:** `1440 × 900` CSS px at `2×` device scale factor, reduced motion enabled, JPEG quality `90–92`.
- **Guide substitution:** The [practice guide](../guide.md) uses the default port `4318`; these captures show port `52429` from the temporary server. Dates, generated sizes, and live memory figures reflect this single run rather than fixed defaults or benchmarks.

To refresh these assets, follow [Documentation maintenance](../DOCUMENTATION.md#capture-an-illustration) and update this record.
