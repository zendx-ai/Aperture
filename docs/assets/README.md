# Documentation image provenance

These still images show the synthetic local practice workflow. They were captured on 2026-10-03 in a separate private workspace and inspected before inclusion. No bearer tokens, cookies, personal accounts or unrelated pages appear in them.

| Image | What it establishes |
| --- | --- |
| [practice-session.jpg](practice-session.jpg) | A persistent profile, its actual native engine and human control. |
| [practice-collection.jpg](practice-collection.jpg) | Five saved records with source/query information and a partial boundary. |
| [practice-confirmed.jpg](practice-confirmed.jpg) | A proposal confirmed by checking the saved receipt page after an uncertain dispatch. |
| [practice-checkpoint.jpg](practice-checkpoint.jpg) | A stopped profile's checkpoint coverage and restoration into a new profile. |

The app was a standalone Go service with the React UI, based on `b943333` plus the existing uncommitted defect fixes present during the documentation task. The website engine reported `Chrome/154.0.8037.95` on Intel macOS. This is working-tree evidence, not a clean release tag or a Wails desktop screenshot. The native browser profile viewport was 1,365 × 900; the interface captures use the browser's current viewport, with the two receipt/restore images clipped to retain the relevant controls and context.

The screenshot service used port 4328. The guide uses the default 4318 and explains the substitution. Dates, generated profile names, checkpoint sizes and live resource measurements illustrate this run, not fixed product defaults or performance claims.

Raw captures, browser files, downloads and receipts remain in ignored `.data/` storage. These four deliberate stills are the only practice capture assets included in the documentation. To refresh them, follow [Documentation maintenance](../DOCUMENTATION.md#capture-an-illustration) and update this record.
