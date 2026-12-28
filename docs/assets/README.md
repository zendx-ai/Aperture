# Documentation Image Provenance

These 23 workspace screenshots use isolated workspaces, synthetic data and temporary local ports. Fourteen screenshots were captured for the 28 December 2026 desktop study. Nine earlier screenshots from 27–28 December retain their original scope. The three brand renders are unchanged. No user accounts, production credentials or external websites appear.

| Image | Source | What it shows |
| --- | --- | --- |
| [profile-switcher.jpg](profile-switcher.jpg) | Real UI capture | Keyboard search for three synthetic profiles with the same name, including two in the same group. |
| [profile-filters.jpg](profile-filters.jpg) | Real UI capture | One visible profile out of 1,000. The warning identifies a different checked profile hidden by the filter. |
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
| [practice-collection.jpg](practice-collection.jpg) | Real UI capture | CSV save confirmation, limited coverage, multilingual records and separate source and item destinations. |
| [practice-confirmed.jpg](practice-confirmed.jpg) | Real UI capture | Activity view showing a declared write proposal marked **Confirmed** after observing its receipt page, alongside operation history. |
| [practice-checkpoint.jpg](practice-checkpoint.jpg) | Real UI capture | Checkpoints view for a stopped profile with explicit coverage, exclusions, SHA-256 integrity prefix, and **Restore as new profile**. |
| [workspace-tasks.jpg](workspace-tasks.jpg) | Real UI capture | Practice task draft with an open page ready to preview. |
| [task-sample.jpg](task-sample.jpg) | Real UI capture | Two sample records from the open catalog page before saving a task. |
| [catalog-comparison.jpg](catalog-comparison.jpg) | Real UI capture | A repeat Run compared with an accepted baseline. Five products were unchanged. |
| [workspace-settings.jpg](workspace-settings.jpg) | Real UI capture | Settings view showing session defaults, **Enable all enhanced defaults**, hardware/behavior modes, proxy timezone/locale matching, and local capacity. |
| [readme-hero-light.png](readme-hero-light.png) | Brand render | Light-theme README hero banner (2560 × 720, `@2x`). |
| [readme-hero-dark.png](readme-hero-dark.png) | Brand render | Dark-theme README hero banner (2560 × 720, `@2x`). |
| [social-preview.png](social-preview.png) | Brand render | GitHub repository social preview card (1280 × 640). |

## Capture Environment

The desktop viewport was 1440 × 940 CSS pixels, with animations disabled and JPEG quality 92. Native Chromium used Chrome 159.0.8154.113 headlessly on Intel macOS. Use the addresses printed by your own local service when following the guides.

The 28 December study used production UI builds based on `8860419` with local changes. New stills use a 1× capture scale. These SHA-256 prefixes identify the generated index files, which reference content-hashed bundles.

- `8dfeb402f72a` covers the profile, viewer and Trash menus, page loading, page files, practice session, Collect inspector, saved collection and four-window grid. They use the local practice pages and the [reading room demo](../../scripts/loading-demo.py).
- `f1852a120746` covers the Task editor, preview and baseline comparison. They use the built-in catalog.
- `8976e9612108` covers the bulk selection warning at 1,000 profiles. Two local CSV imports supplied the synthetic inventory. No session was launched.
- `e9bfee1cdaae` covers the keyboard search results for repeated names. The ID fragments belong to an isolated local example.
- Earlier confirmation, checkpoint, Settings, Quick session and response override images were captured from the work based on `c706eb6`. Earlier speech and connection review stills use `57bf132` with local examples. These older stills can show the original navigation shortcut.

To refresh the images, follow [Documentation maintenance](../DOCUMENTATION.md#capture-an-illustration). Inspect the results before publishing and update this record.
