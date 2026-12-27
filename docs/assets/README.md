# Documentation Image Provenance

The 19 workspace screenshots were captured on 27 and 28 December 2026 (Singapore time). The profile, file, loading, practice, task and settings views include the changes based on `c706eb6`. The unchanged Windows and voice views come from the earlier capture based on `57bf132`. Each shows the production frontend in an isolated workspace using synthetic local data. The three brand renders are unchanged. No user accounts, production credentials or external websites appear.

| Image | Source | What it shows |
| --- | --- | --- |
| [profile-menu.jpg](profile-menu.jpg) | Real UI capture | Right-click actions on a stopped saved profile, including Move to Trash. |
| [viewer-menu.jpg](viewer-menu.jpg) | Real UI capture | Live preview actions, including Pause preview and Capture screenshot. |
| [trash-menu.jpg](trash-menu.jpg) | Real UI capture | Profile recovery and the separate permanent deletion action. |
| [page-files.jpg](page-files.jpg) | Real UI capture | A current page’s resources, encoded and decoded sizes, placeholders and blocked files. |
| [quick-saving.jpg](quick-saving.jpg) | Real UI capture | The Quick session menu and its bandwidth-saving option. |
| [page-file.jpg](page-file.jpg) | Real UI capture | Local file selection and a complete replacement preview. |
| [voice-connection.jpg](voice-connection.jpg) | Real UI capture | Review of a fixed address on a stopped profile using an example gateway. |
| [page-loading.jpg](page-loading.jpg) | Real UI capture | Save bandwidth, a script rule scoped to one website and the sample request fields. |
| [page-overrides.jpg](page-overrides.jpg) | Real UI capture | A pending replacement in a JavaScript file on the local demo site. |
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

The desktop viewport was 1440 × 940 CSS pixels, with animations disabled and JPEG quality 92. The service launched native Chrome 159.0.8154.113 headlessly on Intel macOS. Use the addresses printed by your own local service when following the guide.

- The practice, task and settings captures used the built-in practice site at 2× scale. They show five saved articles, a synthetic note verified from its receipt and a checkpoint taken after the browser stopped.
- The Windows, connection review and speech captures used four synthetic research pages on port 56105 at 2× scale. The test connection was reviewed without contacting a provider.
- The Quick session, profile and viewer menus, Trash, Page files, Page loading and Page overrides captures used the [local demo](../../scripts/loading-demo.py) at 1× scale. The source comparison used the demo's public script and an in-memory file selected in the editor.

To refresh the images, follow [Documentation maintenance](../DOCUMENTATION.md#capture-an-illustration). Inspect the results before publishing and update this record.
