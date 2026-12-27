# Documentation Image Provenance

The workspace screenshots show the running 13-view interface. The Windows, plan review and voice settings images were captured on 2026-12-27. The other workspace views were captured on 2026-12-26. They use temporary profiles, built-in practice pages and local synthetic research pages. The three brand renders are unchanged. No user accounts or external websites appear in these captures.

| Image | Source | What it shows |
| --- | --- | --- |
| [workspace-windows.jpg](workspace-windows.jpg) | Real UI capture | Four live research sessions side by side, selected address and keyboard or voice command entry. |
| [practice-inspector.jpg](practice-inspector.jpg) | Real UI capture | Collection preset, record limits, duplicate count and link to the saved result. |
| [voice-plan.jpg](voice-plan.jpg) | Real UI capture | Review of an ordered collection plan across four live profiles. |
| [workspace-voice.jpg](workspace-voice.jpg) | Real UI capture | Speech source, command language, status announcements, local planning and preview frequency. |
| [practice-session.jpg](practice-session.jpg) | Real UI capture | Browser desk with two saved profiles, live native Chromium session on `/lab`, human control, input pacing, and browser identity details. |
| [practice-collection.jpg](practice-collection.jpg) | Real UI capture | Collections view with five synthetic records (including Unicode/Chinese), `Partial` coverage notice, source URLs, and **Open in profile**. |
| [practice-confirmed.jpg](practice-confirmed.jpg) | Real UI capture | Activity view showing a declared write proposal marked **Confirmed** after observing its receipt page, alongside operation history. |
| [practice-checkpoint.jpg](practice-checkpoint.jpg) | Real UI capture | Checkpoints view for a stopped profile with explicit coverage, exclusions, SHA-256 integrity prefix, and **Restore as new profile**. |
| [workspace-tasks.jpg](workspace-tasks.jpg) | Real UI capture | Tasks view with the **New collection task** editor and **Set up practice task** entry point. |
| [workspace-settings.jpg](workspace-settings.jpg) | Real UI capture | Settings view showing session defaults, **Enable all enhanced defaults**, hardware/behavior modes, proxy timezone/locale matching, and local capacity. |
| [readme-hero-light.png](readme-hero-light.png) | Brand render | Light-theme README hero banner (2560 × 720, `@2x`). |
| [readme-hero-dark.png](readme-hero-dark.png) | Brand render | Dark-theme README hero banner (2560 × 720, `@2x`). |
| [social-preview.png](social-preview.png) | Brand render | GitHub repository social preview card (1280 × 640). |

## Capture Environment

The source was based on `d3876581` with the Windows, speech and collection changes in this revision. The isolated service ran the production frontend and native Chrome 159.0.8154.113 headlessly on Intel macOS. The practice workflow used port 53315 and the overview used a separate local fixture on port 52459. Use your own workspace address when following the guide.

The practice captures use a 1440 × 900 CSS pixel viewport. The overview uses 1440 × 948. All use 2× device scale, reduced motion and JPEG quality 92–93. Dates, resource usage and the checkpoint digest belong to synthetic test workspaces.

To refresh these images, follow [Documentation maintenance](../DOCUMENTATION.md#capture-an-illustration) and update this record.
